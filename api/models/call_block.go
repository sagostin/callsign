package models

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// CallBlock is one of a tenant's call block rules: a number, or a group of
// numbers, that may not call in, may not be called, or both.
type CallBlock struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	// Tenant association
	TenantID uint   `json:"tenant_id" gorm:"index;not null"`
	Tenant   Tenant `json:"-" gorm:"foreignKey:TenantID"`

	// Block configuration
	Direction string `json:"direction" gorm:"size:10;not null;default:'inbound'"`
	Number    string `json:"number" gorm:"not null"`            // E.164; a regular expression for regex; empty for anonymous
	MatchType string `json:"match_type" gorm:"default:'exact'"` // exact, prefix, regex, anonymous
	Action    string `json:"action" gorm:"default:'reject'"`    // reject, busy, hangup

	// Status
	Enabled bool   `json:"enabled" gorm:"default:true"`
	Notes   string `json:"notes"`

	// Calls it has stopped, counted from their call records.
	Hits      int64      `json:"hits" gorm:"not null;default:0"`
	LastHitAt *time.Time `json:"last_hit_at"`

	// Associated auto-generated dialplan
	DialplanUUID *uuid.UUID `json:"dialplan_uuid" gorm:"type:uuid"`

	// Provider marks a ProviderBlock's rule.
	Provider bool `json:"-" gorm:"-"`
}

// Which calls a rule stops.
const (
	BlockInbound  = "inbound"  // calls from the number
	BlockOutbound = "outbound" // calls to the number
	BlockBoth     = "both"
)

// How a rule's number is matched.
const (
	BlockExact     = "exact"
	BlockPrefix    = "prefix"
	BlockRegex     = "regex"
	BlockAnonymous = "anonymous" // callers who hide their number
)

// CallBlockVar is the channel variable naming the rule that stopped a call.
const CallBlockVar = "callsign_call_block"

// BeforeCreate generates UUID
func (cb *CallBlock) BeforeCreate(tx *gorm.DB) error {
	cb.UUID = uuid.New()
	return nil
}

var numberPunctuation = regexp.MustCompile(`[\s().\-/]`)

// Clean checks a rule and puts it in the form it is stored in: numbers in
// E.164, reading national formats as country dials them. A number ending
// in * is a prefix.
func (cb *CallBlock) Clean(country Country) error {
	if cb.Direction == "" {
		cb.Direction = BlockInbound
	}
	if cb.MatchType == "" {
		cb.MatchType = BlockExact
	}
	if cb.Action == "" {
		cb.Action = "reject"
	}
	switch cb.Direction {
	case BlockInbound, BlockOutbound, BlockBoth:
	default:
		return fmt.Errorf("unknown direction %q", cb.Direction)
	}
	switch cb.Action {
	case "reject", "busy", "hangup":
	default:
		return fmt.Errorf("unknown action %q", cb.Action)
	}

	cb.Number = strings.TrimSpace(cb.Number)
	switch cb.MatchType {
	case BlockAnonymous:
		if cb.Direction != BlockInbound {
			return errors.New("callers without a number can only be blocked on incoming calls")
		}
		cb.Number = ""
		return nil
	case BlockRegex:
		if cb.Number == "" {
			return errors.New("enter a pattern")
		}
		if _, err := regexp.Compile(cb.Number); err != nil {
			return errors.New("the pattern isn't a valid regular expression")
		}
		return nil
	case BlockExact, BlockPrefix:
	default:
		return fmt.Errorf("unknown match type %q", cb.MatchType)
	}

	n := numberPunctuation.ReplaceAllString(cb.Number, "")
	if strings.HasSuffix(n, "*") {
		cb.MatchType = BlockPrefix
		n = strings.TrimSuffix(n, "*")
	}
	digits := strings.TrimPrefix(n, "+")
	if digits == "" {
		return errors.New("enter a number")
	}
	if strings.Trim(digits, "0123456789") != "" {
		return fmt.Errorf("%q isn't a phone number", cb.Number)
	}
	if cb.MatchType == BlockPrefix {
		// 555 could be an area code or a country: ask.
		if !strings.HasPrefix(n, "+") {
			return errors.New("start with + and the country code, like +1555")
		}
		cb.Number = n
		return nil
	}
	cb.Number = country.ToE164(n)
	// Unwanted callers often show North American numbers that can't exist
	// (555-123-4567), which aren't translated.
	if country.CallingCode == "1" {
		switch {
		case len(cb.Number) == 10:
			cb.Number = "+1" + cb.Number
		case len(cb.Number) == 11 && cb.Number[0] == '1':
			cb.Number = "+" + cb.Number
		}
	}
	return nil
}

// Label names the rule in a call's journey.
func (cb *CallBlock) Label() string {
	what := cb.Number
	switch cb.MatchType {
	case BlockAnonymous:
		what = "callers without a number"
	case BlockPrefix:
		what = "numbers starting " + cb.Number
	case BlockRegex:
		what = "pattern " + cb.Number
	}
	if cb.Provider { // tenants see this, so not the notes
		return what + " (on the provider's list)"
	}
	if cb.Notes != "" {
		return what + " (" + cb.Notes + ")"
	}
	return what
}

