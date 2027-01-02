package models

import (
	"fmt"
	"strings"
	"unicode"

	"gorm.io/gorm"
)

// WithProfile returns ext with the caller ID, emergency number, location,
// account code, ring tone, pickup groups, limits and allowed addresses its profile sets, where it has none of its own,
// and then its site's caller ID and address (Site.fill).
//
// An extension with a location of its own is somewhere else than its
// profile says, so it doesn't take the profile's emergency number either:
// responders would be given the address registered for that number.
func WithProfile(db *gorm.DB, ext *Extension) *Extension {
	site := SiteOf(db, ext)
	if site == nil {
		return withProfile(db, ext)
	}
	e := *withProfile(db, ext)
	site.fill(&e, ext)
	return &e
}

func withProfile(db *gorm.DB, ext *Extension) *Extension {
	if ext == nil || ext.ProfileID == nil {
		return ext
	}
	var p ExtensionProfile
	if db.Select("id", "outbound_caller_id_name", "outbound_caller_id_number", "emergency_caller_id_number", "location_id", "account_code",
		"ring_tone", "call_group", "pickup_group", "max_calls", "max_phones", "allowed_addresses").
		Where("id = ? AND tenant_id = ?", *ext.ProfileID, ext.TenantID).Limit(1).Find(&p).RowsAffected == 0 {
		return ext
	}
	return p.fill(ext)
}

func (p *ExtensionProfile) fill(ext *Extension) *Extension {
	e := *ext
	or := func(own *string, profile string) {
		if strings.TrimSpace(*own) == "" {
			*own = profile
		}
	}
	or(&e.OutboundCallerIDName, p.OutboundCallerIDName)
	or(&e.OutboundCallerIDNumber, p.OutboundCallerIDNumber)
	or(&e.AccountCode, p.AccountCode)
	or(&e.RingTone, p.RingTone)
	or(&e.CallGroup, p.CallGroup)
	or(&e.PickupGroup, p.PickupGroup)
	or(&e.AllowedAddresses, p.AllowedAddresses)
	if e.MaxCalls == nil {
		e.MaxCalls = p.MaxCalls
	}
	if e.MaxPhones == nil {
		e.MaxPhones = p.MaxPhones
	}
	if e.LocationID == nil {
		or(&e.EmergencyCallerIDNumber, p.EmergencyCallerIDNumber)
		e.LocationID = p.LocationID
	}
	return &e
}

// CleanIdentity checks and tidies what WithProfile hands out. The caller
// checks that the location is the tenant's.
func (p *ExtensionProfile) CleanIdentity() error {
	for _, f := range []struct {
		name string
		v    *string
		max  int
	}{{"caller ID name", &p.OutboundCallerIDName, 64}, {"account code", &p.AccountCode, 40}} {
		*f.v = strings.TrimSpace(*f.v)
		if len([]rune(*f.v)) > f.max || strings.IndexFunc(*f.v, unicode.IsControl) >= 0 {
			return fmt.Errorf("the %s can have up to %d characters", f.name, f.max)
		}
	}
	for _, f := range []struct {
		name string
		v    *string
	}{{"caller ID number", &p.OutboundCallerIDNumber}, {"emergency callback number", &p.EmergencyCallerIDNumber}} {
		if *f.v = strings.TrimSpace(*f.v); !ValidCallerIDNumber(*f.v) {
			return fmt.Errorf("the %s must be a phone number, such as +14155550100", f.name)
		}
	}
	return nil
}
