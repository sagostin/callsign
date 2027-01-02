package models

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"gorm.io/gorm"
)

// Routing rules: the ordered table that decides how a call leaves. A rule
// matches the number, changes it and names the trunks to try. Every kind of
// call goes through the same rules: calls dialled on a phone (the dialplan
// asks for each one), and those CallSign places or forwards itself (faxes,
// callbacks, broadcasts). docs/ROUTING_RULES_DESIGN.md has how
// it fits together.

// What a rule matches.
const (
	// MatchE164 is the number after the tenant's country turned it into
	// international format. The default.
	MatchE164 = "e164"
	// MatchDialled is what was dialled, digit for digit, whatever country
	// the tenant is in: 9 for an outside line, a branch's short numbers.
	MatchDialled = "dialled"
)

// ValidMatchOn reports whether s says what a rule matches ("" is MatchE164).
func ValidMatchOn(s string) bool { return s == "" || s == MatchE164 || s == MatchDialled }

// The channel keeps what was dialled when number translation starts the
// dialplan again: the digits, and the number they became. They count only
// while the call is still for that number.
const (
	DialledVar   = "callsign_dialled"
	DialledAsVar = "callsign_dialled_as"
	// CalledVar is OutboundPick.Called, for the call record's class.
	CalledVar = "callsign_called"
)

// DialledNumber is what the caller dialled to reach number, given the
// channel's DialledVar and DialledAsVar.
func DialledNumber(number, dialled, dialledAs string) string {
	if dialled != "" && dialledAs == number {
		return dialled
	}
	return number
}

// What a tenant's rule does with the call (DefaultOutboundRoute.Action).
const (
	RouteToTrunk  = "trunk"
	RouteToGlobal = "global"
	RouteRefuse   = "refuse"
)

// RoutingGrant lets a tenant's rules use one of the provider's trunks, or
// one of its global rules or number lists. Tenants have none until the provider adds them.
type RoutingGrant struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	CreatedAt time.Time `json:"created_at"`
	TenantID  uint      `json:"tenant_id" gorm:"uniqueIndex:idx_routing_grant;not null"`
	Kind      string    `json:"kind" gorm:"uniqueIndex:idx_routing_grant;size:16;not null"` // GrantTrunk, GrantRule, GrantList, GrantOwnTrunks, GrantNumbers
	TargetID  uint      `json:"target_id" gorm:"uniqueIndex:idx_routing_grant;not null"`
}

const (
	GrantTrunk = "trunk"
	GrantRule  = "rule"
	GrantList  = "list"
)

// ListGrants are the provider's number lists a tenant's rules may use.
func ListGrants(db *gorm.DB, tenantID uint) (map[uint]bool, error) {
	var ids []uint
	if err := db.Model(&RoutingGrant{}).Where("tenant_id = ? AND kind = ?", tenantID, GrantList).Pluck("target_id", &ids).Error; err != nil {
		return nil, fmt.Errorf("load routing grants: %w", err)
	}
	lists := map[uint]bool{}
	for _, id := range ids {
		lists[id] = true
	}
	return lists, nil
}

// RoutingGrants are the trunks and global rules a tenant's rules may use.
func RoutingGrants(db *gorm.DB, tenantID uint) (trunks, rules map[uint]bool, err error) {
	var grants []RoutingGrant
	if err := db.Where("tenant_id = ?", tenantID).Find(&grants).Error; err != nil {
		return nil, nil, fmt.Errorf("load routing grants: %w", err)
	}
	trunks, rules = map[uint]bool{}, map[uint]bool{}
	for _, g := range grants {
		switch g.Kind {
		case GrantTrunk:
			trunks[g.TargetID] = true
		case GrantRule:
			rules[g.TargetID] = true
		}
	}
	return trunks, rules, nil
}

// RoutingRule is a rule with the trunks it can use now, in order.
type RoutingRule struct {
	Route    DefaultOutboundRoute `json:"route"`
	Gateways []Gateway            `json:"gateways"`
	// Via is the global rule a tenant's rule sends the call to.
	Via *DefaultOutboundRoute `json:"via,omitempty"`
	// Hours, Inside and CallerID are the rule's schedule, destination in the
	// tenant and caller ID to show, when it has them.
	Hours    *RuleHours         `json:"hours,omitempty"`
	Inside   *DestinationAction `json:"inside,omitempty"`
	CallerID CallerID           `json:"caller_id"`
	// List is the rule's number list, and ViaList the global rule's.
	List    *RuleList `json:"list,omitempty"`
	ViaList *RuleList `json:"via_list,omitempty"`
	// Problem is why the rule can't be used now, "" when it can.
	Problem string `json:"problem,omitempty"`
	// Emergency is set for an emergency route (emergency_routes.go).
	Emergency *EmergencyScope `json:"emergency,omitempty"`
}

