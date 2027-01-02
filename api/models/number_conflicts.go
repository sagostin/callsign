package models

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"gorm.io/gorm"
)

// Number kinds: the things a tenant can dial in its dialplan context. The
// strings match the "type" values the existing /check-dial-code endpoint
// and the UI already use.
const (
	NumberKindExtension      = "extension"
	NumberKindRingGroup      = "ring_group"
	NumberKindQueue          = "queue"
	NumberKindIVR            = "ivr"
	NumberKindConference     = "conference"
	NumberKindTimeCondition  = "time_condition"
	NumberKindCallFlow       = "call_flow"
	NumberKindPageGroup      = "page_group"
	NumberKindBridge         = "bridge"
	NumberKindSpeedDialGroup = "speed_dial_group"
	NumberKindFeatureCode    = "feature_code"
)

var numberKindLabels = map[string]string{
	NumberKindExtension:      "Extension",
	NumberKindRingGroup:      "Ring group",
	NumberKindQueue:          "Queue",
	NumberKindIVR:            "IVR menu",
	NumberKindConference:     "Conference",
	NumberKindTimeCondition:  "Time condition",
	NumberKindCallFlow:       "Call flow",
	NumberKindPageGroup:      "Page group",
	NumberKindBridge:         "Bridge",
	NumberKindSpeedDialGroup: "Speed dial group",
	NumberKindFeatureCode:    "Feature code",
}

// NumberCandidate is a number (or set of numbers / a pattern) about to be
// saved. Kind and ID name the record being saved so it is not reported as
// clashing with itself; ID 0 means a new record.
//
// What the candidate dials:
//   - every entry of Numbers, literally;
//   - Code literally, when Regex is empty;
//   - every string Regex matches, when Regex is set. Code is then only used
//     as a hint for sampling (see FindNumberConflicts), since the dialplan
//     routes a regex code by its regex alone (DialplanExpression).
type NumberCandidate struct {
	Kind    string
	ID      uint
	Numbers []string
	Code    string
	Regex   string
	// SpeedDialPrefix pairs a speed dial list with the speed dial code that
	// serves it (the list's prefix = the code): those two don't clash.
	SpeedDialPrefix string
}

// NumberConflict is an existing tenant number that the candidate collides with.
type NumberConflict struct {
	Kind    string `json:"kind"`
	ID      uint   `json:"id"`
	Name    string `json:"name"`
	Number  string `json:"number"`            // a dialled string both would answer
	Pattern string `json:"pattern,omitempty"` // the existing code's regex, if any
	Reason  string `json:"reason"`
}

// LiteralCandidate is a candidate for records dialled by plain numbers.
func LiteralCandidate(kind string, id uint, numbers ...string) NumberCandidate {
	return NumberCandidate{Kind: kind, ID: id, Numbers: numbers}
}

// FeatureCodeCandidate is the candidate for a feature code: its code (or
// regex) plus its optional extension alias.
func FeatureCodeCandidate(fc *FeatureCode) NumberCandidate {
	return NumberCandidate{
		Kind:    NumberKindFeatureCode,
		ID:      fc.ID,
		Numbers: []string{fc.Extension},
		Code:    fc.Code,
		Regex:   fc.CodeRegex,

		SpeedDialPrefix: speedDialCodePrefix(fc.Function, fc.Code),
	}
}

func speedDialCodePrefix(function, code string) string {
	if function == FnSpeedDial {
		return code
	}
	return ""
}

// SpeedDialCandidate is the candidate for a speed dial list.
func SpeedDialCandidate(id uint, prefix string, entries SpeedDialEntries) NumberCandidate {
	c := LiteralCandidate(NumberKindSpeedDialGroup, id, SpeedDialNumbers(prefix, entries)...)
	c.SpeedDialPrefix = prefix
	return c
}

// SpeedDialNumbers lists what a speed dial group answers: prefix + slot.
func SpeedDialNumbers(prefix string, entries SpeedDialEntries) []string {
	if prefix == "" {
		return nil
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, prefix+strconv.Itoa(e.Slot))
	}
	return out
}

// numberOwner is an existing record's dialable numbers, normalised.
type numberOwner struct {
	kind     string
	id       uint
	name     string
	literals []string
	code     string
	regex    *regexp.Regexp

	speedDialPrefix string // see NumberCandidate.SpeedDialPrefix
}

func (o numberOwner) label() string {
	l := numberKindLabels[o.kind]
	if o.kind == NumberKindExtension {
		return l + " " + o.name
	}
	if o.kind == NumberKindFeatureCode && o.code != "" {
		return fmt.Sprintf("%s %s (%s)", l, o.code, o.name)
	}
	return fmt.Sprintf("%s %q", l, o.name)
}