// anonymousExpression matches the caller numbers carriers send, and
// FreeSWITCH fills in, for a caller who hides theirs.
const anonymousExpression = `^\+?(?i:anonymous|restricted|private|unavailable|unknown|withheld|0*)$`

// CallerExpression is the rule as a regular expression (PCRE, for the
// dialplan) for a caller's number, or "" if it can't be one. Carriers send
// E.164 with or without the +, the international prefix, or the country's
// national format, so it matches all of them.
func (cb *CallBlock) CallerExpression(country Country) string {
	digits := strings.TrimPrefix(strings.TrimSpace(cb.Number), "+")
	switch cb.MatchType {
	case BlockAnonymous:
		return anonymousExpression
	case BlockRegex:
		if _, err := regexp.Compile(cb.Number); err != nil || cb.Number == "" {
			return ""
		}
		return cb.Number
	}
	if digits == "" {
		return ""
	}
	end := "$"
	if cb.MatchType == BlockPrefix {
		end = ""
	}
	var alts []string
	for _, f := range callerForms(digits, end, country) {
		alts = append(alts, f.pcre())
	}
	return `^(?:` + strings.Join(alts, "|") + `)`
}

// callerForm is one way a carrier may send a number: what it looks like
// and, if set, whether it must or mustn't be a whole national number.
type callerForm struct {
	match    string
	national string
	not      bool
}

func (f callerForm) pcre() string {
	switch {
	case f.national == "":
		return f.match
	case f.not:
		return `(?!` + f.national + `)` + f.match
	}
	return `(?=` + f.national + `)` + f.match
}

// callerForms are the ways a number starting with digits (E.164, no +) may
// be sent. Without a + or the international prefix, digits can be read two
// ways: 443… is Maryland in ten digits and the UK in twelve. A whole
// national number is always taken as one.
func callerForms(digits, end string, country Country) []callerForm {
	national, trunk := callerNational(country)
	quoted := regexp.QuoteMeta(digits) + end
	forms := []callerForm{
		{match: `(?:\+|` + regexp.QuoteMeta(country.ExitCode) + `)` + quoted},
		{match: quoted, national: national, not: true},
	}
	if rest, ok := strings.CutPrefix(digits, country.CallingCode); ok {
		forms = append(forms, callerForm{match: trunk + regexp.QuoteMeta(rest) + end, national: national})
	}
	return forms
}

// callerNational is how a carrier writes a whole national number, and the
// digits it starts with that aren't part of the E.164 number.
func callerNational(country Country) (national, trunk string) {
	national = strings.TrimPrefix(country.National, "^")
	switch {
	case country.CallingCode == "1":
		national = `\d{10}$`
	default:
		if m := trunkOf.FindStringSubmatch(national); m != nil {
			trunk = m[1]
		}
	}
	return national, trunk
}

// CalledExpression is the rule as a regular expression for a dialled
// outside number, which is E.164 by the time it is checked.
func (cb *CallBlock) CalledExpression() string {
	digits := strings.TrimPrefix(strings.TrimSpace(cb.Number), "+")
	switch {
	case cb.MatchType == BlockAnonymous, cb.Number == "":
		return ""
	case cb.MatchType == BlockRegex:
		if _, err := regexp.Compile(cb.Number); err != nil {
			return ""
		}
		return cb.Number
	case cb.MatchType == BlockPrefix:
		return `^\+?` + regexp.QuoteMeta(digits)
	}
	return `^\+?` + regexp.QuoteMeta(digits) + `$`
}

// CallBlocks are the tenant's enabled rules for a direction (BlockInbound
// or BlockOutbound).
func CallBlocks(db *gorm.DB, tenantID uint, direction string) []CallBlock {
	var blocks []CallBlock
	if tenantID == 0 {
		return nil
	}
	db.Where("tenant_id = ? AND enabled = ? AND direction IN ?", tenantID, true, []string{direction, BlockBoth}).
		Order("id").Find(&blocks)
	return blocks
}

// OutsideNumberExpression matches numbers outside the PBX. Extensions,
// feature codes and emergency numbers are shorter, so no call block or
// call class can stop them.
const OutsideNumberExpression = `^\+?\d{7,}$`

// CallBlockedTo is the rule that stops calls to number (in E.164), if any:
// the provider's first, then the tenant's.
func CallBlockedTo(db *gorm.DB, tenantID uint, number string) *CallBlock {
	if !externalNumberRE.MatchString(number) {
		return nil
	}
	if b := ProviderBlockTo(db, number); b != nil {
		return b
	}
	return firstCalled(CallBlocks(db, tenantID, BlockOutbound), number)
}

// firstCalled is the first rule that stops calls to number.
func firstCalled(blocks []CallBlock, number string) *CallBlock {
	for i := range blocks {
		expr := blocks[i].CalledExpression()
		if expr == "" {
			continue
		}
		if re, err := regexp.Compile(expr); err == nil && re.MatchString(number) {
			return &blocks[i]
		}
	}
	return nil
}
