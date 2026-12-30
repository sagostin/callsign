package models

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// Emergency routes: the trunks calls to emergency numbers go out on. The
// provider sets them for everyone, a country, a tenant or one of its
// locations, and the closest one to the caller is used. The wider ones and
// then the carrier routes are its spares: a call to 911 tries everything
// that could carry it. Without any, emergency calls take the carrier routes.

// EmergencyRoute is the trunks for one scope, in the order they are tried.
type EmergencyRoute struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	// Scope says who it is for, once each: "all", "country:GB",
	// "tenant:3" or "location:12". SetScope writes it.
	Scope string `json:"scope" gorm:"uniqueIndex;size:32;not null"`
	// Country is set for a country's; TenantID for a tenant's and, with
	// LocationID, for a location's.
	Country    string `json:"country" gorm:"size:2"`
	TenantID   *uint  `json:"tenant_id" gorm:"index"`
	LocationID *uint  `json:"location_id" gorm:"index"`

	GatewayIDs []uint `json:"gateway_ids" gorm:"serializer:json;type:text"`
}

// SetScope fills in Scope from the rest.
func (r *EmergencyRoute) SetScope() {
	switch {
	case r.LocationID != nil:
		r.Scope = fmt.Sprintf("location:%d", *r.LocationID)
	case r.TenantID != nil:
		r.Scope = fmt.Sprintf("tenant:%d", *r.TenantID)
	case r.Country != "":
		r.Scope = "country:" + r.Country
	default:
		r.Scope = "all"
	}
}

// closeness orders routes from the closest to the caller to the widest.
func (r *EmergencyRoute) closeness() int {
	switch {
	case r.LocationID != nil:
		return 0
	case r.TenantID != nil:
		return 1
	case r.Country != "":
		return 2
	}
	return 3
}

// name is what calls record as their route. It has no names people type:
// it goes into channel variables.
func (r *EmergencyRoute) name() string {
	return "Emergency" + []string{" (location)", " (tenant)", " (" + r.Country + ")", ""}[r.closeness()]
}

// EmergencyScope is on the rule an emergency route makes.
type EmergencyScope struct {
	LocationID uint `json:"location_id,omitempty"` // 0 for any
	// Default: it is the tenant's default location, where calls without a
	// location of their own are.
	Default bool `json:"default,omitempty"`
}

// LocationVar is the calling extension's location (Location.ID) on its
// channel, from the directory like TagsVar.
const LocationVar = "callsign_location"

// LocationValue and LocationOf are LocationVar's form, "" for none.
func LocationValue(id uint) string {
	if id == 0 {
		return ""
	}
	return strconv.FormatUint(uint64(id), 10)
}

func LocationOf(s string) uint {
	id, _ := strconv.ParseUint(s, 10, 32)
	return uint(id)
}

// emergencyRules are the emergency routes for a tenant's calls as rules,
// closest first. One with no trunk to use has a Problem.
func emergencyRules(db *gorm.DB, tenantID uint, trunks map[uint]Gateway) []RoutingRule {
	var routes []EmergencyRoute
	if err := db.Where("tenant_id = ? OR (tenant_id IS NULL AND country IN ?)", tenantID, []string{"", TenantCountry(db, tenantID).Code}).
		Order("id").Find(&routes).Error; err != nil {
		// The carrier routes still take the call.
		log.WithError(err).WithField("tenant", tenantID).Error("Emergency routes not loaded")
		return nil
	}
	slices.SortStableFunc(routes, func(a, b EmergencyRoute) int { return cmp.Compare(a.closeness(), b.closeness()) })
	var rules []RoutingRule
	for i := range routes {
		r := &routes[i]
		rule := RoutingRule{Route: DefaultOutboundRoute{Name: r.name(), TollAllow: TollEmergency, Enabled: true}, Emergency: &EmergencyScope{}}
		if r.LocationID != nil {
			var loc Location
			if db.Where("id = ? AND tenant_id = ?", *r.LocationID, tenantID).First(&loc).Error != nil {
				continue
			}
			rule.Emergency = &EmergencyScope{LocationID: loc.ID, Default: loc.IsDefault}
		}
		for _, id := range r.GatewayIDs {
			if g, ok := trunks[id]; ok && !g.ByTenant {
				rule.Gateways = append(rule.Gateways, g)
			}
		}
		if len(rule.Gateways) == 0 {
			rule.Problem = "its trunks are off or gone"
		}
		rules = append(rules, rule)
	}
	return rules
}

// spareTrunks are the trunks of the later rules that would send the
// emergency call in the same way.
func spareTrunks(country Country, first []Gateway, later []RoutingRule, sent string, call RouteCall) []Gateway {
	out := slices.Clone(first)
	for i := range later {
		if later[i].notFor(call) != "" {
			continue
		}
		if t, ok := later[i].takes(country, sent, sent, nil); !ok || t.sent != sent {
			continue
		}
		for _, g := range later[i].Gateways {
			if !slices.ContainsFunc(out, func(o Gateway) bool { return o.ID == g.ID }) {
				out = append(out, g)
			}
		}
	}
	return out
}

