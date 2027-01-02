package models

import (
	"encoding/json"
	"regexp"
	"strings"

	"gorm.io/gorm"
)

// CallerID is a name and number presented on calls to the outside.
type CallerID struct {
	Name   string
	Number string
}

// OutboundCallerIDOf is what an extension presents on outside calls: its
// own outbound caller ID, its profile's or its site's, otherwise the tenant's fallback caller ID; the
// name falls back to the tenant's name. An empty Number means nothing is
// set and the extension number would leak.
func OutboundCallerIDOf(db *gorm.DB, ext *Extension) CallerID {
	return outboundCallerID(db, WithProfile(db, ext))
}

func outboundCallerID(db *gorm.DB, ext *Extension) CallerID {
	id := CallerID{Name: strings.TrimSpace(ext.OutboundCallerIDName), Number: strings.TrimSpace(ext.OutboundCallerIDNumber)}
	if id.Number == "" {
		id.Number = TenantFallbackCallerID(db, ext.TenantID)
	}
	if id.Name == "" && id.Number != "" {
		// Otherwise the extension's internal name (often its number) goes out.
		var t Tenant
		if db.Select("id", "name").First(&t, ext.TenantID).Error == nil {
			id.Name = strings.TrimSpace(t.Name)
		}
	}
	return id
}

// EmergencyCallerIDOf is what an extension presents on emergency calls,
// the callback number: its own emergency caller ID, then its location's
// E911 number, then the tenant's default location's, then its outbound
// caller ID. Without a location of its own, its site's address counts as its
// own, or else its profile's number and location.
func EmergencyCallerIDOf(db *gorm.DB, ext *Extension) CallerID {
	ext = WithProfile(db, ext)
	id := CallerID{Name: strings.TrimSpace(ext.EmergencyCallerIDName), Number: strings.TrimSpace(ext.EmergencyCallerIDNumber)}
	if id.Number == "" && ext.LocationID != nil {
		id.Number = locationE911Number(db, db.Where("id = ? AND tenant_id = ?", *ext.LocationID, ext.TenantID))
	}
	if id.Number == "" {
		id.Number = locationE911Number(db, db.Where("tenant_id = ? AND is_default = ?", ext.TenantID, true))
	}
	out := outboundCallerID(db, ext)
	if id.Number == "" {
		id.Number = out.Number
	}
	if id.Name == "" {
		id.Name = out.Name
	}
	return id
}

func locationE911Number(db *gorm.DB, q *gorm.DB) string {
	var loc Location
	if q.Preload("SystemNumber").First(&loc).Error != nil {
		return ""
	}
	if loc.SystemNumber != nil && strings.TrimSpace(loc.SystemNumber.PhoneNumber) != "" {
		return strings.TrimSpace(loc.SystemNumber.PhoneNumber)
	}
	return strings.TrimSpace(loc.CallerID)
}

// TenantFallbackCallerID is the tenant's "Fallback caller ID" setting.
func TenantFallbackCallerID(db *gorm.DB, tenantID uint) string {
	var t Tenant
	if db.Select("id", "settings").First(&t, tenantID).Error != nil {
		return ""
	}
	var s struct {
		FallbackCallerID string `json:"fallback_caller_id"`
	}
	_ = json.Unmarshal([]byte(t.Settings), &s)
	return strings.TrimSpace(s.FallbackCallerID)
}

var callerIDNumberRE = regexp.MustCompile(`^\+?\d{2,15}$`)

// ValidCallerIDNumber reports whether s can be sent as a caller ID number
// (empty means unset).
func ValidCallerIDNumber(s string) bool {
	return s == "" || callerIDNumberRE.MatchString(s)
}
