package models

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// SpeedDialGroup represents a group of speed dial entries with a common prefix
type SpeedDialGroup struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	// Tenant association
	TenantID uint   `json:"tenant_id" gorm:"index;not null"`
	Tenant   Tenant `json:"-" gorm:"foreignKey:TenantID"`

	// Group info
	Name        string `json:"name" gorm:"not null"`
	Description string `json:"description"`
	Prefix      string `json:"prefix" gorm:"not null"` // starts with * or #
	Enabled     bool   `json:"enabled" gorm:"default:true"`

	// Entries stored as JSON (for simplicity and ordering)
	Entries SpeedDialEntries `json:"entries" gorm:"type:jsonb;default:'[]'"`
}

// SpeedDialEntry represents a single speed dial slot
type SpeedDialEntry struct {
	Slot        int    `json:"slot"`        // 0-999; dialled after the prefix (*0 + 12 = *012)
	Label       string `json:"label"`       // Display name
	Destination string `json:"destination"` // Phone number or extension to call
}

// SpeedDialEntries is a slice of entries that can be stored as JSON
type SpeedDialEntries []SpeedDialEntry

// GORM Value/Scan for SpeedDialEntries
func (e SpeedDialEntries) Value() (driver.Value, error) {
	return json.Marshal(e)
}

func (e *SpeedDialEntries) Scan(value interface{}) error {
	if value == nil {
		*e = SpeedDialEntries{}
		return nil
	}
	var b []byte
	switch v := value.(type) {
	case []byte:
		b = v
	case string: // sqlite returns JSON columns as text
		b = []byte(v)
	default:
		return errors.New("type assertion to []byte failed")
	}
	return json.Unmarshal(b, e)
}

// BeforeCreate generates UUID
func (s *SpeedDialGroup) BeforeCreate(tx *gorm.DB) error {
	s.UUID = uuid.New()
	return nil
}

// MaxSpeedDialSlot is the highest slot a list can use.
const MaxSpeedDialSlot = 999

var (
	speedDialPrefixRE = regexp.MustCompile(`^[*#][0-9*#]{0,5}$`)
	// Only phone numbers and extensions: a code could be another speed
	// dial and go round for ever, and anything else could change where the
	// call is transferred.
	speedDialDestinationRE = regexp.MustCompile(`^\+?\d{1,20}$`)
)

// Clean checks a list and puts it in the form it is stored in, by slot.
func (s *SpeedDialGroup) Clean() error {
	s.Name = strings.TrimSpace(s.Name)
	s.Prefix = strings.TrimSpace(s.Prefix)
	if s.Name == "" {
		return errors.New("enter a name")
	}
	// Plain digits could take over extensions, or 911 (9 + slot 11).
	if !speedDialPrefixRE.MatchString(s.Prefix) {
		return errors.New("the prefix must start with * or #, like *0")
	}
	entries := make(SpeedDialEntries, 0, len(s.Entries))
	used := map[int]bool{}
	for _, e := range s.Entries {
		if e.Slot < 0 || e.Slot > MaxSpeedDialSlot {
			return fmt.Errorf("slots go from 0 to %d", MaxSpeedDialSlot)
		}
		code := s.Prefix + strconv.Itoa(e.Slot)
		if used[e.Slot] {
			return fmt.Errorf("%s is used twice", code)
		}
		used[e.Slot] = true
		e.Label = strings.TrimSpace(e.Label)
		e.Destination = numberPunctuation.ReplaceAllString(e.Destination, "")
		if !speedDialDestinationRE.MatchString(e.Destination) {
			return fmt.Errorf("%s needs a phone number or extension to call", code)
		}
		entries = append(entries, e)
	}
	slices.SortFunc(entries, func(a, b SpeedDialEntry) int { return a.Slot - b.Slot })
	s.Entries = entries
	return nil
}

// SpeedDialCodesOff are the prefixes whose speed dial feature code the
// tenant has turned off. Lists with those prefixes don't answer.
func SpeedDialCodesOff(db *gorm.DB, tenantID uint) map[string]bool {
	var codes []FeatureCode
	db.Select("code", "enabled").Where("tenant_id = ? AND action = ?", tenantID, FCActionSpeedDial).Find(&codes)
	off := map[string]bool{}
	for _, c := range codes {
		if !c.Enabled {
			off[c.Code] = true
		}
	}
	for _, c := range codes {
		if c.Enabled {
			delete(off, c.Code)
		}
	}
	return off
}

// ActiveSpeedDials are the tenant's lists that answer calls, with only the
// entries that can be dialled.
func ActiveSpeedDials(db *gorm.DB, tenantID uint) []SpeedDialGroup {
	var groups []SpeedDialGroup
	db.Where("tenant_id = ? AND enabled = ?", tenantID, true).Order("id").Find(&groups)
	off := SpeedDialCodesOff(db, tenantID)
	out := groups[:0]
	for _, g := range groups {
		if off[g.Prefix] || !speedDialPrefixRE.MatchString(g.Prefix) {
			continue
		}
		g.Entries = slices.DeleteFunc(g.Entries, func(e SpeedDialEntry) bool {
			return e.Slot < 0 || !speedDialDestinationRE.MatchString(e.Destination)
		})
		if len(g.Entries) > 0 {
			out = append(out, g)
		}
	}
	return out
}

// DialplanExpression matches exactly the list's codes.
func (s *SpeedDialGroup) DialplanExpression() string {
	slots := make([]string, len(s.Entries))
	for i, e := range s.Entries {
		slots[i] = strconv.Itoa(e.Slot)
	}
	return "^" + regexp.QuoteMeta(s.Prefix) + "(" + strings.Join(slots, "|") + ")$"
}

// SpeedDialSlot is the tenant's entry for a prefix and slot, or nil.
func SpeedDialSlot(db *gorm.DB, tenantID uint, prefix string, slot int) *SpeedDialEntry {
	for _, g := range ActiveSpeedDials(db, tenantID) {
		if g.Prefix != prefix {
			continue
		}
		for i := range g.Entries {
			if g.Entries[i].Slot == slot {
				return &g.Entries[i]
			}
		}
	}
	return nil
}

// SpeedDialFor is the entry that answers dialled, with its list's prefix.
func SpeedDialFor(db *gorm.DB, tenantID uint, dialled string) (prefix string, entry *SpeedDialEntry) {
	for _, g := range ActiveSpeedDials(db, tenantID) {
		for i := range g.Entries {
			if g.Prefix+strconv.Itoa(g.Entries[i].Slot) == dialled {
				return g.Prefix, &g.Entries[i]
			}
		}
	}
	return "", nil
}