// FindNumberConflicts lists the tenant's existing numbers that cand would
// collide with. Only enabled, non-deleted rows of the same tenant count.
// Feature codes with a NULL tenant_id are not considered: every tenant gets
// its own copy of the default codes (ProvisionFeatureCodes) and the dialplan
// and GetFeatureCode only ever load tenant_id = <tenant> rows.
//
// Rules:
//   - literal vs literal: equal strings collide;
//   - an existing regex code vs a candidate literal: the regex matches it;
//   - a candidate regex vs an existing literal: the regex matches it;
//   - regex vs regex: true intersection of two regexes is not attempted.
//     Instead both are run against a sample of dialled strings: each side's
//     regexp literal prefix (regexp.LiteralPrefix, e.g. "*57" for
//     ^\*57(\d{2})$) and its Code, each followed by 0-3 digits. If any sample
//     matches both, they collide and that sample is reported. This catches
//     the shapes codes take in practice (*57NN vs *5NNN, *0N vs *0N) but can
//     miss overlaps that need 4+ digits after the prefix or non-digit text.
func FindNumberConflicts(db *gorm.DB, tenantID uint, cand NumberCandidate) ([]NumberConflict, error) {
	var candRe *regexp.Regexp
	if cand.Regex != "" {
		re, err := regexp.Compile(cand.Regex)
		if err != nil {
			return nil, fmt.Errorf("invalid pattern: %w", err)
		}
		candRe = re
	}
	literals := candidateLiterals(cand)
	if len(literals) == 0 && candRe == nil {
		return nil, nil
	}

	owners, err := loadNumberOwners(db, tenantID)
	if err != nil {
		return nil, err
	}

	var out []NumberConflict
	for _, o := range owners {
		if o.kind == cand.Kind && o.id == cand.ID && cand.ID != 0 {
			continue
		}
		if o.speedDialPrefix != "" && o.speedDialPrefix == cand.SpeedDialPrefix && o.kind != cand.Kind {
			continue // the speed dial code serves this list's slots
		}
		if c, ok := conflictWith(o, literals, cand, candRe); ok {
			out = append(out, c)
		}
	}
	return out, nil
}

func candidateLiterals(cand NumberCandidate) []string {
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, n := range cand.Numbers {
		add(n)
	}
	if cand.Regex == "" {
		add(cand.Code)
	}
	return out
}

// conflictWith reports the first way cand collides with owner o.
func conflictWith(o numberOwner, literals []string, cand NumberCandidate, candRe *regexp.Regexp) (NumberConflict, bool) {
	c := NumberConflict{Kind: o.kind, ID: o.id, Name: o.name}
	if o.regex != nil {
		c.Pattern = o.regex.String()
	}

	for _, n := range literals {
		for _, m := range o.literals {
			if n == m {
				c.Number = n
				c.Reason = fmt.Sprintf("%s already uses %s", o.label(), n)
				return c, true
			}
		}
		if o.regex != nil && o.regex.MatchString(n) {
			c.Number = n
			c.Reason = fmt.Sprintf("%s pattern %s already matches %s", o.label(), o.regex.String(), n)
			return c, true
		}
	}

	if candRe == nil {
		return c, false
	}
	for _, m := range o.literals {
		if candRe.MatchString(m) {
			c.Number = m
			c.Reason = fmt.Sprintf("Pattern %s also matches %s's number %s", candRe.String(), o.label(), m)
			return c, true
		}
	}
	if o.regex != nil {
		if s, ok := regexOverlap(candRe, cand.Code, o.regex, o.code); ok {
			c.Number = s
			c.Reason = fmt.Sprintf("Pattern %s overlaps %s pattern %s: both match %s", candRe.String(), o.label(), o.regex.String(), s)
			return c, true
		}
	}
	return c, false
}

// regexOverlap looks for a dialled string both patterns match, by sampling
// (see FindNumberConflicts).
func regexOverlap(a *regexp.Regexp, aCode string, b *regexp.Regexp, bCode string) (string, bool) {
	ap, _ := a.LiteralPrefix()
	bp, _ := b.LiteralPrefix()
	seen := map[string]bool{}
	for _, prefix := range []string{ap, aCode, bp, bCode} {
		if seen[prefix] {
			continue
		}
		seen[prefix] = true
		if s, ok := sampleDigits(prefix, 3, func(s string) bool {
			return a.MatchString(s) && b.MatchString(s)
		}); ok {
			return s, true
		}
	}
	return "", false
}

