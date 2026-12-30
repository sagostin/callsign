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

// 1001 answers and transfers the call to 1002 (a SIP REFER): its leg
// leaves with where it sent the call, and the call carries on to 1002.
func TestCallEventsBlindTransfer(t *testing.T) {
	tr, got := trackerForTest(t)
	caller := legEvent{CallID: "C", LegID: "C", Domain: "pbx.test", CallerNumber: "+16045550199", Destination: "1001", CallDirection: "inbound"}
	first := legEvent{CallID: "C", LegID: "B1", CallerNumber: "+16045550199", Destination: "web_1001_x", DialedUser: "1001", Extension: "1001"}
	second := legEvent{CallID: "C", LegID: "B2", CallerNumber: "+16045550199", Destination: "1002", DialedUser: "1002", Extension: "1002"}
	for _, s := range []struct {
		e          legEvent
		name       string
		at         int
		transferTo string
	}{
		{caller, "CHANNEL_CREATE", 0, ""},
		{first, "CHANNEL_CREATE", 0, ""},
		{first, "CHANNEL_PROGRESS", 0, ""},
		{first, "CHANNEL_ANSWER", 4, ""},
		{caller, "CHANNEL_ANSWER", 4, ""},
		{first, "CHANNEL_HANGUP_COMPLETE", 20, "blind:sip:1002@pbx.test"},
		{second, "CHANNEL_CREATE", 20, ""},
		{second, "CHANNEL_PROGRESS", 20, ""},
		{second, "CHANNEL_ANSWER", 25, ""},
		{second, "CHANNEL_HANGUP_COMPLETE", 85, ""},
		{caller, "CHANNEL_HANGUP_COMPLETE", 85, ""},
	} {
		e := s.e
		e.Name, e.At, e.TransferTo = s.name, at(s.at), s.transferTo
		if s.name == "CHANNEL_HANGUP_COMPLETE" {
			e.HangupCause = "NORMAL_CLEARING"
		}
		if s.transferTo != "" {
			e.CallID = e.LegID // FreeSWITCH can move the leg to a call id of its own first
		}
		tr.handle(e)
	}
	if len(tr.calls) != 0 || len(tr.legs) != 0 {
		t.Fatalf("kept calls %v, legs %v", tr.calls, tr.legs)
	}
	expect(t, summary(*got, "direction", "extension", "ringing_extension", "answered_extension", "transferred_by", "transfer_to", "transfer_type", "billsec"), []string{
		"call.started direction=inbound extension=1001",
		"call.ringing direction=inbound extension=1001 ringing_extension=1001",
		"call.answered direction=inbound extension=1001 answered_extension=1001",
		"call.transferred direction=inbound extension=1001 transferred_by=1001 transfer_to=1002 transfer_type=blind",
		"call.ringing direction=inbound extension=1001 ringing_extension=1002",
		"call.answered direction=inbound extension=1001 answered_extension=1002",
		"call.ended direction=inbound extension=1001 billsec=81",
	})
}

// A queue rings its agent as a call of its own, whose first leg is the
// agent's. The agent asks someone first (*2), then joins them.
func TestCallEventsQueueAgentTransfer(t *testing.T) {
	tr, got := trackerForTest(t)
	agent := legEvent{CallID: "Q", LegID: "Q", Domain: "pbx.test", CallerNumber: "+16045550199", Destination: "1001", CallDirection: "inbound", DialedUser: "1001", Extension: "1001"}
	for _, s := range []struct {
		name, to string
		at       int
	}{{"CHANNEL_CREATE", "", 0}, {"CHANNEL_HOLD", "", 5}, {"CHANNEL_HANGUP_COMPLETE", "attended:1002", 9}} {
		e := agent
		e.Name, e.At, e.TransferTo = s.name, at(s.at), s.to
		tr.handle(e)
	}
	expect(t, summary(*got, "from", "held_by", "transferred_by", "transfer_to", "transfer_type"), []string{
		"call.started from=+16045550199",
		"call.held from=+16045550199 held_by=1001",
		"call.transferred from=+16045550199 transferred_by=1001 transfer_to=1002 transfer_type=attended",
		"call.ended from=+16045550199",
	})
}

// FreeSWITCH can give a leg a call id of its own; a leg placed under that id
// belongs to the same call.
func TestCallEventsLegUnderAMovedID(t *testing.T) {
	tr, got := trackerForTest(t)
	for _, e := range []legEvent{
		{Name: "CHANNEL_CREATE", CallID: "C", LegID: "C", Domain: "pbx.test", CallerNumber: "+16045550199", Destination: "1001", CallDirection: "inbound"},
		{Name: "CHANNEL_CREATE", CallID: "C", LegID: "B", DialedUser: "1001", Extension: "1001"},
		{Name: "CHANNEL_CREATE", CallID: "B", LegID: "D", Domain: "pbx.test", DialedUser: "1002", Extension: "1002"},
	} {
		e.At = t0
		tr.handle(e)
	}
	if len(*got) != 1 || len(tr.calls) != 1 {
		t.Fatalf("events %v, calls %v", summary(*got), tr.calls)
	}
}