// RoutingRules are the rules a tenant's calls go through, in the order they
// are tried: its own, then the provider's. One that can't be used now (its
// trunk is off, or no longer allowed) is left out, so the next match gets
// its calls.
func RoutingRules(db *gorm.DB, tenantID uint) ([]RoutingRule, error) {
	all, err := AllRoutingRules(db, tenantID)
	usable := all[:0]
	for _, r := range all {
		if r.Problem == "" {
			usable = append(usable, r)
		}
	}
	return usable, err
}

// AllRoutingRules is RoutingRules with the ones that can't be used now.
func AllRoutingRules(db *gorm.DB, tenantID uint) ([]RoutingRule, error) {
	var routes []DefaultOutboundRoute
	if err := db.Where("enabled = ? AND (tenant_id IS NULL OR tenant_id = ?)", true, tenantID).
		Order(`CASE WHEN tenant_id IS NULL THEN 1 ELSE 0 END, "order" ASC, id ASC`).Find(&routes).Error; err != nil {
		return nil, fmt.Errorf("load routes: %w", err)
	}
	// A trunk that belongs to a tenant carries only its calls.
	var gateways []Gateway
	if err := UsableTrunks(db).Where("tenant_id IS NULL OR tenant_id = ?", tenantID).Find(&gateways).Error; err != nil {
		return nil, fmt.Errorf("load gateways: %w", err)
	}
	byID := make(map[uint]Gateway, len(gateways))
	for _, g := range gateways {
		byID[g.ID] = g
	}
	trunksOf := func(r *DefaultOutboundRoute, allowed func(uint) bool) (gws []Gateway, problem string) {
		first, ok := byID[r.GatewayID]
		switch {
		case !allowed(r.GatewayID):
			return nil, "its trunk isn't available to this tenant"
		case !ok:
			return nil, "its trunk is off or gone"
		}
		gws = []Gateway{first}
		if r.Gateway2ID != nil && allowed(*r.Gateway2ID) {
			if second, ok := byID[*r.Gateway2ID]; ok {
				gws = append(gws, second)
			}
		}
		return gws, ""
	}
	anyTrunk := func(uint) bool { return true }

	globals := map[uint]*DefaultOutboundRoute{}
	own := false
	for i := range routes {
		if routes[i].TenantID == nil {
			globals[routes[i].ID] = &routes[i]
		} else {
			own = true
		}
	}
	var trunks, offered map[uint]bool
	if own {
		var err error
		if trunks, offered, err = RoutingGrants(db, tenantID); err != nil {
			return nil, err
		}
	}

	var lists map[uint]bool // the provider's that the tenant may use
	for i := range routes {
		if routes[i].TenantID != nil && routes[i].NumberListID != nil {
			var err error
			if lists, err = ListGrants(db, tenantID); err != nil {
				return nil, err
			}
			break
		}
	}
	find := &ruleLists{db: db, byID: map[uint]*NumberList{}, trunk: byID}
	mayList := func(id uint) bool { return lists[id] }
	mine := func(id uint) bool { return trunks[id] || byID[id].TenantID != nil }
	providers := func(id uint) bool { return byID[id].TenantID == nil }

	rules := emergencyRules(db, tenantID, byID)
	for i := range routes {
		rule := RoutingRule{Route: routes[i]}
		switch {
		case routes[i].TenantID == nil:
			if routes[i].OnlyPicked {
				continue
			}
			rule.Gateways, rule.Problem = trunksOf(&routes[i], anyTrunk)
		case routes[i].Action == RouteRefuse, routes[i].Action == RouteInside:
		case routes[i].Action == RouteToGlobal:
			var id uint
			if routes[i].GlobalRouteID != nil {
				id = *routes[i].GlobalRouteID
			}
			if via := globals[id]; !offered[id] {
				rule.Problem = "its global route isn't available to this tenant"
			} else if via == nil {
				rule.Problem = "its global route is off or gone"
			} else {
				rule.Via = via
				rule.Gateways, rule.Problem = trunksOf(via, anyTrunk)
			}
		default:
			rule.Gateways, rule.Problem = trunksOf(&routes[i], mine)
		}
		if rule.Problem == "" {
			may := mine
			if routes[i].TenantID == nil {
				may = providers
			}
			rule.List, rule.Problem = find.of(&routes[i], may, mayList)
		}
		if rule.Via != nil && rule.Problem == "" {
			rule.ViaList, rule.Problem = find.of(rule.Via, providers, mayList)
		}
		if routes[i].TenantID != nil && rule.Problem == "" {
			rule.loadConditions(db, tenantID)
		}
		rules = append(rules, rule)
	}
	return rules, nil
}

