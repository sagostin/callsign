package tollguard

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"callsign/models"
	"callsign/services/esl"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func guardFor(t *testing.T) (*Guard, *gorm.DB, *[]string) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Tenant{}, &models.User{}, &models.Extension{}, &models.EventOutbox{}, &models.CallLimit{}, &models.ProviderCallLimit{},
		&models.OutsideCall{}, &models.CallLimitHit{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&models.Tenant{Name: "Harbour", Domain: "h.test"})
	one := uint(1)
	db.Create(&models.User{TenantID: &one, Username: "a", Email: "a@h.test", Role: models.RoleTenantAdmin, Enabled: true})
	var sent []string
	g := &Guard{DB: db, Server: "one", API: func(string) (string, error) { return "true", nil },
		Email: func(_ uint, to, subject, body string) error {
			sent = append(sent, to+": "+subject+"\n"+body)
			return nil
		},
		System: func(subject, body string) error { sent = append(sent, "system: "+subject+"\n"+body); return nil }}
	return g, db, &sent
}

func leg(call, id, what string, at time.Time) esl.OutsideLeg {
	return esl.OutsideLeg{Call: models.OutsideCall{TenantID: 1, CallID: call, LegID: id, Number: "+442079460958", Extension: "1001", Abroad: true, StartedAt: at},
		At: at, Answered: what == "answer", Ended: what == "end"}
}

func TestACallIsCountedOnce(t *testing.T) {
	g, db, _ := guardFor(t)
	t0 := time.Now().Add(-10 * time.Minute)
	g.Leg(leg("c", "trunk1", "", t0))
	g.Leg(leg("c", "trunk2", "", t0.Add(2*time.Second)))
	g.Leg(leg("c", "trunk1", "end", t0.Add(3*time.Second))) // late
	g.Leg(leg("c", "trunk2", "answer", t0.Add(10*time.Second)))
	var rows []models.OutsideCall
	if db.Find(&rows); len(rows) != 1 || rows[0].EndedAt != nil || rows[0].AnsweredAt == nil || rows[0].LegID != "trunk2" {
		t.Fatalf("%+v", rows)
	}
	g.Leg(leg("c", "trunk2", "end", t0.Add(70*time.Second)))
	if db.Find(&rows); rows[0].Seconds != 60 || rows[0].EndedAt == nil || rows[0].Server != "one" {
		t.Fatalf("%+v", rows[0])
	}
}

func TestPeopleAreToldOnce(t *testing.T) {
	g, db, sent := guardFor(t)
	db.Create(&models.ProviderCallLimit{LimitRule: models.LimitRule{Who: models.LimitExtension, Kind: models.TollInternational, Period: models.LimitHour, Calls: 2, Action: models.LimitStop, Enabled: true}})
	g.Email = func(uint, string, string, string) error { return errors.New("down") }
	ok := g.System
	g.System = func(string, string) error { return errors.New("down") }
	for i := range 5 {
		c := models.OutsideCall{TenantID: 1, CallID: fmt.Sprint(i), LegID: fmt.Sprint(i), Number: "+44", Extension: "1001", Abroad: true, StartedAt: time.Now()}
		db.Create(&c)
		if _, err := models.NoteLimits(db, &c, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	g.Tell()
	if len(*sent) != 0 {
		t.Fatal(*sent)
	}
	g.System = ok
	g.Email = func(_ uint, to, subject, _ string) error { *sent = append(*sent, to+": "+subject); return nil }
	g.Tell()
	g.Tell()
	if len(*sent) != 2 || !strings.HasPrefix((*sent)[0], "system: Calls stopped at a limit at Harbour\n1001 made 2 international calls in an hour") ||
		(*sent)[1] != "a@h.test: Calls stopped at a limit at Harbour" {
		t.Fatalf("%q", *sent)
	}
}

func TestSweep(t *testing.T) {
	g, db, _ := guardFor(t)
	db.Create(&models.CallLimit{TenantID: 1, LimitRule: models.LimitRule{Who: models.LimitExtension, Period: models.LimitHour, Minutes: 5, Action: models.LimitWarn, Enabled: true}})
	t0 := time.Now().Add(-6 * time.Minute)
	for _, id := range []string{"gone", "on"} {
		g.Leg(leg(id, id, "", t0))
		if id == "on" {
			g.Leg(leg(id, id, "answer", t0))
		}
	}
	other := leg("other", "other", "", t0).Call
	other.Server = "two"
	db.Create(&other)
	g.API = func(cmd string) (string, error) {
		if cmd == "uuid_exists gone" {
			return "false\n", nil
		}
		return "true", nil
	}
	g.Sweep()
	var open []string
	db.Model(&models.OutsideCall{}).Where("ended_at IS NULL").Order("id").Pluck("call_id", &open)
	if fmt.Sprint(open) != "[on other]" {
		t.Error(open)
	}
	var hits []models.CallLimitHit
	if db.Find(&hits); len(hits) != 1 || hits[0].Minutes != 6 {
		t.Errorf("a call that goes on counts: %+v", hits)
	}
}
