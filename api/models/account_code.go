package models

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
)

// AccountCode is a code a caller enters to use a routing rule that needs
// one (DefaultOutboundRoute.NeedsCode). It says who or what the call is for:
// its account code goes on the call record.
type AccountCode struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	TenantID  uint      `json:"tenant_id" gorm:"index;not null"`

	Name string `json:"name" gorm:"size:80;not null"`
	// Sealed is the digits, encrypted with the server's key (SealSecret).
	// They are never shown again.
	Sealed string `json:"-" gorm:"column:code_sealed;type:text;not null"`
	// Account goes on the call record, or Name when it's empty.
	Account string `json:"account_code" gorm:"column:account;size:40"`
	// Tags are what the code opens: rules that ask for one of them. A rule
	// that asks for none takes any code.
	Tags      []string   `json:"tags" gorm:"serializer:json;type:text"`
	Enabled   bool       `json:"enabled"`
	ExpiresAt *time.Time `json:"expires_at"`

	Uses       int64      `json:"uses" gorm:"default:0"`
	LastUsedAt *time.Time `json:"last_used_at"`

	// Outside marks a code the tenant's own system took (AccountCodeCheck).
	// It isn't stored, and has no ID.
	Outside bool `json:"-" gorm:"-"`
}

const (
	// CodePassVar is the channel's pass for a rule that needs a code
	// (CodePass), and CodeAskedVar says the caller was answered to ask for
	// one, so the call's answer isn't the far end's.
	CodePassVar  = "callsign_code_pass"
	CodeAskedVar = "callsign_code_asked"

	minCodeLen      = 4
	MaxCodeLen      = 16
	MaxAccountCodes = 2000
)

var (
	codeRE    = regexp.MustCompile(fmt.Sprintf(`^[0-9]{%d,%d}$`, minCodeLen, MaxCodeLen))
	accountRE = regexp.MustCompile(`^[\p{L}\p{N} ._/#-]{0,40}$`)

	// ErrNeedsCode is an ErrNumberBarred: the call can go out once the
	// caller enters a code. The pick has the route it would take.
	ErrNeedsCode = fmt.Errorf("a routing rule needs a code: %w", ErrNumberBarred)
	// ErrNoCodes is an ErrNumberBarred: a rule needs a code, and the tenant
	// has none that opens it.
	ErrNoCodes = fmt.Errorf("a routing rule needs a code and there are none for it: %w", ErrNumberBarred)

	ErrCodeInUse = errors.New("another code has the same digits")
)

// Clean checks and tidies a code's settings (not its digits).
func (c *AccountCode) Clean() error {
	c.Name, c.Account = strings.TrimSpace(c.Name), strings.TrimSpace(c.Account)
	if c.Name == "" || len([]rune(c.Name)) > 80 {
		return errors.New("give the code a name of up to 80 characters")
	}
	if !accountRE.MatchString(c.Account) {
		return errors.New("the account code can have up to 40 letters, digits, spaces and . _ / # -")
	}
	tags, err := NormalizeTags(c.Tags)
	c.Tags = tags
	return err
}

// SetDigits stores the digits, if no other code of the tenant has them.
func (c *AccountCode) SetDigits(db *gorm.DB, digits string) error {
	if !codeRE.MatchString(digits) {
		return fmt.Errorf("a code is %d to %d digits", minCodeLen, MaxCodeLen)
	}
	var all []AccountCode
	if err := db.Select("id", "code_sealed").Where("tenant_id = ? AND id <> ?", c.TenantID, c.ID).Find(&all).Error; err != nil {
		return fmt.Errorf("load account codes: %w", err)
	}
	for i := range all {
		if all[i].is(digits) {
			return ErrCodeInUse
		}
	}
	c.Sealed = SealSecret(digits)
	return nil
}

func (c *AccountCode) is(digits string) bool {
	return digits != "" && subtle.ConstantTimeCompare([]byte(OpenSecret(c.Sealed)), []byte(digits)) == 1
}

// OnRecord is what calls made with the code are recorded under.
func (c *AccountCode) OnRecord() string {
	if c.Account != "" {
		return c.Account
	}
	return c.Name
}

// Usable reports whether the code is on and hasn't expired.
func (c *AccountCode) Usable(now time.Time) bool {
	return c.Enabled && (c.ExpiresAt == nil || c.ExpiresAt.After(now))
}

func usableCodes(db *gorm.DB, tenantID uint) *gorm.DB {
	return db.Where("tenant_id = ? AND enabled = ? AND (expires_at IS NULL OR expires_at > ?)", tenantID, true, time.Now())
}

