package models

import (
	"fmt"
	"slices"
	"sort"

	"gorm.io/gorm"
)

// What an extension may call is named by a class of service: its own, or
// else its profile's. Profiles used to have two switches instead ("Outbound"
// and "International"); ConvertProfileCalls turns them into classes.

// standardClasses are the classes of service a tenant starts with. A tenant
// can change or delete them.
var standardClasses = []ClassOfService{
	{Key: "every_call", Name: "Every call", TollAllow: ""},
	{Key: "national", Name: "National calls", Description: "Numbers in the tenant's own country", TollAllow: TollNoInternational},
	{Key: "internal_only", Name: "Internal and emergency only", TollAllow: TollNone},
}

// AddStandardClasses gives a tenant that has no class of service the
// standard ones.
func AddStandardClasses(db *gorm.DB, tenantID uint) error {
	var n int64
	if err := db.Model(&ClassOfService{}).Where("tenant_id = ?", tenantID).Count(&n).Error; err != nil || n > 0 {
		return err
	}
	for _, c := range standardClasses {
		c.TenantID, c.Tags = tenantID, []string{}
		if err := db.Create(&c).Error; err != nil {
			return err
		}
	}
	return nil
}

// classAllowing is the tenant's class of service that allows exactly the
// calls of a standard toll_allow and adds no tags, made if there is none.
func classAllowing(db *gorm.DB, tenantID uint, tollAllow string) (uint, error) {
	var list []ClassOfService
	if err := db.Where("tenant_id = ?", tenantID).Order("id").Find(&list).Error; err != nil {
		return 0, err
	}
	keys := map[string]bool{}
	for _, c := range list {
		if c.TollAllow == tollAllow && len(c.Tags) == 0 {
			return c.ID, nil
		}
		keys[c.Key] = true
	}
	i := slices.IndexFunc(standardClasses, func(c ClassOfService) bool { return c.TollAllow == tollAllow })
	if i < 0 {
		return 0, fmt.Errorf("no standard class of service allows %q", tollAllow)
	}
	c := standardClasses[i]
	c.TenantID, c.Tags = tenantID, []string{}
	for n, key := 2, c.Key; keys[c.Key]; n++ {
		c.Key = fmt.Sprintf("%s_%d", key, n)
	}
	err := db.Create(&c).Error
	return c.ID, err
}

// oldTollAllow is what the switches of a profile that isn't converted yet
// allow, nil once it is.
func (p ExtensionPermissions) oldTollAllow() *string {
	if p.OldOutbound == nil && p.OldInternational == nil {
		return nil
	}
	is := func(b *bool) bool { return b != nil && *b }
	t := TollAllowFor(is(p.OldOutbound), is(p.OldInternational))
	return &t
}

// ConvertProfileCalls gives every profile that still has the two switches
// the class of service that allows the same calls: all tenants' (0), or
// those of one tenant, which may have come from an older server.
func ConvertProfileCalls(db *gorm.DB, tenantID uint) error {
	q := db.Order("id")
	if tenantID != 0 {
		q = q.Where("tenant_id = ?", tenantID)
	}
	var profiles []ExtensionProfile
	if err := q.Find(&profiles).Error; err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		for _, p := range profiles {
			t := p.Permissions.oldTollAllow()
			if t == nil {
				continue
			}
			change := map[string]interface{}{}
			if p.ClassOfServiceID == nil {
				id, err := classAllowing(tx, p.TenantID, *t)
				if err != nil {
					return fmt.Errorf("profile %d: %w", p.ID, err)
				}
				change["class_of_service_id"] = id
			}
			p.Permissions.OldOutbound, p.Permissions.OldInternational = nil, nil
			change["permissions"] = p.Permissions
			if err := tx.Model(&ExtensionProfile{}).Where("id = ?", p.ID).Updates(change).Error; err != nil {
				return fmt.Errorf("profile %d: %w", p.ID, err)
			}
		}
		return nil
	})
}

// MigrateClassesOfService gives tenants without classes of service the
// standard ones, once, and converts profiles that still have switches.
func MigrateClassesOfService(db *gorm.DB) error {
	if err := RunOnce(db, "classes_of_service_standard_v1", func(tx *gorm.DB) error {
		var ids []uint
		if err := tx.Model(&Tenant{}).Pluck("id", &ids).Error; err != nil {
			return err
		}
		for _, id := range ids {
			if err := AddStandardClasses(tx, id); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	return ConvertProfileCalls(db, 0)
}

// KeepProfileSettings gives a profile's extensions, as their own, what it
// decided about calls out, caller ID, location, account code, the portal, monitoring and recording, and takes
// the profile off them. Its call handling isn't kept.
func KeepProfileSettings(db *gorm.DB, profile *ExtensionProfile) error {
	p := profile.Permissions
	var exts []Extension
	if err := db.Where("tenant_id = ? AND profile_id = ?", profile.TenantID, profile.ID).Find(&exts).Error; err != nil {
		return err
	}
	for i := range exts {
		e := &exts[i]
		own := map[string]interface{}{"profile_id": nil, "portal_disabled": !p.Portal, "monitor_calls": p.Monitor}
		if t := p.oldTollAllow(); t != nil {
			own["toll_allow"] = *t
		} else if e.ClassOfServiceID == nil && profile.ClassOfServiceID != nil {
			own["class_of_service_id"] = *profile.ClassOfServiceID
		}
		with := profile.fill(e)
		own["outbound_caller_id_name"], own["outbound_caller_id_number"] = with.OutboundCallerIDName, with.OutboundCallerIDNumber
		own["account_code"] = with.AccountCode
		if site := SiteOf(db, e); site == nil || site.LocationID == nil { // otherwise its address is the site's
			own["emergency_caller_id_number"], own["location_id"] = with.EmergencyCallerIDNumber, with.LocationID
		}
		own["ring_tone"], own["call_group"], own["pickup_group"] = with.RingTone, with.CallGroup, with.PickupGroup
		own["max_calls"], own["max_phones"], own["allowed_addresses"] = with.MaxCalls, with.MaxPhones, with.AllowedAddresses
		if p.Voicemail != nil {
			own["voicemail_enabled"] = *p.Voicemail
		}
		if err := profile.keepSettings(db, e, own); err != nil {
			return err
		}
		if p.Recording != nil {
			own["record_inbound"], own["record_outbound"] = *p.Recording, *p.Recording
		}
		if err := db.Model(&Extension{}).Where("id = ?", e.ID).Updates(own).Error; err != nil {
			return err
		}
		if tags := addTags(e.Tags, profile.Tags); len(tags) > len(e.Tags) {
			sort.Strings(tags)
			if err := db.Model(&Extension{ID: e.ID}).Select("tags").Updates(&Extension{Tags: tags}).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// addTags is have and those of more it doesn't hold.
func addTags(have, more []string) []string {
	out := append([]string{}, have...)
	for _, t := range more {
		if !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}
