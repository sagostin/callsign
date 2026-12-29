package oncall

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"callsign/models"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type fakeDialer struct {
	mu      sync.Mutex
	calls   []string
	replies map[string]error // by a part of the command; nil answers
}

func (f *fakeDialer) IsConnected() bool { return true }
func (f *fakeDialer) DialAPI(cmd string, _ time.Duration) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, cmd)
	for part, err := range f.replies {
		if strings.Contains(cmd, part) {
			return "", err
		}
	}
	return "+OK 1234", nil
}

type fixture struct {
	t      *testing.T
	db     *gorm.DB
	d      *fakeDialer
	w      *Worker
	now    time.Time
	texts  []string
	emails []string
	lamps  int
	box    models.VoicemailBox
}

func setup(t *testing.T, l models.OnCallList) *fixture {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sql, _ := db.DB()
	sql.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&models.TenantProfile{}, &models.Tenant{}, &models.ModuleState{}, &models.Extension{}, &models.Destination{},
		&models.Gateway{}, &models.RoutingGrant{}, &models.DefaultOutboundRoute{}, &models.CallBlock{}, &models.VoicemailBox{}, &models.VoicemailMessage{},
		&models.TranscriptSummary{}, &models.OnCallList{}, &models.OnCallAlert{}); err != nil {
		t.Fatal(err)
	}
	gw2 := uint(2)
	for _, v := range []interface{}{
		&models.Tenant{ID: 1, Name: "Harbour", Domain: "one.test", Enabled: true},
		&models.Extension{TenantID: 1, Extension: "1001", Enabled: true, DoNotDisturb: true},
		&models.Destination{TenantID: 1, DestinationNumber: "+15125550142", Enabled: true},
		&models.Gateway{GatewayName: "main", Enabled: true},
		&models.Gateway{GatewayName: "spare", Enabled: true},
		&models.DefaultOutboundRoute{Name: "Long Distance", DigitPrefix: "+1", Enabled: true, GatewayID: 1, Gateway2ID: &gw2},
	} {
		if err := db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	f := &fixture{t: t, db: db, d: &fakeDialer{replies: map[string]error{}}, now: time.Now()}
	f.box = models.VoicemailBox{TenantID: 1, Extension: "9000", Enabled: true}
	db.Create(&f.box)
	l.TenantID, l.BoxID, l.CallFrom, l.TextFrom = 1, f.box.ID, "+15125550142", "+15125550142"
	if l.WaitMinutes == 0 {
		l.WaitMinutes = 5
	}
	if err := db.Create(&l).Error; err != nil {
		t.Fatal(err)
	}
	f.w = &Worker{DB: db, Dialer: f.d, Now: func() time.Time { return f.now },
		SendText:  func(_ uint, from, to, body string) error { f.texts = append(f.texts, to+" "+body); return nil },
		SendEmail: func(_ uint, to, subject, body string) error { f.emails = append(f.emails, to+" "+body); return nil },
		Lamp:      func(string, string, int, int) { f.lamps++ }}
	return f
}

func (f *fixture) leave() *models.VoicemailMessage {
	f.t.Helper()
	m := &models.VoicemailMessage{TenantID: 1, BoxID: f.box.ID, CallerIDNumber: "+15125559001", Duration: 14, RecordedAt: f.now, IsNew: true}
	if err := f.db.Create(m).Error; err != nil {
		f.t.Fatal(err)
	}
	Raise(f.db, &f.box, "After Hours", m)
	return m
}

func (f *fixture) tick() { f.now = f.now.Add(time.Second); f.w.Tick(); f.w.Wait() }

func (f *fixture) alert(m *models.VoicemailMessage) models.OnCallAlert {
	f.t.Helper()
	var a models.OnCallAlert
	if err := f.db.Where("message_id = ?", m.ID).First(&a).Error; err != nil {
		f.t.Fatal(err)
	}
	return a
}

var (
	ann = models.OnCallContact{Name: "Ann", Number: "+15125550001", By: models.OnCallByCall}
	bob = models.OnCallContact{Name: "Bob", Number: "1001", By: models.OnCallByCall}
	cat = models.OnCallContact{Name: "Cat", Number: "+15125550003", By: models.OnCallByText}
)

func TestPassedAlongUntilTaken(t *testing.T) {
	f := setup(t, models.OnCallList{Enabled: true, Rounds: 1, Contacts: []models.OnCallContact{ann, bob}})
	f.d.replies["15125550001"] = errors.New("-ERR NO_ANSWER")
	m := f.leave()
	Raise(f.db, &f.box, "After Hours", m) // the same message twice: one alert
	f.tick()
	if len(f.d.calls) != 1 || !strings.Contains(f.d.calls[0], "sofia/gateway/main/") {
		t.Fatalf("calls %v", f.d.calls)
	}
	f.tick()
	if len(f.d.calls) != 2 || !strings.Contains(f.d.calls[1], "user/1001@one.test") {
		t.Fatalf("the next person, do not disturb or not: %v", f.d.calls)
	}
	a, ok := Answered(f.db, 1, f.alert(m).CallUUID)
	if !ok {
		t.Fatal("answered call not matched")
	}
	if _, again := Answered(f.db, 1, a.CallUUID); again {
		t.Error("matched twice")
	}
	f.tick() // still talking: nobody else is called
	if !Take(f.db, a) {
		t.Fatal("couldn't take it")
	}
	f.tick()
	got := f.alert(m)
	if got.Status != models.OnCallTaken || got.TakenBy != "Bob" || len(got.Steps) != 2 || got.Steps[0].Result != "No answer" ||
		got.Steps[1].Result != "Took it" || got.ClosedAt == nil || len(f.d.calls) != 2 || len(f.emails) != 0 {
		t.Errorf("%+v, %d calls", got, len(f.d.calls))
	}
}

