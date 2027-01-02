package models

import (
	"fmt"
	"strings"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// A tenant's SIP domain is also its dialplan context, and other rows hold
// copies of it. Call records and queue history hold it too, but keep the one
// they had.

// ChangeTenantDomain puts a tenant's new domain in the rows that copied the
// old one. Only exact copies change, and never another tenant's. Run it in
// the transaction that saves the tenant.
func ChangeTenantDomain(tx *gorm.DB, tenantID uint, from, to string) error {
	if tenantID == 0 || from == "" || to == "" || from == to {
		return nil
	}
	for _, c := range []struct {
		model  interface{}
		column string
	}{
		{&Extension{}, "domain"},
		{&Extension{}, "user_context"},
		{&Dialplan{}, "dialplan_context"},
		{&ParkSlot{}, "domain"},
	} {
		if err := tx.Unscoped().Model(c.model).Where("tenant_id = ? AND "+c.column+" = ?", tenantID, from).
			UpdateColumn(c.column, to).Error; err != nil {
			return fmt.Errorf("%T %s: %w", c.model, c.column, err)
		}
	}

	// The catch-all for extensions names the domain in its XML. One somebody
	// has edited is theirs to change.
	if err := tx.Unscoped().Model(&Dialplan{}).
		Where("tenant_id = ? AND dialplan_xml IN ?", tenantID, []string{localExtensionXML(from), oldLocalExtensionXML(from)}).
		UpdateColumn("dialplan_xml", localExtensionXML(to)).Error; err != nil {
		return fmt.Errorf("local extension dialplan: %w", err)
	}

	// Queue agents are "<extension>@<domain>", dialled as "user/" and that.
	var agents []QueueAgent
	if err := tx.Unscoped().Select("id", "agent_name", "contact").Where("tenant_id = ?", tenantID).Find(&agents).Error; err != nil {
		return fmt.Errorf("queue agents: %w", err)
	}
	for _, a := range agents {
		set := map[string]interface{}{}
		if who, ok := strings.CutSuffix(a.AgentName, "@"+from); ok {
			set["agent_name"] = who + "@" + to
		}
		if who, ok := strings.CutSuffix(a.Contact, "@"+from); ok {
			set["contact"] = who + "@" + to
		}
		if len(set) == 0 {
			continue
		}
		if err := tx.Unscoped().Model(&QueueAgent{}).Where("id = ?", a.ID).UpdateColumns(set).Error; err != nil {
			return fmt.Errorf("queue agents: %w", err)
		}
	}
	return nil
}

// RepairTenantDomains brings the copies up to date for tenants whose domain
// was changed when only their own row was. The domains they had before are
// those in their extensions and parking slots, which only ever got the
// tenant's own.
func RepairTenantDomains(db *gorm.DB) error {
	return RunOnce(db, "tenant_domain_copies_v1", func(tx *gorm.DB) error {
		var tenants []Tenant
		if err := tx.Select("id", "domain").Where("domain <> ''").Find(&tenants).Error; err != nil {
			return err
		}
		for _, t := range tenants {
			earlier := map[string]bool{}
			for _, model := range []interface{}{&Extension{}, &ParkSlot{}} {
				var had []string
				if err := tx.Unscoped().Model(model).Where("tenant_id = ? AND domain <> '' AND domain <> ?", t.ID, t.Domain).
					Distinct().Pluck("domain", &had).Error; err != nil {
					return err
				}
				for _, d := range had {
					earlier[d] = true
				}
			}
			for d := range earlier {
				if err := ChangeTenantDomain(tx, t.ID, d, t.Domain); err != nil {
					return fmt.Errorf("tenant %d: %w", t.ID, err)
				}
				log.Infof("Tenant %d: rows that still had its earlier domain %s now have %s", t.ID, d, t.Domain)
			}
		}
		return nil
	})
}
