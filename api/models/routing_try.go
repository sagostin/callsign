package models

import (
	"errors"
	"regexp"
	"strings"

	"gorm.io/gorm"
)

// RouteTrial is what would happen to a call: the answer of "try a number".
type RouteTrial struct {
	Outcome string `json:"outcome"` // TrialSent, TrialCode, TrialRefused, TrialInside, TrialNoRoute
	Dialled string `json:"dialled"`
	Number  string `json:"number"` // in international format
	// Reason is why it's refused, or what inside the tenant answers.
	Reason    string `json:"reason,omitempty"`
	Emergency bool   `json:"emergency,omitempty"`
	Rule      string `json:"rule,omitempty"`
	Global    bool   `json:"global,omitempty"` // Rule is the provider's
	Via       string `json:"via,omitempty"`    // the global rule it goes through
	Sent      string `json:"sent,omitempty"`
	List      string `json:"list,omitempty"`     // the number list the rule goes by
	OffList   bool   `json:"off_list,omitempty"` // it takes numbers that aren't on it
	// Trunks are named only when the tenant's own rule picked them.
	Trunks []string `json:"trunks,omitempty"`
	// CallerID is the number the rule shows instead of the usual one.
	CallerID string      `json:"caller_id,omitempty"`
	Steps    []TrialStep `json:"steps"`
}

// TrialStep is one rule looked at, in order, up to the one that matched.
type TrialStep struct {
	Rule   string `json:"rule"`
	Global bool   `json:"global"`
	Result string `json:"result"` // "match", "no match", or why it's passed over
}

const (
	TrialSent    = "sent"
	TrialCode    = "code" // sent, once the caller enters a code
	TrialRefused = "refused"
	TrialInside  = "inside"
	TrialNoRoute = "no_route"
)

// TryRoute says what would happen if call.Number were dialled by someone
// with these call classes and tags. It uses the same rules and decision as
// a real call.
func TryRoute(db *gorm.DB, tenantID uint, call RouteCall) (RouteTrial, error) {
	number := call.Number
	call.Inside = true
	call = call.WithLists(db)
	country := TenantCountry(db, tenantID)
	t := RouteTrial{Dialled: number, Number: country.ToE164(number), Steps: []TrialStep{}}
	all, err := AllRoutingRules(db, tenantID)
	if err != nil {
		return t, err
	}
	all = WithoutEmergencyFor(db, tenantID, country, all, number)
	// What the tenant's dialplan has before the rules.
	if !country.IsEmergency(number) {
		if t.Reason = featureCodeLabel(db, tenantID, number); t.Reason == "" {
			t.Reason = DialTargetLabel(db, tenantID, number)
		}
		if t.Reason != "" {
			t.Outcome = TrialInside
			return t, nil
		}
	}
	var rules []RoutingRule
	for _, r := range all {
		if r.Problem == "" {
			rules = append(rules, r)
		}
	}
	pick, err := PickRule(db, tenantID, country, rules, call)
	if EmergencyBehindPrefix(err) {
		number, t.Number = pick.Number, pick.Number
		call = call.instead(number)
		pick, err = PickRule(db, tenantID, country, rules, call)
	}
	t.Emergency = pick.Emergency

	var hit *RoutingRule
	for i, result := range RuleResults(country, all, t.Number, number, call, pick.Emergency) {
		r := &all[i]
		if result == RuleLeftOut {
			continue
		}
		t.Steps = append(t.Steps, TrialStep{Rule: r.Route.Name, Global: r.Route.TenantID == nil, Result: result})
		if result == RuleMatch {
			hit = r
		}
	}
	if hit != nil {
		t.Rule, t.Global = hit.Route.Name, hit.Route.TenantID == nil
		if hit.Via != nil {
			t.Via = hit.Via.Name
		}
		if l := hit.List; l != nil {
			t.List, t.OffList = l.Name, l.Not
		}
	}
	switch {
	case err == nil && pick.Inside != nil:
		t.Outcome, t.Reason = TrialInside, DestinationLabel(db, tenantID, pick.Route.DestType, pick.Route.DestTarget)
	case err == nil, errors.Is(err, ErrNeedsCode):
		t.CallerID = pick.CallerID.Number
		t.Outcome, t.Sent = TrialSent, pick.Sent
		if err != nil {
			t.Outcome, t.Reason = TrialCode, pick.CodeText()
		}
		if hit != nil && !t.Global && hit.Via == nil {
			for _, g := range pick.Gateways {
				t.Trunks = append(t.Trunks, g.GatewayName)
			}
		}
	case pick.Refusal(err) != "":
		t.Outcome, t.Reason = TrialRefused, pick.Refusal(err)
	case pick.Emergency && !country.emergencyHere(number) && DialTargetLabel(db, tenantID, number) != "":
		t.Outcome, t.Reason, t.Emergency = TrialInside, DialTargetLabel(db, tenantID, number), false
	default:
		t.Outcome, t.Reason = TrialNoRoute, "No rule takes this number"
	}
	return t, nil
}

