package handlers

import (
	"errors"
	"fmt"
	"regexp"
	"regexp/syntax"
	"strings"

	"callsign/models"

	log "github.com/sirupsen/logrus"
)

// Where a tenant's dialplan may send a call. Outside calls go through
// "transfer", which puts them on the outbound routes; a tenant never names a
// trunk or an outside address itself. Each application that can place a call
// takes only the forms listed here, as FreeSWITCH has too many ways to write
// one to refuse them by name.

var (
	errOutsideTarget = errors.New(`bridge: only extensions can be called here, like user/1001@${domain_name}. For an outside number use "transfer" with the number; trunks and outside addresses are set up by a system admin`)

	dialOptions = regexp.MustCompile(`^(?:\{([^{}\[\]$]*)\}|\[([^{}\[\]$]*)\])`)
	dialTarget  = regexp.MustCompile(`^(?:user|group)/([\w.+*#-]+)(?:@([\w.-]+))?$`)
	loopTarget  = regexp.MustCompile(`^loopback/([\w.+*#-]+)/([\w.-]+)(?:/(?i:xml))?$`)
	dialSplit   = regexp.MustCompile(`:_:|[,|]`)

	plainNumber    = regexp.MustCompile(`^[\w.+*#-]+$`)
	conferenceRoom = regexp.MustCompile(`^[\w.-]+(?:@[\w.-]+)?(?:\+\d*)?(?:\+flags\{[a-z|-]*\})?$`)
	variableName   = regexp.MustCompile(`^(?i:nolocal:)?[\w.-]+$`)
	captureRef     = regexp.MustCompile(`\$[1-9]`)
)

// dialOptionNames are the options a bridge may carry.
var dialOptionNames = map[string]bool{
	"call_timeout": true, "originate_timeout": true, "leg_timeout": true, "leg_delay_start": true,
	"ignore_early_media": true, "ringback": true, "instant_ringback": true, "alert_info": true,
	"origination_caller_id_name": true, "origination_caller_id_number": true,
	"sip_auto_answer": true, "hangup_after_bridge": true, "continue_on_fail": true,
}

// steeringMarkers are parts of the names of channel variables that decide
// where a call goes, or that CallSign counts and limits calls by.
var steeringMarkers = []string{
	"callsign_", "tenant_id", "domain", "context", "dialplan", "transfer", "fallback",
	"orbit", "_exten", "exec", "loopback", "campon", "sip_route", "sip_invite",
	"sip_network", "sip_req", "sip_to_uri", "fs_path", "dial_string", "gateway",
}

// checkCallTarget refuses an action that would call or send a call anywhere
// but the tenant's own numbers and outbound routes.
func checkCallTarget(app, data, domain string) error {
	if domain == "" {
		domain = "this-tenant.invalid" // not known yet: only ${domain_name} fits
	}
	// The only variable a target may hold: others could be set to a trunk.
	target := strings.ReplaceAll(strings.TrimSpace(data), "${domain_name}", domain)
	own := func(d string) bool { return d == domain }
	switch app {
	case "bridge":
		for strings.HasPrefix(target, "{") {
			rest, err := cutDialOptions(target)
			if err != nil {
				return err
			}
			target = rest
		}
		for _, leg := range dialSplit.Split(maskOptions(target), -1) {
			leg = strings.TrimSpace(leg)
			if m := dialTarget.FindStringSubmatch(leg); m != nil && (m[2] == "" || own(m[2])) {
				continue
			}
			if m := loopTarget.FindStringSubmatch(leg); m != nil && own(m[2]) {
				continue
			}
			return errOutsideTarget
		}
		return checkLegOptions(target)
	case "transfer":
		f := strings.Fields(target)
		if len(f) > 1 && (f[0] == "-bleg" || f[0] == "-both") {
			f = f[1:]
		}
		if len(f) == 0 || !plainNumber.MatchString(f[0]) {
			return errors.New("transfer: enter one number, like 1001 XML ${domain_name}")
		}
		if len(f) == 1 || len(f) == 3 && strings.EqualFold(f[1], "xml") && own(f[2]) {
			return nil
		}
		if len(f) == 3 && strings.EqualFold(f[1], "xml") {
			return fmt.Errorf("transfer: context %q is not this tenant's", f[2])
		}
		return errors.New("transfer: use a number alone, or a number followed by XML ${domain_name}")
	case "conference":
		if !conferenceRoom.MatchString(target) {
			return errors.New("conference: enter a room, like 3000@default")
		}
	case "limit":
		// limit <backend> <realm> <id> [<max>[/<seconds>] [<number when full>]]
		f := strings.Fields(target)
		if len(f) < 3 || len(f) > 5 || strings.ContainsAny(target, "$'") || strings.HasPrefix(strings.ToLower(f[1]), "callsign") ||
			len(f) == 5 && !plainNumber.MatchString(f[4]) {
			return errors.New("limit: use <backend> <realm> <id> <max>, and a number to send callers to when it is full")
		}
	case "set", "export", "unset":
		name, _, _ := strings.Cut(target, "=")
		name = strings.ToLower(strings.TrimSpace(name))
		if !variableName.MatchString(name) {
			return fmt.Errorf("%s: %q is not a variable name", app, name)
		}
		if name == "transfer_ringback" {
			return nil
		}
		for _, m := range steeringMarkers {
			if strings.Contains(name, m) {
				return fmt.Errorf("%s: %q can't be changed in tenant dialplans", app, name)
			}
		}
	}
	return nil
}

