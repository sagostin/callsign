package models

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
)

// Call handling rules: an extension's own rules and its profile's. Call
// control checks them at four points of a call (RuleEvent); the first
// enabled rule, by priority, whose event and conditions all match decides
// what happens.
//
// Precedence at each point: the extension's own rules, then its own
// settings (forwarding, follow me, DND), then its profile's rules, then
// the default (voicemail). A profile sets defaults; an extension can
// override them.

// RuleEvent is a point in a call where rules are checked.
type RuleEvent string

const (
	RuleAnyCall     RuleEvent = "any_call"    // before ringing
	RuleOnPhone     RuleEvent = "on_phone"    // the extension is busy
	RuleNoAnswer    RuleEvent = "no_answer"   // it rang out
	RuleUnavailable RuleEvent = "unavailable" // DND, or no phone signed in
)

// Rule actions.
const (
	RuleActionForward     = "forward"
	RuleActionVoicemail   = "voicemail"
	RuleActionFindMe      = "find_me"
	RuleActionReject      = "reject"
	RuleActionRingDevices = "ring_devices"
)

// RuleCall is what conditions are checked against.
type RuleCall struct {
	CallerNumber string
	CallerName   string
	At           time.Time // in the tenant's time zone
}

// ExtensionRules are the rules that apply to one extension.
type ExtensionRules struct {
	Own, Profile []CallHandlingRule
}

// LoadExtensionRules loads an extension's enabled rules and its profile's,
// each in priority order.
func LoadExtensionRules(db *gorm.DB, ext *Extension) ExtensionRules {
	var r ExtensionRules
	db.Where("tenant_id = ? AND extension_id = ? AND enabled = ?", ext.TenantID, ext.ID, true).
		Order("priority, id").Find(&r.Own)
	if ext.ProfileID != nil {
		db.Where("tenant_id = ? AND profile_id = ? AND extension_id IS NULL AND enabled = ?", ext.TenantID, *ext.ProfileID, true).
			Order("priority, id").Find(&r.Profile)
	}
	return r
}

// FirstMatch returns the first rule that applies at event, or nil.
// holidays looks up whether a date is in a holiday list.
func FirstMatch(rules []CallHandlingRule, event RuleEvent, call RuleCall, holidays HolidayLookup) *CallHandlingRule {
	for i := range rules {
		if rules[i].Applies(event, call, holidays) {
			return &rules[i]
		}
	}
	return nil
}

// Applies reports whether the rule handles event for call.
func (r *CallHandlingRule) Applies(event RuleEvent, call RuleCall, holidays HolidayLookup) bool {
	if !r.Enabled || !r.Events.Has(event) {
		return false
	}
	// Ringing only some devices is a way of ringing; it means nothing once
	// the extension has already rung.
	if r.ActionType == RuleActionRingDevices && event != RuleAnyCall {
		return false
	}
	for _, c := range r.Conditions {
		if !c.Matches(call, r.TenantID, holidays) {
			return false
		}
	}
	return true
}

// Has reports whether the events include e.
func (e CallHandlingEvents) Has(ev RuleEvent) bool {
	switch ev {
	case RuleAnyCall:
		return e.AnyCall
	case RuleOnPhone:
		return e.OnPhone
	case RuleNoAnswer:
		return e.NoAnswer
	case RuleUnavailable:
		return e.Unavailable
	}
	return false
}

// HolidayLookup reports whether date (YYYY-MM-DD) is in a tenant's holiday
// list, named by ID or name.
type HolidayLookup func(tenantID uint, list, date string) bool

// DBHolidays looks holiday lists up in the database.
func DBHolidays(db *gorm.DB) HolidayLookup {
	return func(tenantID uint, list, date string) bool {
		var h HolidayList
		q := db.Where("tenant_id = ? AND enabled = ?", tenantID, true)
		if id, err := strconv.ParseUint(list, 10, 64); err == nil {
			q = q.Where("id = ?", id)
		} else {
			q = q.Where("LOWER(name) = ?", strings.ToLower(list))
		}
		if q.First(&h).Error != nil {
			return false
		}
		var dates []HolidayDate
		_ = json.Unmarshal(h.Dates, &dates)
		for _, d := range dates {
			if d.Date == date {
				return true
			}
		}
		return false
	}
}

// Matches checks one condition. A condition it can't read never matches,
// so a mistyped rule does nothing rather than catch every call.
func (c CallHandlingCondition) Matches(call RuleCall, tenantID uint, holidays HolidayLookup) bool {
	val := conditionValue(c.Value)
	op := strings.ToLower(c.Op)
	switch c.Type {
	case "caller_id":
		return textMatches(op, call.CallerNumber, val, true)
	case "caller_name":
		return textMatches(op, call.CallerName, val, false)
	case "time_of_day":
		in, ok := inTimeRange(call.At, val)
		return ok && negate(op, in)
	case "day_of_week":
		days, ok := parseDays(val)
		return ok && negate(op, days[call.At.Weekday()])
	case "date_range":
		in, ok := inDateRange(call.At, val)
		return ok && negate(op, in)
	case "holiday_list":
		if holidays == nil || val == "" {
			return false
		}
		return negate(op, holidays(tenantID, val, call.At.Format("2006-01-02")))
	}
	return false
}

// negate turns a "not" operator's result around.
func negate(op string, v bool) bool {
	if op == "not_in" || op == "not_equals" || op == "not_between" {
		return !v
	}
	return v
}

