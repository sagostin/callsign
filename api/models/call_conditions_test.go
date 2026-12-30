package models

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestSavedConditions(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:savedconds?mode=memory"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&Tenant{}, &TimeCondition{}, &HolidayList{}, &NumberList{}, &NumberListEntry{}, &CallHandlingRule{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&Tenant{Name: "A", Domain: "a.test", Settings: `{"country":"GB","timezone":"Europe/London"}`})
	db.Create(&Tenant{Name: "B", Domain: "b.test", Settings: `{"country":"GB"}`})
	xmas, _ := json.Marshal([]HolidayDate{{Name: "Christmas", Date: "2026-12-25"}})
	db.Create(&HolidayList{TenantID: 1, Name: "Bank holidays", Enabled: true, Dates: xmas})
	hol := uint(1)
	db.Create(&TimeCondition{TenantID: 1, Name: "Office hours", Enabled: true, Timezone: "Europe/London", HolidayListID: &hol,
		Rules: TimeRules{{Weekdays: []int{1, 2, 3, 4, 5}, StartTime: "09:00", EndTime: "17:30"}}})
	one, two := uint(1), uint(2)
	vips, theirs := &NumberList{TenantID: &one, Name: "VIPs"}, &NumberList{TenantID: &two, Name: "Theirs"}
	db.Create(vips)
	db.Create(theirs)
	db.Create(&NumberListEntry{ListID: vips.ID, Prefix: "+4420794600", Length: 12})
	db.Create(&NumberListEntry{ListID: vips.ID, Prefix: "+1002"})
	db.Create(&NumberListEntry{ListID: theirs.ID, Prefix: "+44"})

	london, _ := time.LoadLocation("Europe/London")
	work, night := time.Date(2026, 12, 23, 10, 0, 0, 0, london), time.Date(2026, 12, 23, 20, 0, 0, 0, london)
	holiday := time.Date(2026, 12, 25, 10, 0, 0, 0, london)
	for _, c := range []struct {
		typ, op string
		val     any
		call    RuleCall
		want    bool
		says    string
	}{
		{"time_condition", "in", "1", RuleCall{At: work}, true, "it's during “Office hours”"},
		{"time_condition", "in", 1, RuleCall{At: night}, false, "it's during “Office hours”"},
		{"time_condition", "not_in", "1", RuleCall{At: night}, true, "it's outside “Office hours”"},
		{"time_condition", "not_in", "1", RuleCall{At: holiday}, true, "it's outside “Office hours”"},
		{"time_condition", "not_in", "9", RuleCall{At: night}, false, "it's outside something that's been turned off or deleted"},
		{"number_list", "in", "1", RuleCall{CallerNumber: "+442079460012"}, true, "the caller is on “VIPs”"},
		{"number_list", "in", "1", RuleCall{CallerNumber: "02079460012"}, true, "the caller is on “VIPs”"},
		{"number_list", "in", "1", RuleCall{CallerNumber: "+447700900123"}, false, "the caller is on “VIPs”"},
		{"number_list", "not_in", "1", RuleCall{CallerNumber: "+447700900123"}, true, "the caller isn't on “VIPs”"},
		{"number_list", "in", "1", RuleCall{CallerNumber: "1002"}, false, "the caller is on “VIPs”"}, // a colleague
		{"number_list", "not_in", "1", RuleCall{CallerNumber: "anonymous"}, true, "the caller isn't on “VIPs”"},
		{"number_list", "in", "2", RuleCall{CallerNumber: "+442079460012"}, false, "the caller is on something that's been turned off or deleted"},
		{"called_number", "in", []any{"+442079460000", "+442079460001"}, RuleCall{Called: "+442079460001"}, true, "they called +442079460000 or +442079460001"},
		{"called_number", "in", "+442079460000", RuleCall{}, false, "they called +442079460000"},
		{"called_number", "not_in", "+442079460000", RuleCall{}, true, "they didn't call +442079460000"},
		{"holiday_list", "in", "1", RuleCall{At: holiday}, true, "it's a holiday in “Bank holidays”"},
		{"caller_id", "in", "1002,+447700900123", RuleCall{CallerNumber: "1002"}, true, "the caller is one of 1002, +447700900123"},
		{"caller_id", "not_equals", "1002", RuleCall{CallerNumber: "1003"}, true, "the caller isn't 1002"},
		{"caller_name", "starts_with", "Acme", RuleCall{CallerName: "Acme Ltd"}, true, "the caller's name starts with Acme"},
		{"time_of_day", "not_between", "09:00-17:00", RuleCall{At: night}, true, "it's not between 09:00 and 17:00"},
	} {
		cond := CallHandlingCondition{Type: c.typ, Op: c.op, Value: c.val}
		row := HandlingRow{Conditions: CallHandlingConditions{cond}, db: db, tenantID: 1}
		if got := row.Applies(c.call, DBHolidays(db)); got != c.want {
			t.Errorf("%s %s %v: %v", c.typ, c.op, c.val, got)
		}
		if got := cond.Describe(db, 1); got != c.says {
			t.Errorf("%s %s %v: %q, want %q", c.typ, c.op, c.val, got, c.says)
		}
		gone := strings.Contains(c.says, "deleted")
		if err := cond.Check(db, 1); (err != nil) != gone {
			t.Errorf("%s %s %v: check says %v", c.typ, c.op, c.val, err)
		}
	}
	for _, c := range []CallHandlingCondition{{Type: "presence"}, {Type: "caller_id", Op: "equals"}, {Type: "caller_id", Op: "regex", Value: "("},
		{Type: "caller_id", Op: "sounds_like", Value: "1"}, {Type: "time_of_day", Op: "between", Value: "nine to five"},
		{Type: "day_of_week", Op: "in", Value: ""}, {Type: "date_range", Op: "between", Value: "soon"}, {Type: "called_number", Op: "in", Value: []any{}}} {
		if c.Check(db, 1) == nil {
			t.Errorf("%+v taken", c)
		}
	}

	db.Create(&CallHandlingRule{TenantID: 1, Name: "Nights", ActionType: "steps", Conditions: CallHandlingConditions{{Type: "time_condition", Op: "not_in", Value: "1"}}})
	if used := CallRulesUsing(db, 1, "time_condition", 1); len(used) != 1 || used[0] != "Nights" {
		t.Errorf("used by %v", used)
	}
	if used := append(CallRulesUsing(db, 1, "number_list", 1), CallRulesUsing(db, 2, "time_condition", 1)...); len(used) != 0 {
		t.Errorf("used by %v", used)
	}
	// New conditions don't pick up parts of the old.
	r := CallHandlingRule{Conditions: CallHandlingConditions{{Type: "caller_id", Op: "in", Value: "1"}}}
	if err := json.Unmarshal([]byte(`{"conditions":[{"type":"day_of_week","value":"mon"}]}`), &r); err != nil || r.Conditions[0].Op != "" {
		t.Errorf("%+v %v", r.Conditions, err)
	}
}