func TestTransferTarget(t *testing.T) {
	for in, want := range map[string]string{"1002": "1002", "sip:1002@pbx.test": "1002", "<sip:+16045550100@pbx.test>": "+16045550100", "1002@pbx.test": "1002"} {
		if got := transferTarget(in); got != want {
			t.Errorf("transferTarget(%q) = %q, want %q", in, got, want)
		}
	}
}

type step struct {
	leg  legEvent
	name string
	at   int
}

func play(tr *callTracker, steps []step) {
	for _, s := range steps {
		e := s.leg
		e.Name, e.At = s.name, at(s.at)
		if s.name == "CHANNEL_HANGUP_COMPLETE" && e.HangupCause == "" {
			e.HangupCause = "NORMAL_CLEARING"
		}
		if s.name != "CHANNEL_HANGUP_COMPLETE" { // these are only set as the leg leaves
			e.ReplacedBy, e.ConsultLeg, e.Disposition = "", "", ""
		}
		tr.handle(e)
	}
}

// Attended transfers, with the legs and order recorded from FreeSWITCH.
func TestCallEventsAttendedTransfer(t *testing.T) {
	const create, answer, hangup = "CHANNEL_CREATE", "CHANNEL_ANSWER", "CHANNEL_HANGUP_COMPLETE"
	keys := []string{"call_id", "held_by", "answered_extension", "transferred_by", "transfer_to", "transfer_type", "consult_call_id", "duration"}

	// Someone calls 1001, who calls 1002 and then joins them.
	caller := legEvent{CallID: "A", LegID: "A", Domain: "pbx.test", CallerNumber: "+16045550199", Destination: "1001", CallDirection: "inbound"}
	desk := legEvent{CallID: "A", LegID: "A1", CallerNumber: "+16045550199", Destination: "1001", DialedUser: "1001", Extension: "1001",
		ReplacedBy: "B1", ConsultLeg: "B", Disposition: "recv_replace"}
	second := legEvent{CallID: "B", LegID: "B", Domain: "pbx.test", CallerNumber: "1001", Destination: "1002", Extension: "1001", Disposition: "replaced"}
	target := legEvent{CallID: "B", LegID: "B1", CallerNumber: "1001", Destination: "1002", DialedUser: "1002", Extension: "1002"}
	talking := []step{{caller, create, 0}, {desk, create, 0}, {desk, answer, 2}, {caller, answer, 2},
		{second, create, 10}, {target, create, 10}, {target, answer, 12}, {second, answer, 12}}
	joined := target
	joined.CallID = "A" // FreeSWITCH moves the leg to the first call's id
	over := []step{{joined, hangup, 60}, {caller, hangup, 60}}
	want := []string{
		"call.started call_id=A",
		"call.answered call_id=A answered_extension=1001",
		"call.started call_id=B",
		"call.answered call_id=B answered_extension=1002",
		"call.transferred call_id=A transferred_by=1001 transfer_to=1002 transfer_type=attended consult_call_id=B",
		"call.ended call_id=B duration=10",
		"call.ended call_id=A duration=60",
	}
	for name, leaving := range map[string][]step{
		"second leg leaves first": {{second, hangup, 20}, {desk, hangup, 20}},
		"first leg leaves first":  {{desk, hangup, 20}, {second, hangup, 20}},
	} {
		t.Run(name, func(t *testing.T) {
			tr, got := trackerForTest(t)
			play(tr, append(append(append([]step{}, talking...), leaving...), over...))
			expect(t, summary(*got, keys...), want)
			if len(tr.calls) != 0 || len(tr.legs) != 0 {
				t.Fatalf("kept calls %v, legs %v", tr.calls, tr.legs)
			}
		})
	}

	// 1001 placed both calls, so each call's first leg is the one leaving.
	t.Run("placed both calls", func(t *testing.T) {
		tr, got := trackerForTest(t)
		mine := legEvent{CallID: "A", LegID: "A", Domain: "pbx.test", CallerNumber: "1001", Destination: "+16045550199", Extension: "1001",
			ReplacedBy: "B1", ConsultLeg: "B", Disposition: "recv_replace"}
		outside := legEvent{CallID: "A", LegID: "A1", CallerNumber: "1001", Destination: "+16045550199"}
		left := outside
		left.CallID = "A1"
		// FreeSWITCH copies who was called onto the caller's leg.
		connected := mine
		connected.DialedUser, connected.Extension = "1002", "1002"
		play(tr, []step{{mine, create, 0}, {outside, create, 0}, {outside, answer, 2}, {connected, answer, 2}, {connected, "CHANNEL_HOLD", 9},
			{second, create, 10}, {target, create, 10}, {target, answer, 12}, {second, answer, 12},
			{second, hangup, 20}, {connected, hangup, 20}, {joined, hangup, 60}, {left, hangup, 60}})
		expect(t, summary(*got, keys...), []string{
			"call.started call_id=A",
			"call.answered call_id=A",
			"call.held call_id=A held_by=1001",
			"call.started call_id=B",
			"call.answered call_id=B answered_extension=1002",
			"call.transferred call_id=A transferred_by=1001 transfer_to=1002 transfer_type=attended consult_call_id=B",
			"call.ended call_id=B duration=10",
			"call.ended call_id=A duration=60",
		})
	})

	// The second call was to the phone system (voicemail, a menu): it has
	// one leg, and ends before the first call says it was transferred.
	t.Run("to the phone system", func(t *testing.T) {
		tr, got := trackerForTest(t)
		sys, d := second, desk
		sys.Destination, d.ReplacedBy = "*98", ""
		play(tr, []step{{caller, create, 0}, {d, create, 0}, {d, answer, 2}, {caller, answer, 2},
			{sys, create, 10}, {sys, answer, 10}, {sys, hangup, 20}, {d, hangup, 20}, {caller, hangup, 60}})
		expect(t, summary(*got, keys...), []string{
			"call.started call_id=A",
			"call.answered call_id=A answered_extension=1001",
			"call.started call_id=B",
			"call.answered call_id=B",
			"call.ended call_id=B duration=10",
			"call.transferred call_id=A transferred_by=1001 transfer_to=*98 transfer_type=attended consult_call_id=B",
			"call.ended call_id=A duration=60",
		})
		if len(tr.consults) != 0 {
			t.Fatalf("kept consults %v", tr.consults)
		}
	})
}

