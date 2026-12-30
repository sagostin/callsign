// Package policy decides how a fax call negotiates: T.38 or audio, ECM,
// V.17 and any extra channel variables. Decisions come from rules (an
// admin's or learned from failures), then probing between two numbers,
// then defaults; within one job, later attempts escalate to safer settings.
package policy

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"callsign/models"

	"gorm.io/gorm"
)

// Call types: whether the PBX itself sends or receives the fax, or passes
// it through to a fax machine.
const (
	Softmodem = models.FaxAppliesSoftmodem
	Bridge    = models.FaxAppliesBridge
)

const (
	// ProbeWindow is how long a failed call between two numbers makes the
	// next one try the other T.38 setting.
	ProbeWindow = 15 * time.Minute
	// AutoRuleTTL is how long a learned rule lasts after its last failure.
	AutoRuleTTL = 30 * 24 * time.Hour
	// HealAfter successes in a row remove a number's learned rules.
	HealAfter = 3
)

// learnSteps are the rules added as a number keeps failing: the first
// failure turns T.38 off, the second ECM, the third V.17.
var learnSteps = []string{models.FaxEffectT38Off, models.FaxEffectECMOff, models.FaxEffectV17Off}

// Reason explains one setting of a decision.
type Reason struct {
	Setting string `json:"setting"` // t38, ecm, v17 or a variable name
	Value   string `json:"value"`
	Source  string `json:"source"` // default, rule, probe, retry
	RuleID  uint   `json:"rule_id,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

// Decision is how one fax call negotiates.
type Decision struct {
	T38        bool              `json:"t38"`         // accept T.38
	T38Request bool              `json:"t38_request"` // ask for T.38 (when the PBX may)
	ECM        bool              `json:"ecm"`
	V17        bool              `json:"v17"`
	Vars       map[string]string `json:"vars,omitempty"`
	RuleIDs    []uint            `json:"rule_ids,omitempty"`
	Reasons    []Reason          `json:"reasons"`
}

// ChannelVars are the variables that apply the decision. outside says
// whether the PBX may ask the far end for T.38 (calls with a carrier); on
// calls from phones and PBXes it only accepts it.
func (d Decision) ChannelVars(outside bool) [][2]string {
	out := [][2]string{
		{"fax_enable_t38", strconv.FormatBool(d.T38)},
		{"fax_enable_t38_request", strconv.FormatBool(d.T38 && d.T38Request && outside)},
		{"fax_use_ecm", strconv.FormatBool(d.ECM)},
		{"fax_disable_v17", strconv.FormatBool(!d.V17)},
	}
	names := make([]string, 0, len(d.Vars))
	for k := range d.Vars {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		out = append(out, [2]string{k, d.Vars[k]})
	}
	return out
}

// Summary is a short description for the leg, e.g.
// "t38 off (rule 4), ecm on, v17 on".
func (d Decision) Summary() string {
	var parts []string
	for _, r := range d.Reasons {
		p := r.Setting + " " + r.Value
		switch {
		case r.RuleID != 0:
			p += fmt.Sprintf(" (rule %d)", r.RuleID)
		case r.Source != "default":
			p += " (" + r.Source + ")"
		}
		parts = append(parts, p)
	}
	s := strings.Join(parts, ", ")
	if len(s) > 250 {
		s = s[:250]
	}
	return s
}

// RuleIDList is the decision's rules, comma-separated, for the leg.
func (d Decision) RuleIDList() string {
	ids := make([]string, len(d.RuleIDs))
	for i, id := range d.RuleIDs {
		ids[i] = strconv.Itoa(int(id))
	}
	return strings.Join(ids, ",")
}

// Normalize reduces a number to what rules compare: E.164, read as the
// tenant's country writes numbers (0 is the provider's).
func Normalize(db *gorm.DB, tenantID uint, n string) string {
	return models.TenantCountry(db, tenantID).Number(n)
}

// defaults: FAX_T38=off keeps faxes on audio, "accept" takes T.38 but
// never asks for it; anything else uses T.38 where it's offered or asked.
func defaults() Decision {
	d := Decision{T38: true, T38Request: true, ECM: true, V17: true}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("FAX_T38"))) {
	case "off":
		d.T38, d.T38Request = false, false
	case "accept":
		d.T38Request = false
	}
	return d
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

// rules loads the rules that could apply to a call.
func rules(db *gorm.DB, tenantID uint, src, dst, callType string, now time.Time) []models.FaxPolicyRule {
	var all []models.FaxPolicyRule
	db.Where("enabled = ? AND (tenant_id = ? OR tenant_id IS NULL)", true, tenantID).
		Where("(expires_at IS NULL OR expires_at > ?)", now).
		Where("applies_to IN ?", []string{models.FaxAppliesBoth, callType}).
		Where("(src IN ? OR dst IN ?)", []string{src, dst}, []string{src, dst}).
		Find(&all)
	var out []models.FaxPolicyRule
	for _, r := range all {
		if matches(r, src, dst) {
			out = append(out, r)
		}
	}
	sortRules(out)
	return out
}

// matches says whether a rule's numbers fit the call. A learned dst rule
// is about a remote fax, so it also matches that number as the caller.
func matches(r models.FaxPolicyRule, src, dst string) bool {
	switch r.Scope {
	case models.FaxScopePair:
		return r.Src == src && r.Dst == dst
	case models.FaxScopeDst:
		return r.Dst == dst || r.Origin == models.FaxOriginAuto && r.Dst == src
	case models.FaxScopeSrc:
		return r.Src == src
	}
	return false
}

func scopeRank(s string) int {
	switch s {
	case models.FaxScopePair:
		return 0
	case models.FaxScopeDst:
		return 1
	}
	return 2
}

func restrictive(effect string) bool {
	return strings.HasSuffix(effect, "_off")
}

// sortRules orders rules by precedence: the more specific scope, then a
// manual rule over a learned one, then the tenant's over a system rule,
// then restrictive (off) over permissive, then the oldest.
func sortRules(rs []models.FaxPolicyRule) {
	sort.SliceStable(rs, func(i, j int) bool {
		a, b := rs[i], rs[j]
		if x, y := scopeRank(a.Scope), scopeRank(b.Scope); x != y {
			return x < y
		}
		if x, y := a.Origin == models.FaxOriginManual, b.Origin == models.FaxOriginManual; x != y {
			return x
		}
		if x, y := a.TenantID != nil, b.TenantID != nil; x != y {
			return x
		}
		if x, y := restrictive(a.Effect), restrictive(b.Effect); x != y {
			return x
		}
		return a.ID < b.ID
	})
}

// setting is the attribute an effect decides: t38, ecm, v17, or the
// variable's name.
func setting(r models.FaxPolicyRule) string {
	if r.Effect == models.FaxEffectSetVar {
		return r.Var
	}
	return strings.SplitN(r.Effect, "_", 2)[0]
}

func describe(r models.FaxPolicyRule) string {
	who := "system"
	if r.TenantID != nil {
		who = r.Origin
	}
	switch r.Scope {
	case models.FaxScopePair:
		return fmt.Sprintf("%s rule for %s → %s", who, r.Src, r.Dst)
	case models.FaxScopeDst:
		return fmt.Sprintf("%s rule for %s", who, r.Dst)
	}
	return fmt.Sprintf("%s rule for calls from %s", who, r.Src)
}

// Resolve decides how a call from src to dst negotiates.
func Resolve(db *gorm.DB, tenantID uint, src, dst, callType string, now time.Time) Decision {
	country := models.TenantCountry(db, tenantID)
	src, dst = country.Number(src), country.Number(dst)
	d := defaults()
	decided := map[string]Reason{}
	for _, r := range rules(db, tenantID, src, dst, callType, now) {
		key := setting(r)
		if key == "" {
			continue
		}
		if _, done := decided[key]; done {
			continue
		}
		reason := Reason{Setting: key, Source: "rule", RuleID: r.ID, Detail: describe(r)}
		switch r.Effect {
		case models.FaxEffectT38Off, models.FaxEffectT38On:
			d.T38 = r.Effect == models.FaxEffectT38On
			if d.T38 {
				d.T38Request = true
			}
			reason.Value = onOff(d.T38)
		case models.FaxEffectECMOff, models.FaxEffectECMOn:
			d.ECM = r.Effect == models.FaxEffectECMOn
			reason.Value = onOff(d.ECM)
		case models.FaxEffectV17Off, models.FaxEffectV17On:
			d.V17 = r.Effect == models.FaxEffectV17On
			reason.Value = onOff(d.V17)
		case models.FaxEffectSetVar:
			if ValidateVar(r.Var, r.Value) != nil {
				continue
			}
			if d.Vars == nil {
				d.Vars = map[string]string{}
			}
			d.Vars[r.Var] = r.Value
			reason.Value = r.Value
		default:
			continue
		}
		decided[key] = reason
		d.RuleIDs = append(d.RuleIDs, r.ID)
	}

	// Probing: no rule decides T.38, and the last call between these
	// numbers failed recently, so try the other setting.
	if _, ruled := decided["t38"]; !ruled && os.Getenv("FAX_T38") != "off" {
		var ps models.FaxPairState
		if db.Where("tenant_id = ? AND src = ? AND dst = ? AND call_type = ?", tenantID, src, dst, callType).
			First(&ps).Error == nil && ps.LastFailed && now.Sub(ps.UpdatedAt) < ProbeWindow {
			d.T38 = !ps.LastUsedT38
			d.T38Request = d.T38
			decided["t38"] = Reason{Setting: "t38", Value: onOff(d.T38), Source: "probe",
				Detail: fmt.Sprintf("the last call %s T.38 failed", map[bool]string{true: "with", false: "without"}[ps.LastUsedT38])}
		}
	}

	d.Reasons = d.Reasons[:0]
	for _, key := range []string{"t38", "ecm", "v17"} {
		r, ok := decided[key]
		if !ok {
			v := map[string]bool{"t38": d.T38, "ecm": d.ECM, "v17": d.V17}[key]
			r = Reason{Setting: key, Value: onOff(v), Source: "default"}
		}
		d.Reasons = append(d.Reasons, r)
		delete(decided, key)
	}
	var vars []string
	for k := range decided {
		vars = append(vars, k)
	}
	sort.Strings(vars)
	for _, k := range vars {
		d.Reasons = append(d.Reasons, decided[k])
	}
	return d
}

// envInt reads a non-negative count from the environment.
func envInt(name string, def int) int {
	if v, err := strconv.Atoi(strings.TrimSpace(os.Getenv(name))); err == nil && v >= 0 {
		return v
	}
	return def
}

// Escalate makes a retry of a job safer, from what its earlier attempts
// (transmission legs, oldest first) went through:
//   - once an attempt renegotiated or had T.38 refused, T.38 stays off for
//     the rest of the job;
//   - after FAX_RETRY_V17_OFF_AFTER failed attempts (default 2) V.17 is
//     off, and after FAX_RETRY_ECM_OFF_AFTER (default 0, never) ECM is.
func Escalate(d *Decision, prior []models.FaxAttempt) {
	if len(prior) == 0 {
		return
	}
	set := func(key, detail string, apply func()) {
		apply()
		for i := range d.Reasons {
			if d.Reasons[i].Setting == key {
				d.Reasons[i] = Reason{Setting: key, Value: "off", Source: "retry", Detail: detail}
				return
			}
		}
		d.Reasons = append(d.Reasons, Reason{Setting: key, Value: "off", Source: "retry", Detail: detail})
	}
	if d.T38 {
		for _, p := range prior {
			reached := p.Negotiations > 0 || p.TransferredPages > 0 || p.T38Status != ""
			refused := p.T38Requested && reached && !strings.EqualFold(p.T38Status, "negotiated")
			if p.Negotiations > 1 || refused {
				why := fmt.Sprintf("attempt %d renegotiated", p.Attempt)
				if p.Negotiations <= 1 {
					why = fmt.Sprintf("attempt %d had T.38 refused", p.Attempt)
				}
				set("t38", why, func() { d.T38, d.T38Request = false, false })
				break
			}
		}
	}
	failed := 0
	for _, p := range prior {
		if p.Outcome != models.FaxOutcomeSuccess {
			failed++
		}
	}
	if n := envInt("FAX_RETRY_V17_OFF_AFTER", 2); n > 0 && failed >= n && d.V17 {
		set("v17", fmt.Sprintf("%d attempts failed", failed), func() { d.V17 = false })
	}
	if n := envInt("FAX_RETRY_ECM_OFF_AFTER", 0); n > 0 && failed >= n && d.ECM {
		set("ecm", fmt.Sprintf("%d attempts failed", failed), func() { d.ECM = false })
	}
}

var varNameRE = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// reservedVars carry the PBX's own wiring and can't be overridden.
var reservedVars = map[string]bool{
	"origination_uuid": true,
	"callsign_app":     true,
	"fax_attempt_id":   true,
	"domain_name":      true,
}

// ValidateVar checks a set_var rule's variable and value.
func ValidateVar(name, value string) error {
	if !varNameRE.MatchString(name) {
		return fmt.Errorf("variable names use lower-case letters, digits and _")
	}
	if reservedVars[name] {
		return fmt.Errorf("%s can't be overridden", name)
	}
	if strings.ContainsAny(value, ",'\"{}[]^\\\r\n") || len(value) > 255 {
		return fmt.Errorf("the value can't contain quotes, brackets, commas or line breaks")
	}
	return nil
}