// CodeText says which codes the call takes.
func (pick *OutboundPick) CodeText() string {
	if pick.AnyCode != nil {
		return "It asks for a code. Any with " + pick.AnyCode.Length() + " is taken, and goes on the call record"
	}
	var tags []string
	for _, t := range pick.CodeTags {
		if len(t) > 0 {
			tags = append(tags, strings.Join(t, " or "))
		}
	}
	if len(tags) == 0 {
		return "It needs an account code"
	}
	return "It needs an account code tagged " + strings.Join(tags, ", and ")
}

// Refusal says why a call may not go out, "" if err isn't a refusal.
func (pick *OutboundPick) Refusal(err error) string {
	switch {
	case errors.Is(err, ErrTenantOff):
		return "The tenant is turned off, so only emergency calls go out"
	case errors.Is(err, ErrNumberBlocked):
		return "Stopped by call block " + pick.Block.Label()
	case errors.Is(err, ErrCallLimit):
		return "The call limit of " + pick.Limit.Text() + " is reached"
	case errors.Is(err, ErrCountryOff):
		return "Calls to this country aren't allowed (Call Limits)"
	case errors.Is(err, ErrRuleRefuses):
		return "This rule refuses it"
	case errors.Is(err, ErrRuleTags):
		return "This rule is only for extensions tagged " + strings.Join(pick.SkippedRoutes[0].Tags, " or ")
	case errors.Is(err, ErrNeedsCode):
		return "It needs an account code, and there's nobody on this call to enter one"
	case errors.Is(err, ErrNoCodes):
		return pick.CodeText() + ", and there isn't one that works"
	case errors.Is(err, ErrNumberBarred) && len(pick.SkippedRoutes) > 0:
		return "The extension isn't allowed " + RouteOwnClass(pick.SkippedRoutes[0].TollAllow) + " calls"
	case errors.Is(err, ErrNumberBarred):
		return "The extension isn't allowed to call this number"
	}
	return ""
}

const (
	RuleMatch   = "match"
	RuleNoMatch = "no match"
	RuleLeftOut = "" // an emergency route, for any other number
)

// RuleResults says what became of each rule, up to the one that matched.
// number is in international format, dialled as the caller put it.
func RuleResults(country Country, all []RoutingRule, number, dialled string, call RouteCall, emergency bool) []string {
	var results []string
	for i := range all {
		r := &all[i]
		result := RuleNoMatch
		if r.Emergency != nil && !emergency {
			result = RuleLeftOut
		} else if t, ok := r.takes(country, number, dialled, call.lists); r.Problem != "" {
			result = "passed over: " + r.Problem
		} else if why := r.notFor(call); ok && why != "" {
			result = "passed over: " + why
		} else if ok {
			return append(results, RuleMatch)
		} else if t.offList != "" && r.notFor(call) == "" {
			result = "passed over: " + t.offList
		}
		results = append(results, result)
	}
	return results
}

func featureCodeLabel(db *gorm.DB, tenantID uint, number string) string {
	var codes []FeatureCode
	db.Where("enabled = ? AND (tenant_id IS NULL OR tenant_id = ?)", true, tenantID).Find(&codes)
	for _, c := range codes {
		if c.CodeRegex != "" {
			if re, err := regexp.Compile(c.CodeRegex); err == nil && re.MatchString(number) {
				return "Feature code " + c.Name
			}
		}
		if c.Code == number {
			return "Feature code " + c.Name
		}
	}
	return ""
}
