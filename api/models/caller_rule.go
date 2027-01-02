package models

import (
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// CallerRule sends certain callers of a number somewhere else than its
// usual destination. A number's rules are tried in order: the first that
// has the caller decides.
type CallerRule struct {
	Name string `json:"name"`
	// Callers: whole numbers (+15125550188), beginnings of numbers ending
	// in * (+1512*), and CallerHidden.
	Callers           []string `json:"callers"`
	DestinationType   string   `json:"destination_type"`
	DestinationTarget string   `json:"destination_target"`
	// AlertInfo is a ring tone name that replaces the number's.
	AlertInfo string `json:"alert_info"`
	// What it says for a queue replaces what the number says.
	QueueWants
}

// CallerHidden in a rule stands for callers who hide their number.
const CallerHidden = "anonymous"

// CallerRuleVar is the channel variable with the name of the rule a call
// followed.
const CallerRuleVar = "callsign_caller_rule"

// Limits of a number's rules: they are all in the dialplan of each call.
const (
	MaxCallerRules   = 20
	MaxRuleCallers   = 100
	maxRuleNameChars = 60
)

// callerMatch is one caller of a rule as a call block, which knows how
// numbers are written and sent.
func callerMatch(caller string) CallBlock {
	switch rest, prefix := strings.CutSuffix(caller, "*"); {
	case caller == CallerHidden:
		return CallBlock{MatchType: BlockAnonymous}
	case prefix:
		return CallBlock{MatchType: BlockPrefix, Number: rest}
	}
	return CallBlock{MatchType: BlockExact, Number: caller}
}

// CallerExpression matches the rule's callers (PCRE, for the dialplan), or
// is "" when it has none.
func (r *CallerRule) CallerExpression(country Country) string {
	var all []string
	for _, c := range r.Callers {
		m := callerMatch(c)
		if e := m.CallerExpression(country); e != "" {
			all = append(all, e)
		}
	}
	return strings.Join(all, "|")
}

// describe lists the rule's callers for people, shortened.
func (r *CallerRule) describe() string {
	var parts []string
	for i, c := range r.Callers {
		if i == 3 {
			parts = append(parts, fmt.Sprintf("%d more", len(r.Callers)-i))
			break
		}
		m := callerMatch(c)
		parts = append(parts, m.Label())
	}
	return strings.Join(parts, ", ")
}

// CleanCallerRules checks a number's rules and puts their callers in the
// form they are stored in.
func CleanCallerRules(db *gorm.DB, tenantID uint, rules []CallerRule) error {
	if len(rules) > MaxCallerRules {
		return fmt.Errorf("a number can have up to %d caller rules", MaxCallerRules)
	}
	country := TenantCountry(db, tenantID)
	for i := range rules {
		r := &rules[i]
		r.Name = strings.TrimSpace(r.Name)
		if r.Name == "" || len([]rune(r.Name)) > maxRuleNameChars {
			return fmt.Errorf("give caller rule %d a name, up to %d characters", i+1, maxRuleNameChars)
		}
		fail := func(err error) error { return fmt.Errorf("caller rule %q: %w", r.Name, err) }
		callers, seen := []string{}, map[string]bool{}
		for _, c := range r.Callers {
			c = strings.TrimSpace(c)
			if c == "" {
				continue
			}
			if !strings.EqualFold(c, CallerHidden) {
				b := CallBlock{Number: c}
				if err := b.Clean(country); err != nil {
					return fail(err)
				}
				c = b.Number
				if b.MatchType == BlockPrefix {
					c += "*"
				}
			} else {
				c = CallerHidden
			}
			if !seen[c] {
				seen[c] = true
				callers = append(callers, c)
			}
		}
		if len(callers) == 0 {
			return fail(errors.New("add the callers it is for"))
		}
		if len(callers) > MaxRuleCallers {
			return fail(fmt.Errorf("up to %d callers", MaxRuleCallers))
		}
		r.Callers = callers
		r.DestinationTarget = strings.TrimSpace(r.DestinationTarget)
		if _, ok := LookupDestinationType(r.DestinationType); !ok || r.DestinationType == DestCustom {
			return fail(errors.New("choose where its calls go"))
		}
		if err := ValidateDestination(db, tenantID, r.DestinationType, r.DestinationTarget); err != nil {
			return fail(err)
		}
		r.AlertInfo = strings.TrimSpace(r.AlertInfo)
		if err := CheckRingTone(r.AlertInfo); err != nil {
			return fail(err)
		}
		if err := r.QueueWants.Check(db, tenantID); err != nil {
			return fail(err)
		}
	}
	return nil
}
