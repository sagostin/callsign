package emergency

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"callsign/models"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type sent struct{ kind, to, subject, body string }

func newNotifier(t *testing.T) (*Notifier, *gorm.DB, func() []sent) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+uuid.NewString()+"?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Tenant{}, &models.Extension{}, &models.Location{}, &models.SystemNumber{}, &models.EmergencyAlerts{},
		&models.EmergencyCall{}, &models.EventSubscription{}, &models.EventOutbox{}); err != nil {
		t.Fatal(err)
	}
	if conn, err := db.DB(); err == nil {
		conn.SetMaxOpenConns(1)
	}
	must := func(v interface{}) {
		t.Helper()
		if err := db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	must(&models.Tenant{ID: 1, Name: "Harbour Dental", Domain: "pbx.test", Settings: `{"timezone":"America/New_York"}`})
	must(&models.Location{ID: 1, TenantID: 1, Name: "Front office", Address1: "1 Main St", City: "Portland", State: "ME", ZipCode: "04101", CallerID: "+12075550100", IsDefault: true})
	must(&models.Location{ID: 2, TenantID: 1, Name: "Lab", Address1: "9 Dock Rd", City: "Portland", CallerID: "+12075550199"})
	lab := uint(2)
	must(&models.Extension{TenantID: 1, Extension: "1001", Enabled: true, EffectiveCallerIDName: "Dr Lee", LocationID: &lab})
	must(&models.Extension{TenantID: 1, Extension: "1002", Enabled: true})
	must(&models.EmergencyAlerts{TenantID: 1, Emails: []string{"desk@example.com", "boss@example.com"}, Phones: []string{"+12075550111"}, TextFrom: "+12075550100"})

	var mu sync.Mutex
	var out []sent
	n := &Notifier{DB: db}
	n.SendEmail = func(_ uint, to, subject, body string) error {
		mu.Lock()
		defer mu.Unlock()
		out = append(out, sent{"email", to, subject, body})
		return nil
	}
	n.SendText = func(_ uint, from, to, body string) error {
		mu.Lock()
		defer mu.Unlock()
		out = append(out, sent{"text from " + from, to, "", body})
		return nil
	}
	return n, db, func() []sent { mu.Lock(); defer mu.Unlock(); return append([]sent{}, out...) }
}

var at = time.Date(2026, 12, 25, 17, 4, 5, 0, time.UTC)

func TestRaise(t *testing.T) {
	n, db, sentSoFar := newNotifier(t)
	call := Call{TenantID: 1, CallID: "A", Number: "911", Extension: "1001", At: at}
	n.Raise(call)
	n.Raise(call) // the same call again
	got := sentSoFar()
	if len(got) != 3 {
		t.Fatalf("%d alerts, want one for each person: %+v", len(got), got)
	}
	for _, s := range got {
		want := []string{"911", "Dr Lee (1001)", "Lab, 9 Dock Rd, Portland", "+12075550199", "12:04"}
		if s.kind == "email" {
			want = append(want, "EMERGENCY CALL")
		}
		for _, w := range want {
			if !strings.Contains(s.subject+s.body, w) {
				t.Errorf("%s to %s doesn't say %q:\n%s\n%s", s.kind, s.to, w, s.subject, s.body)
			}
		}
	}
	var row models.EmergencyCall
	db.First(&row)
	if len(row.Deliveries) != 3 || row.Deliveries[0].Status != "sent" || row.Deliveries[2].Status != "queued" {
		t.Errorf("recorded: %+v", row.Deliveries)
	}
}

// An extension with no location of its own is at the default one, and 933
// isn't an emergency.
func TestAddressCheckFromTheDefaultLocation(t *testing.T) {
	n, _, sentSoFar := newNotifier(t)
	n.Raise(Call{TenantID: 1, CallID: "A", Number: "933", Extension: "1002", At: at})
	for _, s := range sentSoFar() {
		if strings.Contains(s.subject+s.body, "EMERGENCY") || !strings.Contains(s.body, "Front office, 1 Main St, Portland, ME 04101") {
			t.Errorf("%s: %s\n%s", s.kind, s.subject, s.body)
		}
	}
}

// One person's mail failing is retried and recorded, and doesn't stop the rest.
func TestFailuresAreRetriedAndRecorded(t *testing.T) {
	n, db, sentSoFar := newNotifier(t)
	ok, tries := n.SendEmail, 0
	n.Retry = []time.Duration{0, 0}
	n.SendEmail = func(id uint, to, subject, body string) error {
		if to == "boss@example.com" {
			tries++
			return errors.New("mailbox full")
		}
		return ok(id, to, subject, body)
	}
	n.Raise(Call{TenantID: 1, CallID: "A", Number: "911", Extension: "1001", At: at})
	var row models.EmergencyCall
	db.First(&row)
	if tries != 3 || len(sentSoFar()) != 2 || row.Deliveries[1].Status != "failed" || row.Deliveries[1].Error != "mailbox full" {
		t.Errorf("%d tries, %d sent, recorded %+v", tries, len(sentSoFar()), row.Deliveries)
	}
}

// The call record raises the alert only when the live event didn't.
func TestFromRecord(t *testing.T) {
	n, db, sentSoFar := newNotifier(t)
	call := Call{TenantID: 1, CallID: "A", Number: "911", Extension: "1001", At: at}
	n.Raise(call)
	leg := call
	leg.CallID = "A-other-leg"
	n.FromRecord(leg, at.Add(time.Minute))
	if len(sentSoFar()) != 3 {
		t.Fatalf("the same call was raised twice: %d alerts", len(sentSoFar()))
	}
	n.FromRecord(Call{TenantID: 1, CallID: "B", Number: "911", Extension: "1002", At: at.Add(time.Hour)}, at.Add(time.Hour+time.Minute))
	var rows int64
	db.Model(&models.EmergencyCall{}).Count(&rows)
	if len(sentSoFar()) != 6 || rows != 2 {
		t.Errorf("a call only its record knows of: %d alerts, %d calls", len(sentSoFar()), rows)
	}
}

func TestTestAlert(t *testing.T) {
	n, db, sentSoFar := newNotifier(t)
	ds := n.Test(1, models.EmergencyAlertsOf(db, 1))
	var rows int64
	db.Model(&models.EmergencyCall{}).Count(&rows)
	if len(ds) != 3 || ds[0].Status != "sent" || rows != 0 {
		t.Errorf("%+v, %d calls recorded", ds, rows)
	}
	for _, s := range sentSoFar() {
		if !strings.Contains(strings.ToLower(s.subject+s.body), "test") {
			t.Errorf("doesn't say it's a test: %+v", s)
		}
	}
}
