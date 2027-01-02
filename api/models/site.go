package models

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"gorm.io/gorm"
)

// Site is one of a tenant's offices: what its people have in common
// (docs/SITES_DESIGN.md). Anything left empty is the tenant's. It isn't a
// Location: an office can have several emergency addresses, and someone who
// works from home belongs to an office without being there.
type Site struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	TenantID  uint      `json:"tenant_id" gorm:"index;not null"`
	Name      string    `json:"name" gorm:"size:80;not null"`

	// LocationID is its main address: where its people are, unless they have
	// a location of their own.
	LocationID *uint `json:"location_id" gorm:"index"`
	// What its people show on calls to the outside.
	CallerIDName   string `json:"caller_id_name" gorm:"size:64"`
	CallerIDNumber string `json:"caller_id_number" gorm:"size:32"`
	Timezone       string `json:"timezone" gorm:"size:64"`
	// HoldMusic and Language are values of those settings (settings.go),
	// under its people's profiles and their own.
	HoldMusic string `json:"hold_music" gorm:"size:255"`
	Language  string `json:"language" gorm:"size:64"`
}

// SourceSite is EffectiveSetting.Source for a value from the extension's site.
const SourceSite = "site"

// Clean tidies and checks a site. The caller checks the location, the music
// and the language.
func (s *Site) Clean(db *gorm.DB) error {
	s.Name, s.CallerIDName = strings.Join(strings.Fields(s.Name), " "), strings.TrimSpace(s.CallerIDName)
	s.CallerIDNumber = TenantCountry(db, s.TenantID).ToE164(strings.NewReplacer(" ", "", "(", "", ")", "", "-", "", ".", "").Replace(s.CallerIDNumber))
	switch {
	case s.Name == "":
		return fmt.Errorf("enter a name")
	case len([]rune(s.Name)) > 80:
		return fmt.Errorf("the name can have up to 80 characters")
	case len([]rune(s.CallerIDName)) > 64 || strings.IndexFunc(s.CallerIDName, unicode.IsControl) >= 0:
		return fmt.Errorf("the caller ID name can have up to 64 characters")
	case !ValidCallerIDNumber(s.CallerIDNumber):
		return fmt.Errorf("the main number must be a phone number, such as +14155550100")
	}
	if s.Timezone != "" {
		if _, err := time.LoadLocation(s.Timezone); err != nil || s.Timezone == "Local" {
			return fmt.Errorf("that time zone isn't known")
		}
	}
	var n int64
	if err := db.Model(&Site{}).Where("tenant_id = ? AND id <> ? AND LOWER(name) = LOWER(?)", s.TenantID, s.ID, s.Name).Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("another site has this name")
	}
	return nil
}

// Settings are its values of inherited settings, by "module.key".
func (s *Site) Settings() map[string]interface{} {
	out := map[string]interface{}{}
	if s.HoldMusic != "" {
		out[string(SettingsCallHandling)+"."+SetCHHoldMusic] = s.HoldMusic
	}
	if s.Language != "" {
		out[string(SettingsCallHandling)+"."+SetCHLanguage] = s.Language
	}
	return out
}

// SiteOf is the site an extension belongs to, or nil.
func SiteOf(db *gorm.DB, ext *Extension) *Site {
	if ext == nil || ext.SiteID == nil {
		return nil
	}
	var s Site
	if db.Where("id = ? AND tenant_id = ?", *ext.SiteID, ext.TenantID).Limit(1).Find(&s).RowsAffected == 0 {
		return nil
	}
	return &s
}

// fill gives ext, a copy, the site's caller ID and address where neither it
// nor its profile has one. own is the extension without its profile: the
// address of the site it's at comes before one from a profile, which may be
// shared by several sites.
func (s *Site) fill(ext, own *Extension) {
	if strings.TrimSpace(ext.OutboundCallerIDName) == "" {
		ext.OutboundCallerIDName = s.CallerIDName
	}
	if strings.TrimSpace(ext.OutboundCallerIDNumber) == "" {
		ext.OutboundCallerIDNumber = s.CallerIDNumber
	}
	if s.LocationID != nil && own.LocationID == nil {
		ext.LocationID = s.LocationID
		ext.EmergencyCallerIDNumber = own.EmergencyCallerIDNumber
	}
}

// WithSite returns a copy of the layers with a site's values under the
// profile's and the extension's own; s may be nil.
func (l *SettingLayers) WithSite(s *Site) *SettingLayers {
	if s == nil {
		return l
	}
	c := *l
	c.site, c.siteName = s.Settings(), s.Name
	return &c
}

// ZoneOf is the time zone someone is in: their site's, else the tenant's.
// ext may be nil.
func ZoneOf(db *gorm.DB, tenantID uint, ext *Extension) *time.Location {
	if s := SiteOf(db, ext); s != nil && s.Timezone != "" {
		if loc, err := time.LoadLocation(s.Timezone); err == nil {
			return loc
		}
	}
	return TenantLocation(db, tenantID)
}

// ZoneOfNumber is ZoneOf for an extension by its number.
func ZoneOfNumber(db *gorm.DB, tenantID uint, number string) *time.Location {
	var e Extension
	if number == "" || db.Select("id", "tenant_id", "site_id").Where("tenant_id = ? AND extension = ?", tenantID, number).
		Limit(1).Find(&e).RowsAffected == 0 {
		return TenantLocation(db, tenantID)
	}
	return ZoneOf(db, tenantID, &e)
}
