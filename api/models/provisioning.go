package models

import (
	"callsign/services/esl/route"
	"fmt"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// ProvisionTenant creates all default FreeSWITCH resources for a new tenant.
// This should be called after the Tenant row is created.
// It clones global feature codes, creates parking slots, and sets up a default
// internal dialplan so extension-to-extension calls work out of the box.
func ProvisionTenant(db *gorm.DB, tenant *Tenant) error {
	return db.Transaction(func(tx *gorm.DB) error {
		log.WithFields(log.Fields{
			"tenant_id": tenant.ID,
			"domain":    tenant.Domain,
		}).Info("Provisioning FreeSWITCH resources for tenant")

		// 1. Provision all feature code modules for this tenant
		if err := ProvisionFeatureCodes(tx, tenant.ID, nil); err != nil {
			return fmt.Errorf("provision feature codes: %w", err)
		}

		// 2. Create default parking slots
		if err := EnsureParkSlots(tx, tenant.ID, tenant.Domain, 10, 1); err != nil {
			return fmt.Errorf("create park slots: %w", err)
		}

		// 3. Create default internal dialplan for local extension routing
		if err := createDefaultInternalDialplan(tx, tenant); err != nil {
			return fmt.Errorf("create internal dialplan: %w", err)
		}

		// 4. Create default voicemail routing dialplan
		if err := createDefaultVoicemailDialplan(tx, tenant); err != nil {
			return fmt.Errorf("create voicemail dialplan: %w", err)
		}

		// 5. Classes of service to choose from
		if err := AddStandardClasses(tx, tenant.ID); err != nil {
			return fmt.Errorf("create classes of service: %w", err)
		}

		log.WithField("tenant_id", tenant.ID).Info("Tenant provisioning completed")
		return nil
	})
}

// createDefaultInternalDialplan creates a dialplan entry for the tenant's
// domain context that routes extension-to-extension calls.
func createDefaultInternalDialplan(tx *gorm.DB, tenant *Tenant) error {
	dp := &Dialplan{
		TenantID:        &tenant.ID,
		DialplanName:    "Local Extension",
		DialplanContext: tenant.Domain,
		Description:     "Routes calls between local extensions",
		Enabled:         true,
		DialplanOrder:   900, // High order = low priority (after feature codes, queues, etc.)
		Continue:        false,
		DialplanXML:     localExtensionXML(tenant.Domain),
	}

	return tx.Create(dp).Error
}

// localExtensionXML is the tenant's catch-all for short numbers. A number
// that is an extension rings it; one that isn't is answered "404 Not
// Found", so the caller hears that it doesn't exist rather than that
// nobody's available (which is what bridging to a missing user gives).
func localExtensionXML(domain string) string {
	return fmt.Sprintf(`<extension name="local_extension_%s" continue="false">
  <condition field="destination_number" expression="^(\d{3,5})$"/>
  <condition field="${user_exists id ${destination_number} %s}" expression="^true$">
    <action application="set" data="hangup_after_bridge=true"/>
    <action application="set" data="call_timeout=30"/>
    <action application="set" data="dialed_extension=${destination_number}"/>
    <action application="export" data="dialed_extension=${destination_number}"/>
    <action application="bridge" data="user/${destination_number}@%s"/>
    <anti-action application="respond" data="404 Not Found"/>
  </condition>
</extension>`, domain, domain, domain)
}

// oldLocalExtensionXML is the catch-all as tenants were first given it,
// which bridged every short number whether or not it was an extension.
func oldLocalExtensionXML(domain string) string {
	return fmt.Sprintf(`<extension name="local_extension_%s" continue="false">
  <condition field="destination_number" expression="^(\d{3,5})$">
    <action application="set" data="hangup_after_bridge=true"/>
    <action application="set" data="call_timeout=30"/>
    <action application="set" data="dialed_extension=$1"/>
    <action application="export" data="dialed_extension=$1"/>
    <action application="bridge" data="user/$1@%s"/>
  </condition>
</extension>`, domain, domain)
}

// MigrateLocalExtensionDialplan gives tenants whose catch-all is still the
// one they were first given the version that answers 404 for numbers that
// aren't extensions. Catch-alls someone has edited are left alone.
func MigrateLocalExtensionDialplan(db *gorm.DB) error {
	return RunOnce(db, "local_extension_404_v1", func(tx *gorm.DB) error {
		var tenants []Tenant
		if err := tx.Select("id, domain").Find(&tenants).Error; err != nil {
			return err
		}
		for _, t := range tenants {
			if err := tx.Model(&Dialplan{}).
				Where("tenant_id = ? AND dialplan_xml = ?", t.ID, oldLocalExtensionXML(t.Domain)).
				Update("dialplan_xml", localExtensionXML(t.Domain)).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// createDefaultVoicemailDialplan creates the default voicemail routing for
// a tenant — routes to the Go voicemail ESL service.
func createDefaultVoicemailDialplan(tx *gorm.DB, tenant *Tenant) error {
	dp := &Dialplan{
		TenantID:        &tenant.ID,
		DialplanName:    "Voicemail",
		DialplanContext: tenant.Domain,
		Description:     "Routes to voicemail service for unanswered calls",
		Enabled:         true,
		DialplanOrder:   950,
		Continue:        false,
		DialplanXML: `<extension name="voicemail" continue="false">
  <condition field="destination_number" expression="^vmain$">
    <action application="answer"/>
    <action application="sleep" data="1000"/>
` + route.SocketActions(route.Voicemail, "    ") + `  </condition>
</extension>`,
	}

	return tx.Create(dp).Error
}
