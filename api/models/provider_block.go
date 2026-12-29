package models

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
)

// ProviderBlock is a call block rule of the provider's, for every tenant's
// calls. It has its own table, so nothing a tenant does can reach it, and
// is looked up for each call rather than written into every dialplan: such
// lists get long.
type ProviderBlock struct {
	ID        uint       `json:"id" gorm:"primaryKey"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	Direction string     `json:"direction" gorm:"size:10;not null"`
	Number    string     `json:"number" gorm:"not null;index"`
	MatchType string     `json:"match_type" gorm:"size:10;not null;index"`
	Action    string     `json:"action" gorm:"size:10;not null"`
	Enabled   bool       `json:"enabled" gorm:"not null"`
	Notes     string     `json:"notes"` // for the provider; tenants don't see them
	Hits      int64      `json:"hits" gorm:"not null;default:0"`
	LastHitAt *time.Time `json:"last_hit_at"`
}

// Rule is it as a call block.
func (p *ProviderBlock) Rule() CallBlock {
	return CallBlock{ID: p.ID, Provider: true, Direction: p.Direction, Number: p.Number, MatchType: p.MatchType,
		Action: p.Action, Enabled: p.Enabled, Notes: p.Notes}
}

// Take puts a rule in, checked and in the form it is stored in. No tenant's
// country applies, so numbers need theirs.
func (p *ProviderBlock) Take(cb CallBlock) error {
	if cb.MatchType == "" || cb.MatchType == BlockExact || cb.MatchType == BlockPrefix {
		if n := numberPunctuation.ReplaceAllString(cb.Number, ""); n != "" && !strings.HasPrefix(n, "+") {
			return errors.New("start with + and the country code, like +14155550100")
		}
	}
	if err := cb.Clean(CountryByCode("")); err != nil {
		return err
	}
	p.Direction, p.Number, p.MatchType, p.Action, p.Enabled, p.Notes = cb.Direction, cb.Number, cb.MatchType, cb.Action, cb.Enabled, cb.Notes
	return nil
}

// providerBlocks are the enabled rules that could be for one of the
// numbers (E.164): those for exactly it, and all that aren't for one number.
func providerBlocks(db *gorm.DB, direction string, numbers []string) []CallBlock {
	var rows []ProviderBlock
	// Both sides of the OR can use an index; match_type <> 'exact' couldn't.
	db.Where("enabled = ? AND direction IN ? AND (match_type IN ? OR number IN ?)",
		true, []string{direction, BlockBoth}, []string{BlockPrefix, BlockRegex, BlockAnonymous}, numbers).Order("id").Find(&rows)
	blocks := make([]CallBlock, len(rows))
	for i := range rows {
		blocks[i] = rows[i].Rule()
	}
	return blocks
}

// ProviderBlockTo is the provider's rule that stops calls to number (in
// E.164), if any.
func ProviderBlockTo(db *gorm.DB, number string) *CallBlock {
	if !externalNumberRE.MatchString(number) {
		return nil
	}
	return firstCalled(providerBlocks(db, BlockOutbound, []string{"+" + strings.TrimPrefix(number, "+")}), number)
}

// ProviderBlockFrom is the provider's rule that stops calls from caller, as
// the carrier sent it, to a tenant in country, if any.
func ProviderBlockFrom(db *gorm.DB, country Country, caller string) *CallBlock {
	readings := callerReadings(caller, country)
	blocks := providerBlocks(db, BlockInbound, readings)
	for i := range blocks {
		if blocks[i].stopsCaller(caller, readings) {
			return &blocks[i]
		}
	}
	return nil
}

var anonymousRE = regexp.MustCompile(anonymousExpression)

func (cb *CallBlock) stopsCaller(caller string, readings []string) bool {
	switch cb.MatchType {
	case BlockAnonymous:
		return anonymousRE.MatchString(caller)
	case BlockRegex:
		re, err := regexp.Compile(cb.Number)
		return cb.Number != "" && err == nil && re.MatchString(caller)
	}
	for _, r := range readings {
		if r == cb.Number || cb.MatchType == BlockPrefix && strings.HasPrefix(r, cb.Number) {
			return true
		}
	}
	return false
}

// callerReadings are the numbers (E.164) a caller's number can be read as:
// callerForms the other way round.
func callerReadings(caller string, country Country) []string {
	if strings.HasPrefix(caller, "+") {
		return []string{caller}
	}
	if caller == "" {
		return nil
	}
	var out []string
	if rest, ok := strings.CutPrefix(caller, country.ExitCode); ok {
		out = append(out, "+"+rest)
	}
	national, trunk := callerNational(country)
	if !regexp.MustCompile(`^(?:` + national + `)`).MatchString(caller) {
		return append(out, "+"+caller)
	}
	if rest, ok := strings.CutPrefix(caller, trunk); ok {
		out = append(out, "+"+country.CallingCode+rest)
	}
	return out
}

// Ref names a rule in CallBlockVar: a tenant's by its id, the provider's
// with a p before it.
func (cb *CallBlock) Ref() string {
	if cb.Provider {
		return "p" + strconv.FormatUint(uint64(cb.ID), 10)
	}
	return strconv.FormatUint(uint64(cb.ID), 10)
}

func blockRef(ref string) (id uint, provider bool) {
	rest, provider := strings.CutPrefix(ref, "p")
	n, _ := strconv.ParseUint(rest, 10, 32)
	return uint(n), provider
}

// CallBlockByRef is the rule a Ref names, or nil if it's gone or another
// tenant's.
func CallBlockByRef(db *gorm.DB, tenantID uint, ref string) *CallBlock {
	id, provider := blockRef(ref)
	if id == 0 {
		return nil
	}
	if provider {
		var p ProviderBlock
		if db.Where("id = ?", id).First(&p).Error != nil {
			return nil
		}
		cb := p.Rule()
		return &cb
	}
	var cb CallBlock
	if db.Where("id = ? AND tenant_id = ?", id, tenantID).First(&cb).Error != nil {
		return nil
	}
	return &cb
}

// CountCallBlock adds a stopped call to the count of the rule ref names.
func CountCallBlock(db *gorm.DB, tenantID uint, ref string, at time.Time) {
	id, provider := blockRef(ref)
	if id == 0 {
		return
	}
	q := db.Model(&CallBlock{}).Where("id = ? AND tenant_id = ?", id, tenantID)
	if provider {
		q = db.Model(&ProviderBlock{}).Where("id = ?", id)
	}
	q.UpdateColumns(map[string]interface{}{"hits": gorm.Expr("hits + 1"), "last_hit_at": at})
}