// ShareTrunksOfGlobalRules makes trunks that global rules use the
// provider's, once. Trunks added while working in a tenant were marked as
// the tenant's, which meant nothing: they carried every tenant's calls.
// Now a tenant's trunk carries only its own.
func ShareTrunksOfGlobalRules(db *gorm.DB) error {
	return RunOnce(db, "routing_shared_trunks_v1", func(tx *gorm.DB) error {
		return tx.Exec(`UPDATE gateways SET tenant_id = NULL WHERE tenant_id IS NOT NULL AND id IN (
			SELECT gateway_id FROM default_outbound_routes WHERE tenant_id IS NULL AND deleted_at IS NULL
			UNION SELECT gateway2_id FROM default_outbound_routes WHERE tenant_id IS NULL AND deleted_at IS NULL AND gateway2_id IS NOT NULL)`).Error
	})
}

// TrunkInGlobalRule reports whether a global rule, or an emergency route
// that isn't one tenant's, sends calls to a trunk.
func TrunkInGlobalRule(db *gorm.DB, gatewayID uint) bool {
	var n int64
	db.Model(&DefaultOutboundRoute{}).Where("tenant_id IS NULL AND (gateway_id = ? OR gateway2_id = ?)", gatewayID, gatewayID).Count(&n)
	_, shared := TrunkInEmergencyRoute(db, gatewayID)
	return n > 0 || shared
}

// RouteCall is a call to find a rule for.
type RouteCall struct {
	Number  string // the number called, translated to E.164 or not yet
	Dialled string // what was dialled, when Number is no longer that
	// TollAllow and Tags are the call classes and tags of the extension
	// responsible for it. Nobody is for a broadcast or a callback.
	TollAllow string
	Tags      []string
	// Extension is that extension, which the call counts for (call_limit.go).
	Extension string
	// Inside: the call can be sent to something in the tenant instead
	// (MaySendInside). A fax or a broadcast can't.
	Inside bool
	At     time.Time // when, now if zero
	// Location is where the caller is (LocationVar), 0 for the tenant's
	// default. It decides an emergency call's route.
	Location uint
	// Code is the account code the caller entered (CodeOfPass).
	Code *AccountCode

	lists *listLookup // WithLists
}

var errEmergencyInstead = errors.New("the number dialled is an emergency number behind a prefix")

// taken is what a rule does with a call it matches.
type taken struct {
	// asked is the number the rule makes of the one called, sent what its
	// trunk is given: the same, unless a tenant's rule goes through a
	// global one, or a number list says how to send it.
	asked, sent string
	gateways    []Gateway // from the number list, nil for the rule's own
	offList     string    // why the number list left the call out
}

// takes reports whether the rule matches a call.
func (rule *RoutingRule) takes(country Country, number, dialled string, lists *listLookup) (t taken, ok bool) {
	r := &rule.Route
	emergency := country.IsEmergency(number)
	if rule.Emergency != nil {
		n := strings.TrimPrefix(number, "+")
		return taken{asked: n, sent: n}, emergency
	}
	if emergency && r.TenantID != nil {
		return t, false // emergency calls take the provider's rules
	}
	subject := number
	if r.MatchOn == MatchDialled {
		subject = dialled
	}
	asked, ok := r.Send(subject)
	if !ok {
		return t, false
	}
	called := number
	if r.MatchOn == MatchDialled {
		called = country.ToE164(strings.TrimPrefix(asked, r.PrependDigits))
	}
	entry, ok := rule.List.allows(lists, called, emergency)
	if !ok {
		return taken{offList: rule.List.why()}, false
	}
	if r.TenantID != nil && (r.Action == RouteRefuse || r.Action == RouteInside) {
		return t, true
	}
	sent, listed := asked, rule.List
	if rule.Via != nil {
		if subject = asked; rule.Via.MatchOn != MatchDialled {
			subject = country.ToE164(asked)
		}
		if sent, ok = rule.Via.Send(subject); !ok {
			return t, false
		}
		if called = subject; rule.Via.MatchOn == MatchDialled {
			called = country.ToE164(strings.TrimPrefix(sent, rule.Via.PrependDigits))
		}
		if entry, ok = rule.ViaList.allows(lists, called, emergency); !ok {
			return taken{offList: rule.ViaList.why()}, false
		}
		listed = rule.ViaList
	}
	if t.gateways = listed.trunksOf(entry); t.gateways != nil {
		if s := sendAs(country, entry.Send, called); s != "" {
			sent = s
		}
	}
	if !sendableRE.MatchString(sent) {
		return taken{}, false
	}
	// 911 isn't 9 for an outside line and then 11.
	if emergency && r.MatchOn == MatchDialled && !country.IsEmergency(strings.TrimPrefix(asked, r.PrependDigits)) {
		return taken{}, false
	}
	t.asked, t.sent = asked, sent
	return t, true
}

