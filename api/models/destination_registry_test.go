package models

import (
	"strconv"
	"strings"
	"testing"

	"gorm.io/gorm"
)

func destinationsDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := numbersDB(t)
	if err := db.AutoMigrate(&Tenant{}, &TenantProfile{}, &ModuleState{}, &VoicemailBox{},
		&Destination{}, &IVRMenuOption{}); err != nil {
		t.Fatal(err)
	}
	mustCreate(t, db, &Tenant{Name: "A", Domain: "a.test"})
	mustCreate(t, db, &Tenant{Name: "B", Domain: "b.test"})
	mustCreate(t, db, &Extension{TenantID: 1, Extension: "1001", EffectiveCallerIDName: "Alice", Enabled: true})
	mustCreate(t, db, &VoicemailBox{TenantID: 1, Extension: "1001", Enabled: true})
	mustCreate(t, db, &Queue{TenantID: 1, Name: "Support", Extension: "8000", Enabled: true})
	mustCreate(t, db, &RingGroup{TenantID: 1, Name: "Sales", Extension: "6000", Enabled: true})
	mustCreate(t, db, &IVRMenu{TenantID: 1, Name: "Main", Extension: "5000", Enabled: true})
	mustCreate(t, db, &Queue{TenantID: 2, Name: "Other", Extension: "8001", Enabled: true})
	return db
}

func TestResolveDestination(t *testing.T) {
	db := destinationsDB(t)
	cases := []struct {
		typ, target, app, data string
		ok                     bool
	}{
		{DestQueue, "8000", "transfer", "8000 XML a.test", true},
		{DestQueue, "1", "transfer", "8000 XML a.test", true},      // by id
		{DestQueue, "8001", "hangup", "UNALLOCATED_NUMBER", false}, // another tenant's
		{DestRingGroup, "6000", "transfer", "6000 XML a.test", true},
		{DestIVR, "5000", "transfer", "5000 XML a.test", true},
		{DestExtension, "1001", "transfer", "1001 XML a.test", true},
		{DestVoicemail, "1001", "transfer", "vmdeposit-1001 XML a.test", true},
		{DestExternal, "+15551234567", "transfer", "+15551234567 XML a.test", true},
		{DestExternal, "1001 XML public", "hangup", "UNALLOCATED_NUMBER", false},
		{DestHangup, "", "hangup", "NORMAL_CLEARING", true},
	}
	for _, c := range cases {
		a, ok := ResolveDestination(db, 1, "a.test", c.typ, c.target)
		if a.App != c.app || a.Data != c.data || ok != c.ok {
			t.Errorf("%s %q: got %s %q %v, want %s %q %v", c.typ, c.target, a.App, a.Data, ok, c.app, c.data, c.ok)
		}
	}
}

func TestValidateDestination(t *testing.T) {
	db := destinationsDB(t)
	for _, ok := range [][2]string{{"", ""}, {DestQueue, "8000"}, {DestVoicemail, "1001"}, {DestHangup, ""},
		{DestExternal, "5551234"}, {DestCustom, "anything"}, {"playback", "ivr/x.wav"}} {
		if err := ValidateDestination(db, 1, ok[0], ok[1]); err != nil {
			t.Errorf("%v: %v", ok, err)
		}
	}
	for _, bad := range []struct{ typ, target, want string }{
		{DestQueue, "8001", "doesn't exist"},
		{DestQueue, "", "choose"},
		{DestVoicemail, "2002", "doesn't exist"},
		{DestExternal, "abc", "not a phone number"},
		{"fax_to_moon", "1", "unknown destination type"},
	} {
		err := ValidateDestination(db, 1, bad.typ, bad.target)
		if err == nil || !strings.Contains(err.Error(), bad.want) {
			t.Errorf("%s %q: %v, want %q", bad.typ, bad.target, err, bad.want)
		}
	}
}