// The alert is raised once, however the call gets to an emergency number.
func TestEmergencyCalls(t *testing.T) {
	leg := func(name, id, dest string) legEvent {
		return legEvent{Name: name, CallID: "A", LegID: id, Domain: "pbx.test", CallerNumber: "1001", Extension: "1001", Destination: dest, At: at(0)}
	}
	desk := leg("CHANNEL_PROGRESS", "B", "1002")
	desk.DialedUser, desk.Extension = "1002", "1002"
	late := leg("CHANNEL_CREATE", "A", "911")
	late.Domain = ""
	for name, tc := range map[string]struct {
		events []legEvent
		want   string
	}{
		"dialled":                   {[]legEvent{leg("CHANNEL_CREATE", "A", "911"), leg("CHANNEL_CREATE", "B", "911"), leg("CHANNEL_ANSWER", "B", "911")}, "911 from 1001"},
		"tenant known later":        {[]legEvent{late, leg("CHANNEL_PROGRESS", "A", "911")}, "911 from 1001"},
		"after a prefix":            {[]legEvent{leg("CHANNEL_CREATE", "A", "9911"), leg("CHANNEL_CREATE", "B", "911")}, "911 from 1001"},
		"transferred there":         {[]legEvent{leg("CHANNEL_CREATE", "A", "1002"), desk, leg("CHANNEL_CREATE", "C", "911")}, "911 from 1001"},
		"an ordinary call":          {[]legEvent{leg("CHANNEL_CREATE", "A", "1002"), desk}, ""},
		"an extension numbered 110": {[]legEvent{leg("CHANNEL_CREATE", "A", "110")}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			tr, _ := trackerForTest(t)
			if err := tr.db.AutoMigrate(models.NumberModels()...); err != nil {
				t.Fatal(err)
			}
			tr.db.Create(&models.Extension{TenantID: 1, Extension: "110", Enabled: true})
			var got []string
			tr.emergency = func(tenantID uint, callID, number, from string, _ time.Time) {
				got = append(got, number+" from "+from)
			}
			for _, e := range tc.events {
				tr.handle(e)
			}
			if strings.Join(got, "; ") != tc.want {
				t.Errorf("raised %q, want %q", got, tc.want)
			}
		})
	}
}

// A domain given to a new tenant takes its calls along; they used to stay
// with the old one, emergency alerts included, until a restart.
func TestCallEventsDomainChangesTenant(t *testing.T) {
	tr, _ := trackerForTest(t)
	e := legEvent{Domain: "PBX.test"}
	if id := tr.tenantOf(e); id != 1 {
		t.Fatalf("tenant %d", id)
	}
	tr.db.Unscoped().Delete(&models.Tenant{}, 1)
	next := models.Tenant{Name: "Next", Domain: "pbx.test"}
	if err := tr.db.Create(&next).Error; err != nil {
		t.Fatal(err)
	}
	if id := tr.tenantOf(e); id != next.ID {
		t.Errorf("tenant %d, want %d", id, next.ID)
	}
}