// matchRule finds the first rule that takes a call.
func matchRule(country Country, rules []RoutingRule, number, dialled string, call RouteCall) (*RoutingRule, taken) {
	for i := range rules {
		if rules[i].notFor(call) != "" {
			continue
		}
		if t, ok := rules[i].takes(country, number, dialled, call.lists); ok {
			return &rules[i], t
		}
	}
	return nil, taken{}
}

// sendableRE is what may go into a dial string: a rule's own pattern may
// match anything.
var sendableRE = regexp.MustCompile(`^[+0-9A-Za-z*#._-]+$`)

// PickRule decides how a call leaves: the first rule that matches it, or
// why it may not. The first match is the only one tried, so a call that its
// class refuses doesn't reach the trunk of a later, more general rule.
//
// A tenant that is turned off gets out only to emergency numbers, behind a
// prefix or not. Its calls inside go on.
func PickRule(db *gorm.DB, tenantID uint, country Country, rules []RoutingRule, call RouteCall) (OutboundPick, error) {
	pick, err := pickRule(db, tenantID, country, rules, call)
	if (err == nil && pick.Inside == nil || errors.Is(err, ErrNumberBarred)) && !pick.Emergency && TenantOff(db, tenantID) {
		return OutboundPick{Country: country, Number: pick.Number, Translated: pick.Translated, Called: pick.Called}, ErrTenantOff
	}
	if err == nil && pick.Inside == nil && !pick.Emergency {
		err = pick.guard(db, tenantID, call)
	}
	return pick, err
}