func TestDestinationChoicesFollowModules(t *testing.T) {
	db := destinationsDB(t)
	types := func() map[string]DestinationChoice {
		out := map[string]DestinationChoice{}
		for _, c := range DestinationChoices(db, 1) {
			out[c.Type] = c
		}
		return out
	}
	got := types()
	q, ok := got[DestQueue]
	if !ok || len(q.Options) != 1 || q.Options[0].Value != "8000" || q.Options[0].Label != "8000 · Support" {
		t.Fatalf("queue choice: %+v", q)
	}
	if vm := got[DestVoicemail]; len(vm.Options) != 1 || vm.Options[0].Label != "1001 · Alice" {
		t.Errorf("voicemail choice: %+v", vm)
	}
	mustCreate(t, db, &ModuleState{Scope: ModuleScopeTenant, ScopeID: 1, Module: ModuleCallCenter, Enabled: false})
	if _, ok := types()[DestQueue]; ok {
		t.Error("queue offered with the call center module off")
	}
}

func TestDestinationUsage(t *testing.T) {
	db := destinationsDB(t)
	mustCreate(t, db, &RingGroup{TenantID: 1, Name: "Overflow", Extension: "6001", Enabled: true,
		TimeoutDestinationType: DestQueue, TimeoutDestination: "1"}) // by id
	mustCreate(t, db, &Destination{TenantID: 1, DestinationNumber: "+15550001", DestinationType: DestQueue, DestinationTarget: "8000", Enabled: true})
	mustCreate(t, db, &TimeCondition{TenantID: 1, Name: "Hours", Extension: "7000", Enabled: true,
		MatchDestType: DestIVR, MatchDestValue: "5000", NoMatchDestType: DestQueue, NoMatchDestValue: "8000"})
	mustCreate(t, db, &IVRMenuOption{TenantID: 1, IVRMenuID: 1, Digits: "2", Action: IVRActionQueue, ActionParam: "8000", Enabled: true})
	mustCreate(t, db, &RingGroup{TenantID: 2, Name: "Elsewhere", Extension: "6000", Enabled: true,
		TimeoutDestinationType: DestQueue, TimeoutDestination: "8000"})

	uses := DestinationUsage(db, 1, DestQueue, "8000")
	got := map[string]bool{}
	for _, u := range uses {
		got[u.Kind+":"+u.Name+":"+u.Field] = true
	}
	for _, want := range []string{"ring_group:Overflow:timeout destination", "number:+15550001:inbound destination",
		"time_condition:Hours:otherwise", "ivr:Main:key 2"} {
		if !got[want] {
			t.Errorf("missing %s in %+v", want, uses)
		}
	}
	if len(uses) != 4 {
		t.Errorf("want 4 uses (not the other tenant's), got %+v", uses)
	}
}

// A fax box destination resolves to the internal faxbox-<id> extension;
// another tenant's box, a disabled one or a missing one does not.
func TestFaxBoxDestination(t *testing.T) {
	db := destinationsDB(t)
	if err := db.AutoMigrate(&FaxBox{}); err != nil {
		t.Fatal(err)
	}
	mine := FaxBox{TenantID: 1, Name: "Main fax", DID: "5550100", Enabled: true}
	theirs := FaxBox{TenantID: 2, Name: "Other", Enabled: true}
	mustCreate(t, db, &mine)
	mustCreate(t, db, &theirs)

	ref := strconv.Itoa(int(mine.ID))
	act, ok := ResolveDestination(db, 1, "a.test", DestFaxBox, ref)
	if !ok || act.App != "transfer" || act.Data != "faxbox-"+ref+" XML a.test" {
		t.Fatalf("resolve: %+v %v", act, ok)
	}
	if err := ValidateDestination(db, 1, DestFaxBox, ref); err != nil {
		t.Fatal(err)
	}
	if err := ValidateDestination(db, 1, DestFaxBox, strconv.Itoa(int(theirs.ID))); err == nil {
		t.Fatal("another tenant's fax box validated")
	}
	db.Model(&mine).Update("enabled", false)
	if _, ok := ResolveDestination(db, 1, "a.test", DestFaxBox, ref); ok {
		t.Fatal("disabled box resolved")
	}
}
