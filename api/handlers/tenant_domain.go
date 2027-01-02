package handlers

import (
	"callsign/models"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// saveTenant saves a tenant's own row, without the omitted columns. If its
// SIP domain changed, the rows that copied the old one change with it or not
// at all, and the switch is told.
func (h *Handler) saveTenant(tenant *models.Tenant, omit ...string) error {
	var before models.Tenant
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		q := tx.Select("id", "domain")
		if tx.Dialector.Name() == "postgres" {
			q = q.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		if err := q.First(&before, tenant.ID).Error; err != nil {
			return err
		}
		if err := tx.Omit(omit...).Save(tenant).Error; err != nil {
			return err
		}
		return models.ChangeTenantDomain(tx, tenant.ID, before.Domain, tenant.Domain)
	})
	if err == nil && tenant.Domain != before.Domain {
		h.tenantDomainChanged(*tenant, before.Domain)
	}
	return err
}

// tenantDomainChanged has our cache and the switch forget a tenant's old
// domain. Its phones have to sign in again with the new one.
func (h *Handler) tenantDomainChanged(tenant models.Tenant, old string) {
	h.flushXMLCache()
	if h.ESLManager == nil || !h.ESLManager.IsConnected() {
		return
	}
	on := h.tenantOnSwitch(tenant)
	h.flushDirectoryUsers(old, on.sipUsers)
	h.flushDirectoryUsers(tenant.Domain, on.sipUsers)
	h.refreshDomainAliases()

	// mod_callcenter names queues and agents by domain.
	api := func(cmd string) string {
		out, err := h.ESLManager.API(cmd)
		if err != nil {
			log.Warnf("callcenter: %s: %v", cmd, err)
		}
		return out
	}
	for _, q := range on.queues {
		if old != "" && models.ValidQueueName(q.Name) {
			h.dropQueueLive(q.Name, old, api)
		}
		h.syncQueueLive(tenant.ID, q.ID, "")
	}
}