// cutDialOptions checks the {options} or [options] s starts with and returns
// what follows them.
func cutDialOptions(s string) (string, error) {
	m := dialOptions.FindStringSubmatch(s)
	if m == nil {
		return "", errOutsideTarget
	}
	for _, o := range strings.Split(m[1]+m[2], ",") {
		name, _, _ := strings.Cut(o, "=")
		if name = strings.TrimSpace(name); name != "" && !dialOptionNames[strings.ToLower(name)] {
			return "", fmt.Errorf("bridge: option %q is not allowed in tenant dialplans", name)
		}
	}
	return s[len(m[0]):], nil
}

var legOptions = regexp.MustCompile(`(^|:_:|[,|])\s*\[[^\[\]{}$]*\]`)

// maskOptions takes the [options] off the start of each leg; their commas
// don't separate legs.
func maskOptions(s string) string { return legOptions.ReplaceAllString(s, "$1") }

func checkLegOptions(s string) error {
	for _, o := range legOptions.FindAllString(s, -1) {
		if _, err := cutDialOptions(o[strings.Index(o, "["):]); err != nil {
			return err
		}
	}
	return nil
}

// fillCaptures puts a digit in place of $1…$9, which hold what the
// conditions captured. Whoever dials chooses that text, so the captures may
// only take what a number is made of.
func fillCaptures(data string, details []models.DialplanDetail) (string, error) {
	if !captureRef.MatchString(data) {
		return data, nil
	}
	for _, d := range details {
		if d.ConditionExpression == "" {
			continue
		}
		re, err := syntax.Parse(d.ConditionExpression, syntax.Perl)
		if err != nil || strings.Contains(d.ConditionExpression, "${") || !capturesNumbers(re, false) {
			return "", fmt.Errorf(`condition %q: to use $1 in an action, capture digits only, like ^9(\d+)$`, d.ConditionExpression)
		}
	}
	return captureRef.ReplaceAllString(data, "1"), nil
}

// capturesNumbers reports whether every capture group in re takes only
// letters, digits and + * # . _ -
func capturesNumbers(re *syntax.Regexp, inside bool) bool {
	inside = inside || re.Op == syntax.OpCapture
	if inside {
		switch re.Op {
		case syntax.OpAnyChar, syntax.OpAnyCharNotNL:
			return false
		case syntax.OpLiteral:
			if !plainNumber.MatchString(string(re.Rune)) {
				return false
			}
		case syntax.OpCharClass:
			for i := 0; i+1 < len(re.Rune); i += 2 {
				lo, hi := re.Rune[i], re.Rune[i+1]
				if hi > 'z' {
					return false
				}
				for r := lo; r <= hi; r++ {
					if !plainNumber.MatchString(string(r)) {
						return false
					}
				}
			}
		}
	}
	for _, sub := range re.Sub {
		if !capturesNumbers(sub, inside) {
			return false
		}
	}
	return true
}

// WarnTenantDialplans logs the saved dialplans and number actions that a
// tenant admin couldn't save now. They keep working, as a system admin may
// have made them, but one made by a tenant may call out past its limits.
func (h *Handler) WarnTenantDialplans() {
	var plans []models.Dialplan
	h.DB.Where("tenant_id IS NOT NULL AND enabled = ?", true).Preload("Details", "enabled = ?", true).Find(&plans)
	for _, dp := range plans {
		domain := h.tenantDomain(*dp.TenantID)
		for _, d := range dp.Details {
			data, err := fillCaptures(d.ActionData, dp.Details)
			if err == nil {
				err = checkDialplanAction(d.ActionApplication, data, domain)
			}
			if err != nil {
				log.WithFields(log.Fields{"tenant_id": *dp.TenantID, "dialplan_id": dp.ID, "name": dp.DialplanName}).
					Warnf("Tenant dialplan sends calls where tenant admins may not; check who made it: %v", err)
				break
			}
		}
	}
	var numbers []models.Destination
	h.DB.Where("destination_action <> '' AND enabled = ?", true).Find(&numbers)
	for _, n := range numbers {
		app, data, _ := strings.Cut(strings.TrimSpace(n.DestinationAction), " ")
		if err := checkDialplanAction(app, data, h.tenantDomain(n.TenantID)); err != nil {
			log.WithFields(log.Fields{"tenant_id": n.TenantID, "number_id": n.ID}).
				Warnf("Number action sends calls where tenant admins may not; check who made it: %v", err)
		}
	}
}