// EmergencyNumbersDialled are the emergency numbers people in the country
// dial: the usual ones, with any a system admin added.
func (c Country) EmergencyNumbersDialled() []string {
	if len(c.Emergency) > 0 {
		return c.Emergency
	}
	switch c.Code {
	case "US", "CA", "MX":
		return []string{"911"}
	case "GB", "IE":
		return []string{"999", "112"}
	case "DE":
		return []string{"112", "110"}
	case "AU":
		return []string{"000", "112"}
	case "NZ":
		return []string{"111"}
	}
	return []string{"112"}
}

// emergencyHere reports whether number is an emergency number in the
// country, or its test number. Others are only one where the tenant has
// nothing with that number: extension 110 is an extension in the US.
func (c Country) emergencyHere(number string) bool {
	number = strings.TrimPrefix(number, "+")
	return slices.Contains(c.EmergencyNumbersDialled(), number) || (number == EmergencyTestNumber && c.CallingCode == "1")
}

// WithoutEmergencyFor leaves the emergency routes out for a number that is
// one of the tenant's own and not an emergency number in its country.
func WithoutEmergencyFor(db *gorm.DB, tenantID uint, country Country, rules []RoutingRule, number string) []RoutingRule {
	if !country.IsEmergency(number) || country.emergencyHere(number) ||
		!slices.ContainsFunc(rules, func(r RoutingRule) bool { return r.Emergency != nil }) || DialTargetLabel(db, tenantID, number) == "" {
		return rules
	}
	return slices.DeleteFunc(slices.Clone(rules), func(r RoutingRule) bool { return r.Emergency != nil })
}

// TrunkInEmergencyRoute reports whether an emergency route uses a trunk;
// shared, whether one for more than one tenant does.
func TrunkInEmergencyRoute(db *gorm.DB, gatewayID uint) (used, shared bool) {
	var routes []EmergencyRoute
	db.Find(&routes)
	for _, r := range routes {
		if slices.Contains(r.GatewayIDs, gatewayID) {
			used, shared = true, shared || r.TenantID == nil
		}
	}
	return used, shared
}

// RecentEmergency reports whether someone in the tenant called an emergency
// number in the last hour: emergency services may be calling back.
func RecentEmergency(db *gorm.DB, tenantID uint, now time.Time) bool {
	var n int64
	return db.Model(&EmergencyCall{}).Where("tenant_id = ? AND started_at > ?", tenantID, now.Add(-emergencyCallbackTime)).Count(&n).Error == nil && n > 0
}

// EmergencyPlace is where a tenant's emergency calls come from and whether
// each number can be called there.
type EmergencyPlace struct {
	LocationID uint                   `json:"location_id"` // 0 when the tenant has no locations
	Name       string                 `json:"name"`
	Default    bool                   `json:"default"`
	Numbers    []EmergencyNumberCheck `json:"numbers"`
}

// EmergencyNumberCheck is what happens to a call to one number.
type EmergencyNumberCheck struct {
	Number string `json:"number"`
	Works  bool   `json:"works"` // there's a route with a trunk that is on
	// Route and Trunks are the provider's to see.
	Route  string   `json:"route,omitempty"`
	Trunks []string `json:"trunks,omitempty"`
}

// EmergencyPlaces checks the emergency numbers of the tenant's country from
// each of its locations, by the same decision as a call.
func EmergencyPlaces(db *gorm.DB, tenantID uint) ([]EmergencyPlace, error) {
	rules, err := RoutingRules(db, tenantID)
	if err != nil {
		return nil, err
	}
	var locs []Location
	if err := db.Where("tenant_id = ?", tenantID).Order("is_default DESC, name").Find(&locs).Error; err != nil {
		return nil, fmt.Errorf("load locations: %w", err)
	}
	places := []EmergencyPlace{}
	for _, l := range locs {
		places = append(places, EmergencyPlace{LocationID: l.ID, Name: l.Name, Default: l.IsDefault})
	}
	if len(places) == 0 {
		places = append(places, EmergencyPlace{Default: true})
	}
	country := TenantCountry(db, tenantID)
	for i := range places {
		for _, n := range country.EmergencyNumbersDialled() {
			check := EmergencyNumberCheck{Number: n}
			if pick, err := PickRule(db, tenantID, country, rules, RouteCall{Number: n, Location: places[i].LocationID}); err == nil {
				check.Works, check.Route = true, pick.Route.Name
				for _, g := range pick.Gateways {
					check.Trunks = append(check.Trunks, g.GatewayName)
				}
			}
			places[i].Numbers = append(places[i].Numbers, check)
		}
	}
	return places, nil
}

// EmergencyGaps are the numbers that go nowhere, "911" or "911 from
// Warehouse", at most a few.
func EmergencyGaps(places []EmergencyPlace) []string {
	var out []string
	for _, p := range places {
		for _, n := range p.Numbers {
			if n.Works || len(out) == 5 {
				continue
			}
			if len(places) > 1 {
				out = append(out, n.Number+" from "+p.Name)
			} else {
				out = append(out, n.Number)
			}
		}
	}
	return out
}
