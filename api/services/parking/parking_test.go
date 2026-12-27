package parking

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"callsign/models"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type fakeSwitch struct {
	live map[string]bool
	down bool
	log  []string
}

func (f *fakeSwitch) IsConnected() bool { return !f.down }
func (f *fakeSwitch) Lamp(_, target, _ string, on bool) {
	f.log = append(f.log, fmt.Sprintf("lamp %s %t", target, on))
}
func (f *fakeSwitch) API(cmd string) (string, error) {
	if u, ok := strings.CutPrefix(cmd, "uuid_exists "); ok {
		return fmt.Sprint(f.live[u]), nil
	}
	f.log = append(f.log, cmd)
	return "+OK", nil
}

func setup(t *testing.T, name string) (*Service, *fakeSwitch, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+name+"?mode=memory&cache=private"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := db.DB(); err != nil {
		t.Fatal(err)
	} else {
		raw.SetMaxOpenConns(1) // each connection has its own memory database
	}
	if err := db.AutoMigrate(&models.Tenant{}, &models.TenantProfile{}, &models.SettingValue{}, &models.Extension{}, &models.Device{},
		&models.DeviceLine{}, &models.ClientRegistration{}, &models.ParkSlot{}, &models.CallEvent{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&models.Tenant{Name: "A", Domain: "a.test"})
	db.Create(&models.Extension{TenantID: 1, Extension: "1001", Enabled: true})
	f := &fakeSwitch{live: map[string]bool{}}
	s := New(db, f)
	s.handOver = 0
	return s, f, db
}

func event(s *Service, action, uuid, referredBy string) {
	h := map[string]string{"Action": action, "Valet-Lot-Name": "a.test", "Valet-Extension": "3", "Unique-Id": uuid,
		"Caller-Caller-Id-Number": "5551234", "Caller-Caller-Id-Name": "Ann $x", "Variable_sip_h_referred-by": referredBy}
	s.Event(func(k string) string { return h[k] })
	for len(s.q) > 0 {
		(<-s.q)()
	}
}

func slot3(t *testing.T, db *gorm.DB) models.ParkSlot {
	t.Helper()
	s, err := models.GetSlotByNumber(db, 1, 3, "")
	if err != nil {
		t.Fatal(err)
	}
	return *s
}

// The parker's leg takes the slot, then the caller they transfer.
func TestHandOver(t *testing.T) {
	s, _, db := setup(t, "handover")
	if _, err := models.ParkInSlot(db, 1, "a.test", "", 3, 10, models.ParkedCall{UUID: "mine", ParkedBy: "1001", Self: true, ReturnSecs: 30}); err != nil {
		t.Fatal(err)
	}
	event(s, "hold", "mine", "")
	if got := slot3(t, db); !got.SelfParked || got.ReturnAt != nil {
		t.Errorf("the parker's own leg: %+v", got)
	}
	event(s, "hold", "caller", "")
	event(s, "exit", "mine", "")
	got := slot3(t, db)
	if !got.IsOccupied || got.CallUUID != "caller" || got.ParkedBy != "1001" || got.ReturnAt == nil {
		t.Errorf("handed over: %+v", got)
	}
	event(s, "exit", "caller", "")
	if slot3(t, db).IsOccupied {
		t.Error("still taken after the caller left")
	}
}

// With the switch's order, the slot is held for the caller in between.
func TestSlotKeptDuringHandOver(t *testing.T) {
	s, _, db := setup(t, "kept")
	s.handOver = 60 * time.Millisecond
	models.ParkInSlot(db, 1, "a.test", "", 3, 10, models.ParkedCall{UUID: "mine", ParkedBy: "1001", Self: true})
	event(s, "exit", "mine", "")
	if !slot3(t, db).IsOccupied {
		t.Error("free at once")
	}
	time.Sleep(200 * time.Millisecond)
	if slot3(t, db).IsOccupied {
		t.Error("never freed")
	}
}

func TestSendBack(t *testing.T) {
	s, f, db := setup(t, "sendback")
	models.SetSettingValue(db, models.SettingScopeTenant, 1, models.SettingsCallHandling, models.SetCHParkReturn, models.SettingSet{Value: []byte("60")})
	f.live["caller"] = true
	event(s, "hold", "caller", "<sip:1001@a.test>")
	s.sweep(time.Now().Add(50 * time.Second))
	if !slot3(t, db).IsOccupied {
		t.Fatal("sent back early")
	}
	f.log = nil
	s.sweep(time.Now().Add(61 * time.Second))
	want := []string{"lamp *5703 false", "uuid_setvar caller effective_caller_id_name Park 3 Ann x", "uuid_transfer caller 1001 XML a.test"}
	if strings.Join(f.log, "\n") != strings.Join(want, "\n") {
		t.Errorf("sent:\n%s", strings.Join(f.log, "\n"))
	}
	if slot3(t, db).IsOccupied {
		t.Error("slot still taken")
	}

	// Nobody known to send it to: it stays parked.
	event(s, "hold", "caller", "<sip:7777@a.test>")
	s.sweep(time.Now().Add(time.Hour))
	if !slot3(t, db).IsOccupied {
		t.Error("a call with no parker left its slot")
	}

	// A call that ended while the API was away. Not while the switch is.
	f.live, f.down = nil, true
	s.sweep(time.Now().Add(time.Hour))
	if !slot3(t, db).IsOccupied {
		t.Error("freed without asking the switch")
	}
	f.down = false
	s.sweep(time.Now().Add(time.Hour))
	if slot3(t, db).IsOccupied {
		t.Error("a dead call keeps its slot")
	}
}
