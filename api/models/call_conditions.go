package models

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"gorm.io/gorm"
)

// Conditions that name something the tenant keeps elsewhere: a time
// condition, a number list, a holiday list. Hours or numbers changed there
// change every rule that uses them.
const (
	CondTimeCondition = "time_condition"
	CondNumberList    = "number_list"
	CondHolidayList   = "holiday_list"
	CondCalledNumber  = "called_number" // which of the tenant's numbers was called
)

// savedConditions are the condition types whose value is a row's id.
var savedConditions = map[string]string{
	CondTimeCondition: "time_conditions",
	CondNumberList:    "number_lists",
	CondHolidayList:   "holiday_lists",
}

// SavedConditionTable is the table a condition type's value is an id in, or "".
func SavedConditionTable(typ string) string { return savedConditions[typ] }

// timeCondition is the tenant's time condition a value names, nil if it's
// off or gone.
func (c CallHandlingCondition) timeCondition(db *gorm.DB, tenantID uint) *TimeCondition {
	id, err := strconv.ParseUint(conditionValue(c.Value), 10, 64)
	var tc TimeCondition
	if err != nil || db.Where("id = ? AND tenant_id = ? AND enabled = ?", id, tenantID, true).Limit(1).Find(&tc).Error != nil || tc.ID == 0 {
		return nil
	}
	return &tc
}

func (c CallHandlingCondition) numberList(db *gorm.DB, tenantID uint) *NumberList {
	id, err := strconv.ParseUint(conditionValue(c.Value), 10, 64)
	var l NumberList
	if err != nil || db.Where("id = ? AND tenant_id = ?", id, tenantID).Limit(1).Find(&l).Error != nil || l.ID == 0 {
		return nil
	}
	return &l
}

// matchesSaved checks a condition that is looked up: a time condition or a
// number list. One that's gone never matches, whichever way it's asked.
func (c CallHandlingCondition) matchesSaved(db *gorm.DB, call RuleCall, tenantID uint) bool {
	op := strings.ToLower(c.Op)
	switch c.Type {
	case CondTimeCondition:
		tc := c.timeCondition(db, tenantID)
		if tc == nil {
			return false
		}
		return negate(op, tc.StateAt(TimeConditionHolidayDates(db, tc), call.At) == TimeStateMatch)
	case CondNumberList:
		l := c.numberList(db, tenantID)
		if l == nil {
			return false
		}
		on := false
		for _, n := range callerReadings(call.CallerNumber, TenantCountry(db, tenantID)) {
			if len(n) < 8 { // a colleague's extension isn't an outside number
				continue
			}
			e, err := FindOnList(db, l.ID, n)
			if err != nil {
				return false
			}
			on = on || e != nil
		}
		return negate(op, on)
	}
	return false
}

var textOps = map[string]bool{"": true, "equals": true, "not_equals": true, "contains": true, "starts_with": true,
	"ends_with": true, "regex": true, "in": true, "not_in": true}

// Check says what's wrong with a condition, before it's saved. A condition
// that can't be read would never match.
func (c CallHandlingCondition) Check(db *gorm.DB, tenantID uint) error {
	val := conditionValue(c.Value)
	at := SwitchNow()
	switch c.Type {
	case "caller_id", "caller_name", CondCalledNumber:
		what := map[string]string{"caller_id": "caller's number", "caller_name": "caller's name", CondCalledNumber: "number called"}[c.Type]
		if strings.Trim(val, " ,") == "" {
			return fmt.Errorf("enter the %s", what)
		}
		if !textOps[strings.ToLower(c.Op)] {
			return fmt.Errorf("%q isn't a way to compare the %s", c.Op, what)
		}
		if strings.EqualFold(c.Op, "regex") {
			if _, err := regexp.Compile(val); err != nil {
				return fmt.Errorf("the pattern for the %s can't be read", what)
			}
		}
	case "time_of_day":
		if _, ok := inTimeRange(at, val); !ok {
			return fmt.Errorf("write hours like 09:00-17:00")
		}
	case "day_of_week":
		if _, ok := parseDays(val); !ok {
			return fmt.Errorf("choose at least one day")
		}
	case "date_range":
		if _, ok := inDateRange(at, val); !ok {
			return fmt.Errorf("write dates like 2026-12-24, or 2026-12-24 to 2027-01-02")
		}
	case CondHolidayList:
		if holidayListName(db, tenantID, val) == "" {
			return fmt.Errorf("choose a holiday list")
		}
	case CondTimeCondition:
		if c.timeCondition(db, tenantID) == nil {
			return fmt.Errorf("choose a time condition that's turned on")
		}
	case CondNumberList:
		if c.numberList(db, tenantID) == nil {
			return fmt.Errorf("choose a number list")
		}
	case CondContact:
		if val != ContactsAny && val != ContactsShared && val != ContactsOwn {
			return fmt.Errorf("choose whose contacts to look in: any, shared or own")
		}
		if op := strings.ToLower(c.Op); op != "in" && op != "not_in" {
			return fmt.Errorf("choose whether the caller is or isn't a contact")
		}
	case CondAvailability:
		if val != AvailabilityOwn && availabilityExtension(db, tenantID, nil, val) == nil {
			return fmt.Errorf("choose whose availability to check")
		}
		if availabilityText[strings.ToLower(c.Op)] == "" {
			return fmt.Errorf("%q isn't something a person can be", c.Op)
		}
	default:
		return fmt.Errorf("%q isn't something a rule can check", c.Type)
	}
	return nil
}