// conditionValue reads a stored value: text, a number or a list.
func conditionValue(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(x)
	case []any:
		parts := make([]string, 0, len(x))
		for _, p := range x {
			parts = append(parts, fmt.Sprint(p))
		}
		return strings.Join(parts, ",")
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

var nonDigits = regexp.MustCompile(`[^0-9]`)

// textMatches compares caller ID text. Numbers compare by their digits,
// so "+1 (415) 555-0100" equals "14155550100".
func textMatches(op, got, want string, number bool) bool {
	norm := func(s string) string {
		s = strings.ToLower(strings.TrimSpace(s))
		if number {
			if d := nonDigits.ReplaceAllString(s, ""); d != "" {
				return d
			}
		}
		return s
	}
	g := norm(got)
	list := func() []string {
		var out []string
		for _, p := range strings.Split(want, ",") {
			if p = norm(p); p != "" {
				out = append(out, p)
			}
		}
		return out
	}
	switch op {
	case "equals", "":
		return want != "" && g == norm(want)
	case "not_equals":
		return want != "" && g != norm(want)
	case "contains":
		return want != "" && strings.Contains(g, norm(want))
	case "starts_with":
		return want != "" && strings.HasPrefix(g, norm(want))
	case "ends_with":
		return want != "" && strings.HasSuffix(g, norm(want))
	case "regex":
		re, err := regexp.Compile(want)
		return err == nil && re.MatchString(strings.TrimSpace(got))
	case "in", "not_in":
		hit := false
		for _, p := range list() {
			if g == p {
				hit = true
			}
		}
		return len(list()) > 0 && negate(op, hit)
	}
	return false
}

// inTimeRange: "09:00-17:00" (17:00 itself is outside); "22:00-06:00"
// runs past midnight. Several ranges separate with commas.
func inTimeRange(at time.Time, val string) (in, ok bool) {
	mins := at.Hour()*60 + at.Minute()
	for _, r := range strings.Split(val, ",") {
		a, b, found := strings.Cut(strings.TrimSpace(r), "-")
		if !found {
			return false, false
		}
		from, ok1 := clockMinutes(a)
		to, ok2 := clockMinutes(b)
		if !ok1 || !ok2 {
			return false, false
		}
		if from <= to && mins >= from && mins < to || from > to && (mins >= from || mins < to) {
			in = true
		}
	}
	return in, val != ""
}

func clockMinutes(s string) (int, bool) {
	t, err := time.Parse("15:04", strings.TrimSpace(s))
	if err != nil {
		return 0, false
	}
	return t.Hour()*60 + t.Minute(), true
}

var dayNames = map[string]time.Weekday{
	"sun": time.Sunday, "mon": time.Monday, "tue": time.Tuesday, "wed": time.Wednesday,
	"thu": time.Thursday, "fri": time.Friday, "sat": time.Saturday,
}

// parseDays: "mon,tue,fri", full names, or ranges "mon-fri".
func parseDays(val string) (map[time.Weekday]bool, bool) {
	out := map[time.Weekday]bool{}
	day := func(s string) (time.Weekday, bool) {
		s = strings.ToLower(strings.TrimSpace(s))
		if len(s) < 3 {
			return 0, false
		}
		d, ok := dayNames[s[:3]]
		return d, ok
	}
	for _, p := range strings.Split(val, ",") {
		if strings.TrimSpace(p) == "" {
			continue
		}
		if a, b, isRange := strings.Cut(p, "-"); isRange {
			from, ok1 := day(a)
			to, ok2 := day(b)
			if !ok1 || !ok2 {
				return nil, false
			}
			for d := from; ; d = (d + 1) % 7 {
				out[d] = true
				if d == to {
					break
				}
			}
			continue
		}
		d, ok := day(p)
		if !ok {
			return nil, false
		}
		out[d] = true
	}
	return out, len(out) > 0
}

// inDateRange: "2026-12-24", or "2026-12-24 to 2027-01-02" (both days
// included). Several separate with commas.
func inDateRange(at time.Time, val string) (in, ok bool) {
	today := at.Format("2006-01-02")
	for _, r := range strings.Split(val, ",") {
		r = strings.TrimSpace(r)
		a, b, isRange := strings.Cut(r, " to ")
		if !isRange {
			a, b = r, r
		}
		a, b = strings.TrimSpace(a), strings.TrimSpace(b)
		if _, err := time.Parse("2006-01-02", a); err != nil {
			return false, false
		}
		if _, err := time.Parse("2006-01-02", b); err != nil {
			return false, false
		}
		if today >= a && today <= b {
			in = true
		}
	}
	return in, val != ""
}

// TenantLocation is the tenant's time zone, for time conditions; UTC if
// it has none.
func TenantLocation(db *gorm.DB, tenantID uint) *time.Location {
	var t Tenant
	if tenantID == 0 || db.Select("id", "settings").First(&t, tenantID).Error != nil {
		return time.UTC
	}
	var s struct {
		Timezone string `json:"timezone"`
	}
	_ = json.Unmarshal([]byte(t.Settings), &s)
	if loc, err := time.LoadLocation(s.Timezone); err == nil && s.Timezone != "" {
		return loc
	}
	return time.UTC
}

// FeatureCodeAllowed reports whether an extension may use a feature code:
// every code unless its profile turns it off.
func FeatureCodeAllowed(db *gorm.DB, ext *Extension, featureCodeID uint) bool {
	for _, id := range EffectivePermissionsOf(db, ext).DisabledFeatureCodes {
		if id == featureCodeID {
			return false
		}
	}
	return true
}

// RuleSummary describes a rule's action for a call journey.
func RuleSummary(r *CallHandlingRule) string {
	switch r.ActionType {
	case RuleActionForward:
		return "forward to " + r.ActionTarget
	case RuleActionVoicemail:
		return "voicemail"
	case RuleActionFindMe:
		return "find me: " + strings.Join(r.ActionParams.FindMeNumbers, ", ")
	case RuleActionReject:
		return "reject"
	case RuleActionRingDevices:
		return "ring only some devices"
	}
	return r.ActionType
}