func pickRule(db *gorm.DB, tenantID uint, country Country, rules []RoutingRule, call RouteCall) (OutboundPick, error) {
	pick := OutboundPick{Country: country, Emergency: country.IsEmergency(call.Number)}
	pick.Number = country.ToE164(call.Number)
	pick.Translated = pick.Number != call.Number
	dialled := call.Dialled
	if dialled == "" {
		dialled = call.Number
	}
	allowed := func(number string) error {
		if NumberBarred(call.TollAllow, number, country) {
			return ErrNumberBarred
		}
		if pick.Block = CallBlockedTo(db, tenantID, number); pick.Block != nil {
			return ErrNumberBlocked
		}
		return nil
	}
	if err := allowed(pick.Number); err != nil {
		return pick, err
	}

	call = call.WithLists(db)
	rule, found := matchRule(country, rules, pick.Number, dialled, call)
	if call.lists.err != nil && !pick.Emergency {
		return pick, call.lists.err // a later rule may be wrong for it
	}
	asked := found.asked
	if rule == nil {
		return pick, ErrNoRoute
	}
	if rule.Route.TenantID != nil && endsInEmergency(country, dialled) {
		// No rule of a tenant's stops 9911, where a later one makes it 911.
		for i := range rules {
			if &rules[i] == rule {
				if p, err := pickRule(db, tenantID, country, rules[i+1:], call); EmergencyBehindPrefix(err) {
					return p, err
				}
			}
		}
	}
	if inside := rule.Route.Action == RouteInside; rule.Route.TenantID != nil && (inside || rule.Route.Action == RouteRefuse) {
		if !inside || !rule.forTags(call.Tags) {
			pick.SkippedRoutes = []DefaultOutboundRoute{rule.Route}
			if inside {
				return pick, ErrRuleTags
			}
			return pick, ErrRuleRefuses
		}
		pick.Route, pick.Inside = rule.Route, rule.Inside
		return pick, nil
	}
	// Who is really called decides what is allowed: 9 + a number is held to
	// that number's rules, and so is the number a short code stands for.
	reached := []string{country.ToE164(strings.TrimPrefix(asked, rule.Route.PrependDigits))}
	if full := country.ToE164(asked); strings.HasPrefix(full, "+") && full != reached[0] {
		reached = append(reached, full)
	}
	if !pick.Emergency {
		for _, n := range append(reached, asked) {
			if country.IsEmergency(n) {
				pick.Number = strings.TrimPrefix(n, "+")
				return pick, errEmergencyInstead
			}
		}
	}
	// A rule on the international format has the whole number already; what
	// it sends is how its trunk wants it written. A tenant's can still turn
	// the number into another one, which is then held to its own rules.
	if rule.Route.MatchOn != MatchDialled {
		full := country.ToE164(asked)
		abroad := country.IsInternational(full)
		if rule.Route.TenantID != nil && full != pick.Number && (abroad || rule.Route.PrependDigits != "" || rule.Via != nil) {
			if err := allowed(full); err != nil {
				return pick, err
			}
			if abroad && !country.IsInternational(pick.Number) {
				pick.Called = full
			}
		}
	} else {
		if real := reached[len(reached)-1]; real != pick.Number {
			pick.Called = real
		}
		for _, n := range reached {
			if err := allowed(n); err != nil {
				return pick, err
			}
		}
	}
	route := rule.Route
	if !route.NeedsCode && !rule.forTags(call.Tags) {
		pick.SkippedRoutes = []DefaultOutboundRoute{route}
		return pick, ErrRuleTags
	}
	if !TollAllowed(call.TollAllow, route.TollAllow, pick.Emergency) {
		pick.SkippedRoutes = []DefaultOutboundRoute{route}
		return pick, ErrNumberBarred
	}
	if rule.Via != nil {
		if !TollAllowed(call.TollAllow, rule.Via.TollAllow, pick.Emergency) {
			pick.SkippedRoutes = []DefaultOutboundRoute{*rule.Via}
			return pick, ErrNumberBarred
		}
		if RouteOwnClass(rule.Via.TollAllow) != "" {
			route.TollAllow = rule.Via.TollAllow // what the call is billed as
		}
	}
	pick.Route, pick.Sent, pick.Gateways, pick.CallerID = route, found.sent, rule.Gateways, rule.CallerID
	if found.gateways != nil {
		pick.Gateways = found.gateways
	}
	if rule.Emergency != nil {
		for i := range rules {
			if &rules[i] == rule {
				pick.Gateways = spareTrunks(country, rule.Gateways, rules[i+1:], pick.Sent, call)
			}
		}
	}
	if !pick.Emergency {
		pick.CodeTags, pick.AnyCode = rule.asksCode(call)
		if err := checkCode(db, tenantID, pick.CodeTags, pick.AnyCode, call); err != nil {
			return pick, err
		}
	}
	return pick, nil
}

// endsInEmergency reports whether a number could be an emergency one behind
// a prefix.
func endsInEmergency(country Country, number string) bool {
	for _, n := range country.allEmergencyNumbers() {
		if strings.HasSuffix(number, n) && number != n {
			return true
		}
	}
	return false
}

// EmergencyBehindPrefix reports that a rule would take a prefix off and
// call an emergency number (9911). The call is to that number instead, so
// it gets everything an emergency call does.
func EmergencyBehindPrefix(err error) bool { return errors.Is(err, errEmergencyInstead) }

// instead is the same call to another number.
func (c RouteCall) instead(number string) RouteCall {
	c.Number, c.Dialled = number, ""
	return c
}

// PickRoute is PickRule for a tenant, with its country and the rules in use.
func PickRoute(db *gorm.DB, tenantID uint, call RouteCall) (OutboundPick, error) {
	rules, err := RoutingRules(db, tenantID)
	if err != nil {
		return OutboundPick{Number: call.Number, Country: CountryByCode(DefaultCountry)}, err
	}
	country := TenantCountry(db, tenantID)
	rules = WithoutEmergencyFor(db, tenantID, country, rules, call.Number)
	pick, err := PickRule(db, tenantID, country, rules, call)
	if EmergencyBehindPrefix(err) {
		return PickRule(db, tenantID, country, rules, call.instead(pick.Number))
	}
	return pick, err
}