// holidayListName finds a holiday list by id or name, as DBHolidays does.
func holidayListName(db *gorm.DB, tenantID uint, val string) string {
	var h HolidayList
	q := db.Where("tenant_id = ? AND enabled = ?", tenantID, true)
	if id, err := strconv.ParseUint(val, 10, 64); err == nil {
		q = q.Where("id = ?", id)
	} else {
		q = q.Where("LOWER(name) = ?", strings.ToLower(val))
	}
	if q.Limit(1).Find(&h).Error != nil {
		return ""
	}
	return h.Name
}

// Describe is a condition in words, to follow "only if": "the caller is on
// “VIPs”".
func (c CallHandlingCondition) Describe(db *gorm.DB, tenantID uint) string {
	val, op := conditionValue(c.Value), strings.ToLower(c.Op)
	list := strings.Join(strings.FieldsFunc(val, func(r rune) bool { return r == ',' }), ", ")
	list = strings.Join(strings.Fields(list), " ")
	not := op != "" && !negate(op, true)
	either := func(yes, no string) string {
		if not {
			return no
		}
		return yes
	}
	named := func(name string) string {
		if name == "" {
			return "something that's been turned off or deleted"
		}
		return "“" + name + "”"
	}
	switch c.Type {
	case "caller_id", "caller_name":
		who, its := "the caller", "the caller's number"
		if c.Type == "caller_name" {
			who, its = "the caller's name", "the caller's name"
		}
		switch op {
		case "contains", "regex", "starts_with", "ends_with":
			return its + map[string]string{"contains": " contains ", "regex": " matches ", "starts_with": " starts with ", "ends_with": " ends with "}[op] + val
		case "in", "not_in":
			if strings.Contains(val, ",") {
				return who + either(" is one of ", " is none of ") + list
			}
		}
		return who + either(" is ", " isn't ") + list
	case CondCalledNumber:
		return either("they called ", "they didn't call ") + strings.ReplaceAll(list, ", ", " or ")
	case "time_of_day":
		return either("it's between ", "it's not between ") + strings.ReplaceAll(strings.ReplaceAll(list, "-", " and "), ", ", " or ")
	case "day_of_week":
		return either("it's ", "it's not ") + list
	case "date_range":
		return either("the date is ", "the date isn't ") + list
	case CondHolidayList:
		return either("it's a holiday in ", "it's not a holiday in ") + named(holidayListName(db, tenantID, val))
	case CondTimeCondition:
		name := ""
		if tc := c.timeCondition(db, tenantID); tc != nil {
			name = tc.Name
		}
		return either("it's during ", "it's outside ") + named(name)
	case CondNumberList:
		name := ""
		if l := c.numberList(db, tenantID); l != nil {
			name = l.Name
		}
		return either("the caller is on ", "the caller isn't on ") + named(name)
	}
	if c.Type == CondContact || c.Type == CondAvailability {
		return c.describePerson(db, tenantID)
	}
	return c.Type + " " + c.Op + " " + val
}

// Describe is each condition in words.
func (cs CallHandlingConditions) Describe(db *gorm.DB, tenantID uint) []string {
	out := []string{}
	for _, c := range cs {
		out = append(out, c.Describe(db, tenantID))
	}
	return out
}

// CallRulesUsing names the tenant's call handling rules with a condition on
// a time condition, number list or holiday list (typ), for whoever wants to
// delete it.
func CallRulesUsing(db *gorm.DB, tenantID uint, typ string, id uint) []string {
	var rules []CallHandlingRule
	db.Where("tenant_id = ? AND CAST(conditions AS TEXT) LIKE ?", tenantID, "%"+typ+"%").Order("id").Find(&rules)
	var names []string
	for _, r := range rules {
		for _, c := range r.Conditions {
			if c.Type == typ && conditionValue(c.Value) == strconv.FormatUint(uint64(id), 10) && len(names) < 5 {
				names = append(names, r.Name)
				break
			}
		}
	}
	return names
}

// UnmarshalJSON starts afresh: decoding into conditions already there would
// leave parts of the old ones behind.
func (cs *CallHandlingConditions) UnmarshalJSON(b []byte) error {
	var out []CallHandlingCondition
	if err := json.Unmarshal(b, &out); err != nil {
		return err
	}
	*cs = out
	return nil
}
