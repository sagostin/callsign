package models

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"gorm.io/gorm"
)

// Routing rules: the ordered table that decides how a call leaves. A rule
// matches the number, changes it and names the trunks to try. Every kind of
// call goes through the same rules: calls dialled on a phone (the dialplan
// asks for each one), and those CallSign places or forwards itself (faxes,
// callbacks, broadcasts). docs/ROUTING_RULES_DESIGN.md has where this is
// going: rules per tenant, tags and codes.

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

// RoutingRule is a rule with the trunks it can use now, in order.
type RoutingRule struct {
	Route    DefaultOutboundRoute `json:"route"`
	Gateways []Gateway            `json:"gateways"`
}

// RoutingRules are the rules in use, in the order they are tried. One whose
// trunk is missing or off is left out, so the next match gets its calls.
func RoutingRules(db *gorm.DB) ([]RoutingRule, error) {
	var routes []DefaultOutboundRoute
	if err := db.Where("enabled = ?", true).Order(`"order" ASC, id ASC`).Find(&routes).Error; err != nil {
		return nil, fmt.Errorf("load routes: %w", err)
	}
	var gateways []Gateway
	if err := db.Where("enabled = ?", true).Find(&gateways).Error; err != nil {
		return nil, fmt.Errorf("load gateways: %w", err)
	}
	byID := make(map[uint]Gateway, len(gateways))
	for _, g := range gateways {
		byID[g.ID] = g
	}
	var rules []RoutingRule
	for _, r := range routes {
		first, ok := byID[r.GatewayID]
		if !ok {
			continue
		}
		rule := RoutingRule{Route: r, Gateways: []Gateway{first}}
		if r.Gateway2ID != nil {
			if second, ok := byID[*r.Gateway2ID]; ok {
				rule.Gateways = append(rule.Gateways, second)
			}
		}
		rules = append(rules, rule)
	}
	return rules, nil
}

// RouteCall is a call to find a rule for.
type RouteCall struct {
	Number    string // the number called, translated to E.164 or not yet
	Dialled   string // what was dialled, when Number is no longer that
	TollAllow string // the call classes of whoever is responsible for it
}

var errEmergencyInstead = errors.New("the number dialled is an emergency number behind a prefix")

// matchRule finds the first rule for a number and what it sends.
func matchRule(rules []RoutingRule, number, dialled string) (*RoutingRule, string) {
	for i := range rules {
		subject := number
		if rules[i].Route.MatchOn == MatchDialled {
			subject = dialled
		}
		sent, ok := rules[i].Route.Send(subject)
		if !ok || !sendableRE.MatchString(sent) {
			continue
		}
		// 911 isn't 9 for an outside line and then 11.
		if rules[i].Route.MatchOn == MatchDialled && IsEmergencyNumber(number) &&
			!IsEmergencyNumber(strings.TrimPrefix(sent, rules[i].Route.PrependDigits)) {
			continue
		}
		return &rules[i], sent
	}
	return nil, ""
}

// sendableRE is what may go into a dial string: a rule's own pattern may
// match anything.
var sendableRE = regexp.MustCompile(`^[+0-9A-Za-z*#._-]+$`)

// PickRule decides how a call leaves: the first rule that matches it, or
// why it may not. The first match is the only one tried, so a call that its
// class refuses doesn't reach the trunk of a later, more general rule.
func PickRule(db *gorm.DB, tenantID uint, country Country, rules []RoutingRule, call RouteCall) (OutboundPick, error) {
	pick := OutboundPick{Country: country, Emergency: IsEmergencyNumber(call.Number)}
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

	rule, sent := matchRule(rules, pick.Number, dialled)
	if rule == nil {
		return pick, ErrNoRoute
	}
	if rule.Route.MatchOn == MatchDialled {
		// The rule may take a prefix off: who is really called decides
		// what is allowed, so 9 + a number is held to that number's rules.
		real := country.ToE164(strings.TrimPrefix(sent, rule.Route.PrependDigits))
		if IsEmergencyNumber(real) && !pick.Emergency {
			pick.Number = strings.TrimPrefix(real, "+")
			return pick, errEmergencyInstead
		}
		if real != pick.Number {
			pick.Called = real
		}
		if err := allowed(real); err != nil {
			return pick, err
		}
	}
	if !TollAllowed(call.TollAllow, rule.Route.TollAllow, pick.Emergency) {
		pick.SkippedRoutes = []DefaultOutboundRoute{rule.Route}
		return pick, ErrNumberBarred
	}
	pick.Route, pick.Sent, pick.Gateways = rule.Route, sent, rule.Gateways
	return pick, nil
}

// EmergencyBehindPrefix reports that a rule would take a prefix off and
// call an emergency number (9911). The call is to that number instead, so
// it gets everything an emergency call does.
func EmergencyBehindPrefix(err error) bool { return errors.Is(err, errEmergencyInstead) }

// PickRoute is PickRule for a tenant, with its country and the rules in use.
func PickRoute(db *gorm.DB, tenantID uint, call RouteCall) (OutboundPick, error) {
	rules, err := RoutingRules(db)
	if err != nil {
		return OutboundPick{Number: call.Number, Country: CountryByCode(DefaultCountry)}, err
	}
	country := TenantCountry(db, tenantID)
	pick, err := PickRule(db, tenantID, country, rules, call)
	if EmergencyBehindPrefix(err) {
		return PickRule(db, tenantID, country, rules, RouteCall{Number: pick.Number, TollAllow: call.TollAllow})
	}
	return pick, err
}
