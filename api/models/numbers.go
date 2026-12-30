package models

import (
	"slices"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Phone numbers. A tenant's numbers are Destinations: calls and texts read
// only those. SystemNumber is the provider's register of every number: the
// tenants' ones, each linked to its Destination, and the spare ones no
// tenant has. SyncNumbers keeps the two the same.
//
// The provider adds the numbers that arrive on its trunks and gives them to
// tenants. A tenant adds those of its own trunks (Destination.OwnTrunkID),
// and others only when the provider allows it (GrantNumbers).

// GrantNumbers lets a tenant add and remove numbers on the provider's trunks.
const GrantNumbers = "numbers"

// MayAddNumbers reports whether a tenant has GrantNumbers.
func MayAddNumbers(db *gorm.DB, tenantID uint) bool {
	var n int64
	db.Model(&RoutingGrant{}).Where("tenant_id = ? AND kind = ?", tenantID, GrantNumbers).Count(&n)
	return n > 0
}

// numberKey is the same for every way a number is stored: older ones may
// lack the +, or a North American number its 1.
func numberKey(n string) string {
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, n)
	if len(digits) == 10 && !strings.HasPrefix(strings.TrimSpace(n), "+") {
		return "1" + digits
	}
	if digits == "" {
		return n
	}
	return digits
}

// numberForms are the ways a number may be stored.
func numberForms(number string) []string {
	key := numberKey(number)
	forms := []string{number, key, "+" + key}
	if len(key) == 11 && key[0] == '1' {
		forms = append(forms, key[1:])
	}
	return forms
}

// SpareNumber reports whether a number is the provider's and no tenant's.
func SpareNumber(db *gorm.DB, number string) (bool, error) {
	var n int64
	err := db.Model(&SystemNumber{}).Where("phone_number IN ? AND tenant_id IS NULL AND by_tenant = ?", numberForms(number), false).Count(&n).Error
	return n > 0, err
}

// NumberHolders are the live entries for a number, however it's stored, in
// the order calls try them.
func NumberHolders(db *gorm.DB, number string) ([]Destination, error) {
	var out []Destination
	err := db.Where("destination_number IN ?", numberForms(number)).Order(NumberOrder).Find(&out).Error
	return out, err
}

// NumberOrder is which entry gets a number's calls when there are several:
// one that's on, and the provider's before what a tenant says is on its own
// trunk.
const NumberOrder = "enabled DESC, own_trunk_id IS NOT NULL, destination_order, id"

// NewNumberEntry is the entry of a number a tenant is given. It rings
// nowhere until the tenant picks where.
func NewNumberEntry(n *SystemNumber, tenantID uint) Destination {
	return Destination{TenantID: tenantID, DestinationNumber: n.PhoneNumber, Description: n.Description, Enabled: true, Context: "public"}
}

// SyncNumbers brings the register in line with the tenants' numbers. Safe to
// run at any time.
func SyncNumbers(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var held []Destination
		if err := tx.Select("id", "tenant_id", "destination_number", "description", "own_trunk_id").
			Where("tenant_id IN (?)", tx.Session(&gorm.Session{NewDB: true}).Model(&Tenant{}).Select("id")).
			Order(NumberOrder).Find(&held).Error; err != nil {
			return err
		}
		var rows []SystemNumber
		if err := tx.Find(&rows).Error; err != nil {
			return err
		}
		known := map[string]*SystemNumber{}
		for i := range rows {
			known[numberKey(rows[i].PhoneNumber)] = &rows[i]
		}
		seen := map[string]bool{}
		for i := range held {
			d := &held[i]
			key := numberKey(d.DestinationNumber)
			if seen[key] {
				continue
			}
			seen[key] = true
			own := d.OwnTrunkID != nil
			n := known[key]
			if n == nil {
				n = &SystemNumber{PhoneNumber: d.DestinationNumber, Description: d.Description, TenantID: &d.TenantID,
					DestinationID: &d.ID, ByTenant: own, Status: NumberStatusAssigned, Enabled: true}
				// Another request may be adding it too.
				if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(n).Error; err != nil {
					return err
				}
				continue
			}
			status := n.Status
			if status == "" || status == NumberStatusAvailable {
				status = NumberStatusAssigned
			}
			if same(n.TenantID, d.TenantID) && same(n.DestinationID, d.ID) && n.ByTenant == own && n.Status == status {
				continue
			}
			if err := tx.Model(n).Updates(map[string]interface{}{"tenant_id": d.TenantID, "destination_id": d.ID, "by_tenant": own, "status": status}).Error; err != nil {
				return err
			}
			if err := dropForeignLocations(tx, n.ID, d.TenantID); err != nil {
				return err
			}
		}
		for i := range rows {
			n := &rows[i]
			if seen[numberKey(n.PhoneNumber)] || n.TenantID == nil && n.DestinationID == nil && !n.ByTenant && n.Status != NumberStatusAssigned {
				continue
			}
			if n.TenantID != nil && n.DestinationID == nil {
				// Given to a tenant in the older form, which never gave the
				// tenant its entry.
				var t int64
				if err := tx.Model(&Tenant{}).Where("id = ?", *n.TenantID).Count(&t).Error; err != nil {
					return err
				}
				if t > 0 {
					d := NewNumberEntry(n, *n.TenantID)
					if err := tx.Create(&d).Error; err != nil {
						return err
					}
					if err := tx.Model(n).Update("destination_id", d.ID).Error; err != nil {
						return err
					}
					continue
				}
			}
			// The tenant gave it up. Its own number goes; the provider's is
			// spare again.
			if err := dropForeignLocations(tx, n.ID, 0); err != nil {
				return err
			}
			if n.ByTenant {
				if err := tx.Delete(n).Error; err != nil {
					return err
				}
				continue
			}
			status := n.Status
			if status == NumberStatusAssigned || status == "" {
				status = NumberStatusAvailable
			}
			if err := tx.Model(n).Updates(map[string]interface{}{"tenant_id": nil, "destination_id": nil, "status": status}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func same(p *uint, v uint) bool { return p != nil && *p == v }

// dropForeignLocations takes a number off the locations of every tenant but
// the one that has it (0 is none): emergency calls would show it.
func dropForeignLocations(tx *gorm.DB, numberID, tenantID uint) error {
	return tx.Model(&Location{}).Where("system_number_id = ? AND tenant_id <> ?", numberID, tenantID).Update("system_number_id", nil).Error
}

// DuplicateNumbers are the tenants besides the holder that have an entry for
// a number, by the register row's id. Calls never reach those.
func DuplicateNumbers(db *gorm.DB, rows []SystemNumber) (map[uint][]uint, error) {
	var held []Destination
	if err := db.Select("id", "tenant_id", "destination_number").Find(&held).Error; err != nil {
		return nil, err
	}
	byKey := map[string][]Destination{}
	for _, d := range held {
		k := numberKey(d.DestinationNumber)
		byKey[k] = append(byKey[k], d)
	}
	out := map[uint][]uint{}
	for _, n := range rows {
		for _, d := range byKey[numberKey(n.PhoneNumber)] {
			if !same(n.DestinationID, d.ID) && !slices.Contains(out[n.ID], d.TenantID) {
				out[n.ID] = append(out[n.ID], d.TenantID)
			}
		}
	}
	return out, nil
}