// codeTags are what a rule asks of a code: one of each list's tags. An
// empty list takes any code. None means no code is needed.
func (rule *RoutingRule) codeTags(call RouteCall) (need [][]string) {
	// A tenant's rule asks those it isn't open to by tag. The provider's
	// tags are only for codes: a tenant tags its own extensions, and can't
	// lift the provider's restriction that way.
	if r := &rule.Route; r.NeedsCode && (r.TenantID == nil || len(r.Tags) == 0 || !hasAnyTag(call.Tags, r.Tags)) {
		need = append(need, r.Tags)
	}
	if rule.Via != nil && rule.Via.NeedsCode {
		need = append(need, rule.Via.Tags)
	}
	return need
}

// Opens reports whether the code has one tag of each list.
func (c *AccountCode) Opens(need [][]string) bool {
	for _, tags := range need {
		if len(tags) > 0 && !hasAnyTag(c.Tags, tags) {
			return false
		}
	}
	return true
}

// checkCode is the last question about a call that may otherwise go out:
// nil when it needs no code, or has one. Which codes the tenant's own
// system would take (AccountCodeCheck) isn't known until it's asked.
func checkCode(db *gorm.DB, tenantID uint, need [][]string, call RouteCall) error {
	if len(need) == 0 {
		return nil
	}
	var codes []AccountCode
	if err := usableCodes(db, tenantID).Select("id", "tags").Find(&codes).Error; err != nil {
		return ErrNoCodes
	}
	if call.Code != nil && call.Code.Outside && call.Code.Opens(need) {
		return nil
	}
	any := false
	for i := range codes {
		if !codes[i].Opens(need) {
			continue
		}
		if any = true; call.Code != nil && !call.Code.Outside && codes[i].ID == call.Code.ID {
			return nil
		}
	}
	if outside, _ := ActiveCodeCheck(db, tenantID); !any && outside == nil {
		return ErrNoCodes
	}
	return ErrNeedsCode
}

// FindAccountCode is the tenant's usable code with these digits, if it
// opens what's needed. listed says the digits are on the tenant's list,
// even for a code that's off, expired or for something else.
func FindAccountCode(db *gorm.DB, tenantID uint, digits string, need [][]string) (code *AccountCode, listed bool, err error) {
	var codes []AccountCode
	if err := db.Where("tenant_id = ?", tenantID).Order("id").Find(&codes).Error; err != nil {
		return nil, false, fmt.Errorf("load account codes: %w", err)
	}
	for i := range codes {
		if codes[i].is(digits) {
			if codes[i].Usable(time.Now()) && codes[i].Opens(need) {
				return &codes[i], true, nil
			}
			return nil, true, nil
		}
	}
	return nil, false, nil
}

// CountAccountCode notes that a call went out with the code.
func CountAccountCode(db *gorm.DB, id uint) {
	db.Model(&AccountCode{}).Where("id = ?", id).
		UpdateColumns(map[string]interface{}{"uses": gorm.Expr("uses + 1"), "last_used_at": time.Now()})
}

// passKey signs passes. A pass is used the moment it's made, so the key
// needn't outlive the process.
var passKey = func() []byte {
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		panic(err)
	}
	return k
}()

func passSum(callUUID, number, code string) string {
	m := hmac.New(sha256.New, passKey)
	fmt.Fprintf(m, "%s|%s|%s", callUUID, number, code)
	return hex.EncodeToString(m.Sum(nil))
}

// outsidePass starts the pass of a code the tenant's own system took. It
// has no ID, so the pass carries its tags.
const outsidePass = "x"

// CodePass lets one call to one number use rules the code opens. It's
// signed: a dial plan can set channel variables, but can't make one.
func CodePass(callUUID, number string, c *AccountCode) string {
	code := strconv.FormatUint(uint64(c.ID), 10)
	if c.Outside {
		code = outsidePass + hex.EncodeToString([]byte(JoinTags(c.Tags)))
	}
	return code + "." + passSum(callUUID, number, code)
}

// CodeOfPass is the code a pass is for: its ID, or the tags of one from
// outside. nil when the pass isn't for this call.
func CodeOfPass(pass, callUUID, number string) *AccountCode {
	code, sum, ok := strings.Cut(pass, ".")
	if !ok || callUUID == "" || !hmac.Equal([]byte(sum), []byte(passSum(callUUID, number, code))) {
		return nil
	}
	if tags, outside := strings.CutPrefix(code, outsidePass); outside {
		b, err := hex.DecodeString(tags)
		if err != nil {
			return nil
		}
		return &AccountCode{Outside: true, Tags: SplitTags(string(b))}
	}
	id, err := strconv.ParseUint(code, 10, 32)
	if err != nil || id == 0 {
		return nil
	}
	return &AccountCode{ID: uint(id)}
}

// MayAskForCode reports whether there's someone on the call to enter a
// code: a person who dialled it. Not a ring group's outside member, nor
// someone calling in who is sent back out.
func MayAskForCode(channel, byPerson string, inbound bool) bool {
	return !inbound && (byPerson == "true" || !strings.HasPrefix(channel, "loopback/"))
}
