package esl

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"callsign/models"
	"callsign/services/events"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type raised struct {
	tenant uint
	typ    string
	data   map[string]interface{}
	opt    events.Options
}

func trackerForTest(t *testing.T) (*callTracker, *[]raised) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+uuid.NewString()+"?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Tenant{}, &models.Extension{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&models.Tenant{Name: "Harbour Dental", Domain: "pbx.test"})
	db.Create(&models.Extension{TenantID: 1, Extension: "1001", Enabled: true, EffectiveCallerIDName: "Dr Lee"})
	db.Create(&models.Extension{TenantID: 1, Extension: "1002", Enabled: true})
	tr := newCallTracker(db)
	var got []raised
	tr.publish = func(tenantID uint, typ string, data interface{}, opt events.Options) {
		got = append(got, raised{tenantID, typ, data.(map[string]interface{}), opt})
	}
	return tr, &got
}

// summary lists the raised events as "type key=value...", for comparing.
func summary(got []raised, keys ...string) []string {
	var out []string
	for _, r := range got {
		s := r.typ
		for _, k := range keys {
			if v, ok := r.data[k]; ok {
				s += fmt.Sprintf(" %s=%v", k, v)
			}
		}
		out = append(out, s)
	}
	return out
}

func expect(t *testing.T, got, want []string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

var t0 = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

func at(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }

// A phone calls another extension, which answers, holds and hangs up.
func TestCallEventsInternalCall(t *testing.T) {
	tr, got := trackerForTest(t)
	a := legEvent{CallID: "A", LegID: "A", Domain: "pbx.test", CallerNumber: "web_1001_x", CallerName: "web_1001_x", Destination: "1002", Extension: "1001"}
	b := legEvent{CallID: "A", LegID: "B", CallerNumber: "1001", Destination: "1002", DialedUser: "1002", Extension: "1002"}
	step := func(e legEvent, name string, s int, cause string) {
		e.Name, e.At, e.HangupCause = name, at(s), cause
		tr.handle(e)
	}
	step(a, "CHANNEL_CREATE", 0, "")
	step(b, "CHANNEL_CREATE", 1, "")
	step(a, "CHANNEL_PROGRESS_MEDIA", 1, "") // ringback to the caller: not ringing
	step(b, "CHANNEL_PROGRESS", 1, "")
	step(b, "CHANNEL_ANSWER", 5, "")
	step(a, "CHANNEL_ANSWER", 5, "") // follows the extension's answer: not a second one
	step(b, "CHANNEL_HOLD", 10, "")
	step(b, "CHANNEL_UNHOLD", 15, "")
	step(b, "CHANNEL_HANGUP_COMPLETE", 65, "NORMAL_CLEARING")
	step(a, "CHANNEL_HANGUP_COMPLETE", 65, "NORMAL_CLEARING")

	expect(t, summary(*got, "direction", "from", "from_name", "to", "extension", "ringing_extension", "answered_by", "answered_extension", "held_by", "duration", "billsec", "disposition"), []string{
		"call.started direction=internal from=1001 from_name=Dr Lee to=1002 extension=1001",
		"call.ringing direction=internal from=1001 from_name=Dr Lee to=1002 extension=1001 ringing_extension=1002",
		"call.answered direction=internal from=1001 from_name=Dr Lee to=1002 extension=1001 answered_by=extension answered_extension=1002",
		"call.held direction=internal from=1001 from_name=Dr Lee to=1002 extension=1001 held_by=1002",
		"call.resumed direction=internal from=1001 from_name=Dr Lee to=1002 extension=1001 held_by=1002",
		"call.ended direction=internal from=1001 from_name=Dr Lee to=1002 extension=1001 duration=65 billsec=60 disposition=answered",
	})
	for _, r := range *got {
		if r.tenant != 1 || r.data["call_id"] != "A" || r.opt.OrderKey != "call:A" || !r.opt.Internal {
			t.Fatalf("%s: tenant %d, call %v, %+v", r.typ, r.tenant, r.data["call_id"], r.opt)
		}
	}
	if len(tr.calls) != 0 {
		t.Fatalf("call kept after hangup: %v", tr.calls)
	}
}

// An originated call only gets its domain once the dialplan runs, after
// the extension starts ringing: events wait for the tenant, then come in
// order. The loopback leg of another call id never gets a tenant and
// raises nothing.
func TestCallEventsTenantKnownLate(t *testing.T) {
	tr, got := trackerForTest(t)
	lbA := legEvent{CallID: "LA", LegID: "LA", Loopback: true, CallerNumber: "1002", Destination: "1001"}
	lbB := legEvent{CallID: "LB", LegID: "LB", Loopback: true, CallerNumber: "1002", CallerName: "Reception", Destination: "1001"}
	phone := legEvent{CallID: "LB", LegID: "P", CallerNumber: "1002", Destination: "igev72ul", DialedUser: "1001", Extension: "1001"}
	step := func(e legEvent, name string, s int, tenant bool) {
		e.Name, e.At = name, at(s)
		if tenant {
			e.Domain = "pbx.test"
		}
		tr.handle(e)
	}
	step(lbA, "CHANNEL_CREATE", 0, false)
	step(lbB, "CHANNEL_CREATE", 0, false)
	step(phone, "CHANNEL_CREATE", 0, false)
	step(phone, "CHANNEL_PROGRESS", 1, false)
	if len(*got) != 0 {
		t.Fatalf("raised before the tenant was known: %v", summary(*got))
	}
	step(lbB, "CHANNEL_PROGRESS_MEDIA", 1, true)
	step(phone, "CHANNEL_ANSWER", 3, false)
	step(lbA, "CHANNEL_ANSWER", 3, false)
	step(lbB, "CHANNEL_ANSWER", 3, true)
	step(phone, "CHANNEL_HANGUP_COMPLETE", 9, false)
	step(lbB, "CHANNEL_HANGUP_COMPLETE", 9, true)
	step(lbA, "CHANNEL_HANGUP_COMPLETE", 9, false)

	expect(t, summary(*got, "direction", "from", "from_name", "to", "ringing_extension", "answered_by", "answered_extension", "extension", "billsec"), []string{
		"call.started direction=internal from=1002 from_name=Reception to=1001 extension=1002",
		"call.ringing direction=internal from=1002 from_name=Reception to=1001 ringing_extension=1001 extension=1002",
		"call.answered direction=internal from=1002 from_name=Reception to=1001 answered_by=extension answered_extension=1001 extension=1002",
		"call.ended direction=internal from=1002 from_name=Reception to=1001 extension=1002 billsec=6",
	})
	if len(tr.calls) != 0 {
		t.Fatalf("calls kept: %v", tr.calls)
	}
}

// A call voicemail answers is answered by the phone system; one nobody
// answers ends as cancelled when the caller hangs up.
func TestCallEventsSystemAnswerAndCancel(t *testing.T) {
	tr, got := trackerForTest(t)
	vm := legEvent{CallID: "V", LegID: "V", Domain: "pbx.test", Extension: "1001", CallerNumber: "web_1001_x", Destination: "1002"}
	for _, s := range []struct {
		name  string
		at    int
		cause string
	}{{"CHANNEL_CREATE", 0, ""}, {"CHANNEL_ANSWER", 20, ""}, {"CHANNEL_HANGUP_COMPLETE", 50, "NORMAL_CLEARING"}} {
		e := vm
		e.Name, e.At, e.HangupCause = s.name, at(s.at), s.cause
		tr.handle(e)
	}
	in := legEvent{CallID: "I", LegID: "I", CallerNumber: "+16045550199", Destination: "+16045550100"}
	ring := legEvent{CallID: "I", LegID: "R", CallerNumber: "+16045550199", Destination: "1001", DialedUser: "1001", Extension: "1001"}
	for _, s := range []struct {
		e      legEvent
		name   string
		at     int
		cause  string
		tenant bool
	}{
		{in, "CHANNEL_CREATE", 100, "", false},
		{in, "CHANNEL_PROGRESS_MEDIA", 101, "", true}, // the number's route sets the domain and direction
		{ring, "CHANNEL_CREATE", 101, "", false},
		{ring, "CHANNEL_PROGRESS", 101, "", false},
		{ring, "CHANNEL_HANGUP_COMPLETE", 108, "ORIGINATOR_CANCEL", false},
		{in, "CHANNEL_HANGUP_COMPLETE", 108, "ORIGINATOR_CANCEL", true},
	} {
		e := s.e
		e.Name, e.At, e.HangupCause = s.name, at(s.at), s.cause
		if s.tenant {
			e.Domain, e.CallDirection = "pbx.test", "inbound"
		}
		tr.handle(e)
	}
	expect(t, summary(*got, "direction", "from", "to", "did", "extension", "ringing_extension", "answered_by", "duration", "billsec", "disposition", "hangup_cause"), []string{
		"call.started direction=internal from=1001 to=1002 extension=1001",
		"call.answered direction=internal from=1001 to=1002 extension=1001 answered_by=system",
		"call.ended direction=internal from=1001 to=1002 extension=1001 duration=50 billsec=30 disposition=answered hangup_cause=NORMAL_CLEARING",
		"call.started direction=inbound from=+16045550199 to=+16045550100 did=+16045550100",
		"call.ringing direction=inbound from=+16045550199 to=+16045550100 did=+16045550100 ringing_extension=1001",
		"call.ended direction=inbound from=+16045550199 to=+16045550100 did=+16045550100 duration=8 billsec=0 disposition=cancelled hangup_cause=ORIGINATOR_CANCEL",
	})
	for _, r := range (*got)[3:] {
		if r.opt.Internal {
			t.Fatalf("%s from outside marked internal", r.typ)
		}
	}
}

// A call on a domain no tenant has raises nothing and isn't kept.
func TestCallEventsUnknownTenant(t *testing.T) {
	tr, got := trackerForTest(t)
	e := legEvent{CallID: "X", LegID: "X", Domain: "nobody.test", CallerNumber: "1001", Destination: "1002"}
	for _, n := range []string{"CHANNEL_CREATE", "CHANNEL_ANSWER", "CHANNEL_HANGUP_COMPLETE"} {
		e.Name, e.At = n, t0
		tr.handle(e)
	}
	if len(*got) != 0 || len(tr.calls) != 0 {
		t.Fatalf("raised %v, kept %v", summary(*got), tr.calls)
	}
}