// sampleDigits tries prefix followed by every digit string of length 0..max,
// shortest first, and returns the first that satisfies match.
func sampleDigits(prefix string, max int, match func(string) bool) (string, bool) {
	level := []string{prefix}
	for depth := 0; depth <= max; depth++ {
		for _, s := range level {
			if match(s) {
				return s, true
			}
		}
		if depth == max {
			break
		}
		next := make([]string, 0, len(level)*10)
		for _, s := range level {
			for d := byte('0'); d <= '9'; d++ {
				next = append(next, s+string(d))
			}
		}
		level = next
	}
	return "", false
}

func nonEmpty(ss ...string) []string {
	var out []string
	for _, s := range ss {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// ExtensionNumberCheck reads the tenant's numbers once and returns a check
// that says why a new extension can't have a number, or "": for many at once.
func ExtensionNumberCheck(db *gorm.DB, tenantID uint) (func(number string) string, error) {
	owners, err := loadNumberOwners(db, tenantID)
	if err != nil {
		return nil, err
	}
	return func(number string) string {
		cand := LiteralCandidate(NumberKindExtension, 0, number)
		for _, o := range owners {
			if c, ok := conflictWith(o, cand.Numbers, cand, nil); ok {
				return c.Reason
			}
		}
		return ""
	}, nil
}

// loadNumberOwners reads every enabled dialable record of the tenant.
func loadNumberOwners(db *gorm.DB, tenantID uint) ([]numberOwner, error) {
	var owners []numberOwner
	scope := func() *gorm.DB { return db.Where("tenant_id = ? AND enabled = ?", tenantID, true) }

	var exts []Extension
	if err := scope().Select("id", "extension", "number_alias").Find(&exts).Error; err != nil {
		return nil, err
	}
	for _, e := range exts {
		owners = append(owners, numberOwner{kind: NumberKindExtension, id: e.ID, name: e.Extension, literals: nonEmpty(e.Extension, e.NumberAlias)})
	}

	type named struct {
		ID        uint
		Name      string
		Extension string
	}
	simple := []struct {
		kind  string
		model interface{}
	}{
		{NumberKindRingGroup, &RingGroup{}},
		{NumberKindQueue, &Queue{}},
		{NumberKindIVR, &IVRMenu{}},
		{NumberKindConference, &Conference{}},
		{NumberKindTimeCondition, &TimeCondition{}},
		{NumberKindPageGroup, &PageGroup{}},
		{NumberKindBridge, &Bridge{}},
	}
	for _, s := range simple {
		var rows []named
		if err := scope().Model(s.model).Select("id", "name", "extension").Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, r := range rows {
			if lits := nonEmpty(r.Extension); len(lits) > 0 {
				owners = append(owners, numberOwner{kind: s.kind, id: r.ID, name: r.Name, literals: lits})
			}
		}
	}

	var flows []CallFlow
	if err := scope().Select("id", "name", "extension", "feature_code").Find(&flows).Error; err != nil {
		return nil, err
	}
	for _, f := range flows {
		if lits := nonEmpty(f.Extension, f.FeatureCode); len(lits) > 0 {
			owners = append(owners, numberOwner{kind: NumberKindCallFlow, id: f.ID, name: f.Name, literals: lits})
		}
	}

	var groups []SpeedDialGroup
	if err := scope().Select("id", "name", "prefix", "entries").Find(&groups).Error; err != nil {
		return nil, err
	}
	for _, g := range groups {
		if lits := SpeedDialNumbers(g.Prefix, g.Entries); len(lits) > 0 {
			owners = append(owners, numberOwner{kind: NumberKindSpeedDialGroup, id: g.ID, name: g.Name, literals: lits,
				speedDialPrefix: g.Prefix})
		}
	}

	var codes []FeatureCode
	if err := scope().Select("id", "name", "code", "code_regex", "extension", "function").Find(&codes).Error; err != nil {
		return nil, err
	}
	for _, fc := range codes {
		o := numberOwner{kind: NumberKindFeatureCode, id: fc.ID, name: fc.Name, code: fc.Code,
			speedDialPrefix: speedDialCodePrefix(fc.Function, fc.Code)}
		if fc.CodeRegex != "" {
			re, err := regexp.Compile(fc.CodeRegex)
			if err != nil {
				continue // Validate rejects these; a bad stored row never routes
			}
			o.regex = re
			o.literals = nonEmpty(fc.Extension)
		} else {
			o.literals = nonEmpty(fc.Code, fc.Extension)
		}
		owners = append(owners, o)
	}
	return owners, nil
}

// NumberModels lists the tables FindNumberConflicts reads, for tests that
// migrate only what they need.
func NumberModels() []interface{} {
	return []interface{}{&Extension{}, &RingGroup{}, &Queue{}, &IVRMenu{}, &Conference{},
		&TimeCondition{}, &CallFlow{}, &PageGroup{}, &Bridge{}, &SpeedDialGroup{}, &FeatureCode{}}
}
