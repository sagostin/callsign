package models

import (
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestRuleConditions(t *testing.T) {
	// Wednesday 2026-12-23 18:30
	at := time.Date(2026, 12, 23, 18, 30, 0, 0, time.UTC)
	call := RuleCall{CallerNumber: "+1 (415) 555-0100", CallerName: "Acme Corp", At: at}
	hol := func(_ uint, list, date string) bool { return list == "Office" && date == "2026-12-23" }
	for _, c := range []struct {
		typ, op string
		val     any
		want    bool
	}{
		{"caller_id", "equals", "14155550100", true},
		{"caller_id", "starts_with", "1415", true},
		{"caller_id", "in", "2000, 14155550100", true},
		{"caller_id", "not_in", "2000,3000", true},
		{"caller_id", "regex", `^\+1 \(415\)`, true},
		{"caller_id", "equals", "", false},
		{"caller_name", "contains", "acme", true},
		{"time_of_day", "between", "09:00-17:00", false},
		{"time_of_day", "not_between", "09:00-17:00", true},
		{"time_of_day", "between", "17:00-08:00", true}, // overnight
		{"time_of_day", "between", "18:30-19:00", true},
		{"time_of_day", "between", "lunch", false}, // unreadable never matches
		{"day_of_week", "in", "mon-fri", true},
		{"day_of_week", "in", "sat,sun", false},
		{"day_of_week", "not_in", []any{"sat", "sunday"}, true},
		{"day_of_week", "in", "fri-mon", false}, // wraps the weekend
		{"date_range", "between", "2026-12-24 to 2027-01-02", false},
		{"date_range", "between", "2026-12-20 to 2026-12-23", true},
		{"date_range", "in", "2026-12-25,2026-12-23", true},
		{"holiday_list", "in", "Office", true},
		{"holiday_list", "not_in", "Office", false},
		{"presence", "equals", "busy", false}, // not supported: never matches
	} {
		got := CallHandlingCondition{Type: c.typ, Op: c.op, Value: c.val}.Matches(call, 1, hol)
		if got != c.want {
			t.Errorf("%s %s %v: got %v", c.typ, c.op, c.val, got)
		}
	}
}

func TestRuleMatching(t *testing.T) {
	at := time.Date(2026, 12, 23, 18, 30, 0, 0, time.UTC)
	call := RuleCall{CallerNumber: "2000", At: at}
	afterHours := CallHandlingRule{Name: "after hours", Enabled: true, ActionType: RuleActionForward,
		Events:     CallHandlingEvents{NoAnswer: true, Unavailable: true},
		Conditions: CallHandlingConditions{{Type: "time_of_day", Op: "not_between", Value: "09:00-17:00"}}}
	devices := CallHandlingRule{Name: "desk only", Enabled: true, ActionType: RuleActionRingDevices,
		Events: CallHandlingEvents{AnyCall: true, NoAnswer: true}}
	off := afterHours
	off.Enabled = false
	rules := []CallHandlingRule{off, devices, afterHours}
	if r := FirstMatch(rules, RuleNoAnswer, call, nil); r == nil || r.Name != "after hours" {
		t.Fatalf("no answer: %v (disabled rules and ring_devices skip)", r)
	}
	if r := FirstMatch(rules, RuleAnyCall, call, nil); r == nil || r.Name != "desk only" {
		t.Fatalf("any call: %v", r)
	}
	if r := FirstMatch(rules, RuleOnPhone, call, nil); r != nil {
		t.Fatalf("busy: %v", r.Name)
	}
	call.At = time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	if r := FirstMatch(rules, RuleUnavailable, call, nil); r != nil {
		t.Fatalf("in hours: %v", r.Name)
	}
}

func TestExtensionRulesAndProfile(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&ExtensionProfile{}, &Extension{}, &CallHandlingRule{}, &Tenant{}); err != nil {
		t.Fatal(err)
	}
	rt := 18
	off := false
	p := ExtensionProfile{TenantID: 1, Name: "Sales", CallHandling: CallHandlingOverride{RingTimeout: &rt},
		Permissions: ExtensionPermissions{ForwardOutside: &off, DisabledFeatureCodes: []uint{7}}}
	db.Create(&p)
	ext := Extension{TenantID: 1, Extension: "1001", Enabled: true, ProfileID: &p.ID}
	db.Create(&ext)
	mk := func(name string, prio int, extID, profID *uint) {
		r := CallHandlingRule{TenantID: 1, Name: name, Priority: prio, Enabled: true, ActionType: RuleActionVoicemail,
			ExtensionID: extID, ProfileID: profID, Events: CallHandlingEvents{NoAnswer: true}}
		if err := db.Create(&r).Error; err != nil {
			t.Fatal(err)
		}
	}
	mk("own later", 20, &ext.ID, nil)
	mk("own first", 10, &ext.ID, nil)
	mk("profile", 5, nil, &p.ID)
	r := LoadExtensionRules(db, &ext)
	if len(r.Own) != 2 || r.Own[0].Name != "own first" || len(r.Profile) != 1 {
		t.Fatalf("rules: %+v", r)
	}
	if got := RingTimeout(db, &ext); got != 18 {
		t.Errorf("ring time from the profile: %d", got)
	}
	own := 40
	ext.CallTimeout = &own
	if got := RingTimeout(db, &ext); got != 40 {
		t.Errorf("the extension's own ring time: %d", got)
	}
	if EffectivePermissionsOf(db, &ext).ForwardOutside {
		t.Error("the profile turned forwarding outside off")
	}
	if FeatureCodeAllowed(db, &ext, 7) || !FeatureCodeAllowed(db, &ext, 8) {
		t.Error("feature code 7 is off for the profile, 8 isn't")
	}
	bare := Extension{TenantID: 1, Extension: "1002"}
	if !EffectivePermissionsOf(db, &bare).ForwardOutside || !FeatureCodeAllowed(db, &bare, 7) {
		t.Error("without a profile everything is allowed")
	}
}
