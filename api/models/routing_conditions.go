package models

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
)

// What a tenant's routing rule can ask of a call besides its number (who is
// calling, and when), and what else it can do with it: show another caller
// ID, or send it to something inside the tenant.

// RouteInside is a tenant's rule that sends the call to a destination of
// its own (DefaultOutboundRoute.Action).
const RouteInside = "inside"

const (
	// TagsVar is the calling extension's tags on its channel, from the
	// directory like toll_allow: a phone can't set it.
	TagsVar = "callsign_tags"
	// CIDChosenVar marks a call whose caller picked the number it shows.
	CIDChosenVar = "callsign_cid_chosen"
	// InsideVar counts how often rules sent the call inside the tenant.
	InsideVar = "callsign_sent_inside"
	// ByPersonVar marks a loopback leg that a person dialled (the second
	// call of an attended transfer), unlike a ring group's outside member.
	ByPersonVar = "callsign_by_person"

	// maxInside stops a rule that sends a call to something that sends it
	// back to the same number.
	maxInside = 3
)

// JoinTags and SplitTags are TagsVar's form.
func JoinTags(tags []string) string { return strings.Join(tags, ",") }

func SplitTags(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' })
}

// MaySendInside reports whether a rule may send this call to a destination
// in the tenant. Only a call someone dials can be: a ring group's outside
// member is a loopback leg, and a rule that sent it back to the group would
// ring it without end.
func MaySendInside(channel, byPerson, sentInside string) bool {
	n, _ := strconv.Atoi(sentInside)
	return n < maxInside && (byPerson == "true" || !strings.HasPrefix(channel, "loopback/"))
}

// InsideCount is InsideVar's next value.
func InsideCount(sentInside string) string {
	n, _ := strconv.Atoi(sentInside)
	return strconv.Itoa(n + 1)
}

// RuleHours is when a rule applies, kept with the rule so a cached one is
// still right a minute later.
type RuleHours struct {
	Schedule TimeCondition `json:"schedule"`
	Holidays []string      `json:"holidays"`
}

// loadConditions fills in what the rule's conditions and changes need, and
// Problem when one can't be worked out.
func (rule *RoutingRule) loadConditions(db *gorm.DB, tenantID uint) {
	r := &rule.Route
	if r.TimeConditionID != nil {
		var tc TimeCondition
		if db.Where("id = ? AND tenant_id = ? AND enabled = ?", *r.TimeConditionID, tenantID, true).First(&tc).Error != nil {
			rule.Problem = "its time condition is off or gone"
			return
		}
		rule.Hours = &RuleHours{Schedule: tc, Holidays: TimeConditionHolidayDates(db, &tc)}
	}
	if r.Action == RouteInside {
		var t Tenant
		if db.Select("id", "domain").First(&t, tenantID).Error != nil || ValidateDestination(db, tenantID, r.DestType, r.DestTarget) != nil {
			rule.Problem = "its destination is gone"
			return
		}
		a, ok := ResolveDestination(db, tenantID, t.Domain, r.DestType, r.DestTarget)
		if !ok {
			rule.Problem = "its destination is gone"
			return
		}
		rule.Inside = &a
	}
	// A number the tenant no longer has isn't shown.
	if r.CallerIDNumber != "" && TenantHasNumber(db, tenantID, r.CallerIDNumber) {
		rule.CallerID = CallerID{Name: r.CallerIDName, Number: r.CallerIDNumber}
	}
}

func hasAnyTag(have, want []string) bool {
	return slices.ContainsFunc(want, func(t string) bool { return slices.Contains(have, t) })
}

// notFor says why the rule isn't for this call whatever its number, ""
// when it is.
func (rule *RoutingRule) notFor(call RouteCall) string {
	r := &rule.Route
	switch {
	case rule.Emergency != nil:
		if id := rule.Emergency.LocationID; id == 0 || id == call.Location || (call.Location == 0 && rule.Emergency.Default) {
			return ""
		}
		return "for another location"
	case r.TenantID == nil:
		return ""
	case r.Action == RouteInside && !call.Inside:
		return "only for calls someone dials"
	case rule.Hours != nil && (rule.Hours.Schedule.StateAt(rule.Hours.Holidays, call.at()) == TimeStateMatch) == r.OutsideHours:
		if r.OutsideHours {
			return "not during " + rule.Hours.Schedule.Name
		}
		return "only during " + rule.Hours.Schedule.Name
	case !r.OthersRefused && !r.NeedsCode && !rule.forTags(call.Tags):
		return "only for extensions tagged " + strings.Join(r.Tags, " or ")
	}
	return ""
}

func (rule *RoutingRule) forTags(have []string) bool {
	return rule.Route.TenantID == nil || len(rule.Route.Tags) == 0 || hasAnyTag(have, rule.Route.Tags)
}

// at is when the call is made, on the switch's clock.
func (c RouteCall) at() time.Time {
	if c.At.IsZero() {
		return SwitchNow()
	}
	return c.At
}

// RulesUsingTimeCondition names the tenant's routing rules that apply by a
// time condition.
func RulesUsingTimeCondition(db *gorm.DB, tenantID, id uint) []string {
	var names []string
	db.Model(&DefaultOutboundRoute{}).Where("tenant_id = ? AND time_condition_id = ?", tenantID, id).
		Order(`"order", id`).Limit(5).Pluck("name", &names)
	return names
}

// TenantTags are the tags in use in a tenant, on extensions, their
// profiles, classes of service and account codes.
func TenantTags(db *gorm.DB, tenantID uint) ([]string, error) {
	var exts []Extension
	var classes []ClassOfService
	if err := db.Select("id", "tags").Where("tenant_id = ? AND tags LIKE ?", tenantID, `%"%`).Find(&exts).Error; err != nil {
		return nil, fmt.Errorf("load tags: %w", err)
	}
	if err := db.Select("id", "tags").Where("tenant_id = ? AND tags LIKE ?", tenantID, `%"%`).Find(&classes).Error; err != nil {
		return nil, fmt.Errorf("load tags: %w", err)
	}
	var codes []AccountCode
	if err := db.Select("id", "tags").Where("tenant_id = ? AND tags LIKE ?", tenantID, `%"%`).Find(&codes).Error; err != nil {
		return nil, fmt.Errorf("load tags: %w", err)
	}
	var profiles []ExtensionProfile
	if err := db.Select("id", "tags").Where("tenant_id = ? AND tags LIKE ?", tenantID, `%"%`).Find(&profiles).Error; err != nil {
		return nil, fmt.Errorf("load tags: %w", err)
	}
	out := []string{}
	for _, p := range profiles {
		out = append(out, p.Tags...)
	}
	for _, c := range codes {
		out = append(out, c.Tags...)
	}
	for _, e := range exts {
		out = append(out, e.Tags...)
	}
	for _, c := range classes {
		out = append(out, c.Tags...)
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}