func TestRoundsThenMissed(t *testing.T) {
	f := setup(t, models.OnCallList{Enabled: true, Rounds: 2, MissedEmail: "boss@one.test", Contacts: []models.OnCallContact{bob}})
	f.d.replies["user/1001"] = errors.New("-ERR USER_BUSY")
	m := f.leave()
	f.tick()
	f.tick()
	if len(f.d.calls) != 1 {
		t.Fatalf("a pause comes between rounds: %d calls", len(f.d.calls))
	}
	f.now = f.now.Add(5 * time.Minute)
	f.tick()
	f.tick()
	a := f.alert(m)
	if len(f.d.calls) != 2 || a.Status != models.OnCallMissed || len(f.emails) != 1 || !strings.Contains(f.emails[0], "Bob (1001): Busy") {
		t.Errorf("%d calls, %+v, %v", len(f.d.calls), a, f.emails)
	}
	f.tick()
	if len(f.emails) != 1 {
		t.Error("told more than once")
	}
}

func TestTextWaitsAndListeningStopsIt(t *testing.T) {
	f := setup(t, models.OnCallList{Enabled: true, Rounds: 1, Contacts: []models.OnCallContact{cat, bob}})
	m := f.leave()
	f.tick()
	f.tick()
	if len(f.texts) != 1 || len(f.d.calls) != 0 || !strings.Contains(f.texts[0], "New voicemail in After Hours from +15125559001") {
		t.Fatalf("%v %v", f.texts, f.d.calls)
	}
	f.db.Model(m).Update("is_new", false)
	f.now = f.now.Add(6 * time.Minute)
	f.tick()
	if a := f.alert(m); a.Status != models.OnCallListened || len(f.d.calls) != 0 {
		t.Errorf("%+v", a)
	}
}

func TestFailedTextMovesOnAtOnce(t *testing.T) {
	f := setup(t, models.OnCallList{Enabled: true, Rounds: 1, Contacts: []models.OnCallContact{cat, bob}})
	f.w.SendText = func(uint, string, string, string) error { return errors.New("no connector") }
	m := f.leave()
	f.tick()
	f.tick()
	if a := f.alert(m); len(f.d.calls) != 1 || a.Steps[0].Result != "Text not sent: no connector" {
		t.Errorf("%d calls, %+v", len(f.d.calls), a.Steps)
	}
}

func TestLostCallMovesOn(t *testing.T) {
	f := setup(t, models.OnCallList{Enabled: true, Rounds: 1, Contacts: []models.OnCallContact{ann, bob}})
	m := f.leave()
	f.tick() // answered, but its script never reported (a restart)
	f.now = f.now.Add(lostAfter + time.Second)
	f.tick()
	f.tick()
	if a := f.alert(m); len(f.d.calls) != 2 || a.Step != 1 {
		t.Errorf("%d calls, %+v", len(f.d.calls), a)
	}
}

func TestSecondGatewayAndOneCallAtATime(t *testing.T) {
	f := setup(t, models.OnCallList{Enabled: true, Rounds: 1, Contacts: []models.OnCallContact{ann}})
	f.d.replies["gateway/main/"] = errors.New("-ERR NETWORK_OUT_OF_ORDER")
	f.leave()
	f.leave()
	f.tick()
	if len(f.d.calls) != 2 || !strings.Contains(f.d.calls[1], "gateway/spare/") {
		t.Errorf("one message at a time, over both gateways: %v", f.d.calls)
	}
}

func TestTurnedOffAndOld(t *testing.T) {
	f := setup(t, models.OnCallList{Enabled: true, Rounds: 1, Contacts: []models.OnCallContact{bob}})
	old, off := f.leave(), f.leave()
	f.db.Model(&models.OnCallAlert{}).Where("message_id = ?", old.ID).Update("created_at", f.now.Add(-25*time.Hour))
	f.db.Model(&models.OnCallAlert{}).Where("message_id = ?", off.ID).Update("next_at", f.now.Add(time.Hour))
	f.tick()
	if a := f.alert(old); a.Status != models.OnCallMissed {
		t.Errorf("old: %+v", a)
	}
	f.db.Model(&models.OnCallList{}).Where("box_id = ?", f.box.ID).Update("enabled", false)
	f.tick()
	if a := f.alert(off); a.Status != models.OnCallCancelled || len(f.d.calls) != 0 {
		t.Errorf("off: %+v, %v", a, f.d.calls)
	}
	n := f.leave()
	var count int64
	f.db.Model(&models.OnCallAlert{}).Where("message_id = ?", n.ID).Count(&count)
	if count != 0 {
		t.Error("alert raised with the list off")
	}
}

// Delete after emailing waits for the alert, so the people on call can
// still listen.
func TestDeleteHeldUntilOver(t *testing.T) {
	f := setup(t, models.OnCallList{Enabled: true, Rounds: 1, Contacts: []models.OnCallContact{bob}})
	m := f.leave()
	if !HoldDelete(f.db, m.ID) {
		t.Fatal("not held")
	}
	f.tick()
	left := func() (n int64) { f.db.Model(&models.VoicemailMessage{}).Count(&n); return }
	if left() != 1 {
		t.Fatal("deleted during the alert")
	}
	if !Stop(f.db, 1, f.alert(m).ID) || Stop(f.db, 1, f.alert(m).ID) {
		t.Error("stop works once")
	}
	f.tick()
	if left() != 0 || f.lamps != 1 {
		t.Errorf("%d left, %d lamps", left(), f.lamps)
	}
	if HoldDelete(f.db, m.ID) {
		t.Error("held after it was over")
	}
}
