package models

import (
	"strconv"
	"testing"
	"time"

	"gorm.io/gorm"
)

func TestCallJourneyAndLabels(t *testing.T) {
	db := newCountryTestDB(t)
	if err := db.AutoMigrate(&CallEvent{}, &Extension{}, &RingGroup{}, &IVRMenu{}, &Queue{}, &TimeCondition{}, &CallFlow{}, &Conference{}); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, "INSERT INTO extensions (uuid, password, tenant_id, extension, effective_caller_id_name, enabled) VALUES ('e1', 'x', 1, '1001', 'Alice', true), ('e2', 'x', 1, '1002', '', true), ('e3', 'x', 2, '1003', 'Other tenant', true)")
	mustExec(t, db, "INSERT INTO ring_groups (id, uuid, tenant_id, name, extension, enabled) VALUES (7, 'r7', 1, 'Sales', '2000', true)")

	for _, c := range []struct{ got, want string }{
		{ExtensionDisplayName(db, 1, "1001"), "Alice (1001)"},
		{ExtensionDisplayName(db, 1, "1002"), "1002"},
		{ExtensionDisplayName(db, 1, "1003"), ""}, // another tenant's
		{DestinationLabel(db, 1, DestRingGroup, "2000"), "Ring group Sales (2000)"},
		{DestinationLabel(db, 1, DestRingGroup, "7"), "Ring group Sales (2000)"}, // stored by id
		{DestinationLabel(db, 1, DestExternal, "+442071234567"), "Outside number +442071234567"},
		{DialTargetLabel(db, 1, "2000"), "Ring group Sales (2000)"},
		{DialTargetLabel(db, 1, "vmdeposit-1001"), "Voicemail 1001"},
		{DialTargetLabel(db, 1, "+14155550100"), ""},
	} {
		if c.got != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}

	// Steps come back in time order, then in the order they were logged.
	t0 := time.Now()
	a := NewCallStep(1, "call-1", StepRing, "Ringing", "")
	b := NewCallStep(1, "call-1", StepAnswered, "Answered", "")
	early := NewCallStep(1, "call-1", StepCall, "Started", "")
	a.At, b.At, early.At = t0, t0, t0.Add(-time.Second)
	other := NewCallStep(2, "call-1", StepCall, "Other tenant", "")
	db.Create(&[]CallEvent{b, a, early, other})
	got := CallJourney(db, 1, "call-1")
	if len(got) != 3 || got[0].Label != "Started" || got[1].Label != "Ringing" || got[2].Label != "Answered" {
		t.Errorf("journey order: %+v", got)
	}
}

func mustExec(t *testing.T, db *gorm.DB, sql string) {
	t.Helper()
	if err := db.Exec(sql).Error; err != nil {
		t.Fatal(err)
	}
}

// Steps are stamped on FreeSWITCH's clock, which can run apart from ours.
func TestSwitchClock(t *testing.T) {
	defer switchClockOffset.Store(0)
	ahead := time.Now().Add(time.Hour)
	SyncSwitchClock(strconv.FormatInt(ahead.UnixMicro(), 10))
	if d := SwitchNow().Sub(ahead); d < -time.Second || d > time.Second {
		t.Errorf("SwitchNow is %v off FreeSWITCH's clock", d)
	}
	SyncSwitchClock("garbage") // ignored
	if d := NewCallStep(1, "x", StepCall, "", "").At.Sub(ahead); d < -time.Second || d > time.Second {
		t.Errorf("step stamped %v off FreeSWITCH's clock", d)
	}
}
