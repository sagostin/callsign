package handlers

import (
	"callsign/middleware"
	"callsign/models"
	emailsvc "callsign/services/email"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// TenantSettings represents the JSONB settings column structure
type TenantSettings struct {
	// General
	SIPDomain        string `json:"sip_domain"`
	PortalDomain     string `json:"portal_domain"`
	Timezone         string `json:"timezone"`
	Country          string `json:"country"` // ISO code; how numbers are dialled (models.Country)
	OperatorExt      string `json:"operator_ext"`
	FallbackCallerID string `json:"fallback_caller_id"`
	PanicEnabled     bool   `json:"panic_enabled"`

	// SMTP
	SMTPOverride   bool   `json:"smtp_override"`
	SMTPHost       string `json:"smtp_host"`
	SMTPPort       string `json:"smtp_port"`
	SMTPUsername   string `json:"smtp_username"`
	SMTPPassword   string `json:"smtp_password"`
	SMTPFromEmail  string `json:"smtp_from_email"`
	SMTPEncryption string `json:"smtp_encryption"`

	// Messaging
	MessagingProvider   string `json:"messaging_provider"`
	MessagingAccountSID string `json:"messaging_account_sid"`
	MessagingAuthToken  string `json:"messaging_auth_token"`

	// Hospitality
	HospitalityEnabled bool `json:"hospitality_enabled"`

	// SSL/Security
	ForceHTTPS bool `json:"force_https"`

	// User Limits
	VMLimit      int    `json:"vm_limit"`
	FaxRetention string `json:"fax_retention"`
}

// GetTenantSettings returns the current tenant's settings
func (h *Handler) GetTenantSettings(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	if tenantID == 0 {
		h.logWarn("SETTINGS", "GetTenantSettings: Tenant ID required", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Tenant ID required"})
	}

	var tenant models.Tenant
	if err := h.DB.First(&tenant, tenantID).Error; err != nil {
		h.logWarn("SETTINGS", "GetTenantSettings: Tenant not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Tenant not found"})
	}

	// Parse settings from JSONB
	var settings TenantSettings
	if tenant.Settings != "" && tenant.Settings != "{}" {
		json.Unmarshal([]byte(tenant.Settings), &settings)
	}

	// Secrets are write-only: the UI gets whether one is set, never its
	// value. An empty value on save keeps the stored one.
	smtpSet := settings.SMTPPassword != ""
	tokenSet := settings.MessagingAuthToken != ""
	settings.SMTPPassword = ""
	settings.MessagingAuthToken = ""

	if settings.Country == "" {
		settings.Country = models.DefaultCountry
	}
	return c.JSON(fiber.Map{
		"data": fiber.Map{
			"countries":                models.Countries,
			"smtp_password_set":        smtpSet,
			"messaging_auth_token_set": tokenSet,
			"id":                       tenant.ID,
			"uuid":                     tenant.UUID.String(),
			"name":                     tenant.Name,
			"domain":                   tenant.Domain,
			"settings":                 settings,
			"ssl_enabled":              tenant.SSLEnabled,
			"ssl_domain":               tenant.SSLDomain,
			"provisioning_secret":      tenant.ProvisioningSecret,
			"provisioning_enabled":     tenant.ProvisioningEnabled,
		},
	})
}

// UpdateTenantSettings updates the current tenant's settings
func (h *Handler) UpdateTenantSettings(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	if tenantID == 0 {
		h.logWarn("SETTINGS", "UpdateTenantSettings: Tenant ID required", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Tenant ID required"})
	}

	var tenant models.Tenant
	if err := h.DB.First(&tenant, tenantID).Error; err != nil {
		h.logWarn("SETTINGS", "UpdateTenantSettings: Tenant not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Tenant not found"})
	}

	// Parse incoming settings
	// We use a struct that includes both the settings JSONB fields and the top-level tenant fields
	var req struct {
		TenantSettings         // Embed settings
		TenantName     *string `json:"name"`
		Domain         *string `json:"domain"`
		SSLDomain      *string `json:"ssl_domain"`
		SSLEnabled     *bool   `json:"ssl_enabled"`
	}

	// Start from the stored settings so a partial save (one page sending
	// only its own fields) changes those fields and keeps the rest, instead
	// of blanking every setting it did not send.
	var current TenantSettings
	if tenant.Settings != "" && tenant.Settings != "{}" {
		json.Unmarshal([]byte(tenant.Settings), &current)
	}
	req.TenantSettings = current

	if err := c.BodyParser(&req); err != nil {
		h.logWarn("SETTINGS", "UpdateTenantSettings: Invalid request body", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	req.TenantSettings.FallbackCallerID = strings.TrimSpace(req.TenantSettings.FallbackCallerID)
	if !models.ValidCallerIDNumber(req.TenantSettings.FallbackCallerID) {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Fallback caller ID must be digits, optionally starting with +"})
	}
	req.TenantSettings.Country = strings.ToUpper(strings.TrimSpace(req.TenantSettings.Country))
	if req.TenantSettings.Country != "" && !models.KnownCountry(req.TenantSettings.Country) {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Unknown country"})
	}

	// Keep stored secrets when the form sends them back empty (GET never
	// returns them).
	if req.TenantSettings.SMTPPassword == "" {
		req.TenantSettings.SMTPPassword = current.SMTPPassword
	}
	if req.TenantSettings.MessagingAuthToken == "" {
		req.TenantSettings.MessagingAuthToken = current.MessagingAuthToken
	}

	// Update top-level tenant fields if provided
	if req.TenantName != nil {
		tenant.Name = *req.TenantName
	}
	// The domain is the tenant's SIP realm and dialplan context; changing it
	// re-homes every phone and route, so only a system admin may.
	if req.Domain != nil && *req.Domain != tenant.Domain {
		if middleware.GetRole(c) != models.RoleSystemAdmin {
			return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "Only a system admin can change the tenant domain"})
		}
		tenant.Domain = *req.Domain
	}
	if req.SSLDomain != nil {
		tenant.SSLDomain = *req.SSLDomain
	}
	if req.SSLEnabled != nil {
		tenant.SSLEnabled = *req.SSLEnabled
		// Also update the setting inside JSONB for consistency if needed, though usually SSLEnabled is on the model
		req.TenantSettings.ForceHTTPS = *req.SSLEnabled // Optional: link force https? No, keep separate.
	}

	// The row's own columns, then only the settings this save changed (the
	// page saves its other sections at the same time).
	if err := h.DB.Omit("settings").Save(&tenant).Error; err != nil {
		h.logError("SETTINGS", "UpdateTenantSettings: Failed to save settings", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save settings"})
	}
	if err := h.saveTenantSettingsChanges(tenant.ID, current, req.TenantSettings); err != nil {
		h.logError("SETTINGS", "UpdateTenantSettings: Failed to save settings", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save settings"})
	}

	// The fallback caller ID is in every extension's directory entry; the
	// country is in the tenant's dialplan (number translation).
	h.flushTenantDirectory(tenant.ID)
	h.flushXMLCache()

	// Never echo stored secrets back (GET doesn't either).
	req.TenantSettings.SMTPPassword = ""
	req.TenantSettings.MessagingAuthToken = ""
	return c.JSON(fiber.Map{"message": "Settings updated", "data": req})
}

// RegenerateProvisioningSecret issues a new random provisioning secret for
// the tenant and returns it. The secret is part of every phone's
// provisioning URL (/provision/{tenant_uuid}/{secret}/{mac}), so issuing a
// new one stops phones still using the old URL from fetching config.
func (h *Handler) RegenerateProvisioningSecret(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	if tenantID == 0 {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Tenant ID required"})
	}

	secret, err := newProvisioningSecret()
	if err != nil {
		h.logError("SETTINGS", "RegenerateProvisioningSecret: random source failed", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to generate secret"})
	}

	res := h.DB.Model(&models.Tenant{}).Where("id = ?", tenantID).Update("provisioning_secret", secret)
	if res.Error != nil {
		h.logError("SETTINGS", "RegenerateProvisioningSecret: Failed to save secret", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save secret"})
	}
	if res.RowsAffected == 0 {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Tenant not found"})
	}

	return c.JSON(fiber.Map{
		"message": "Provisioning secret generated",
		"data":    fiber.Map{"provisioning_secret": secret},
	})
}

// newProvisioningSecret returns 32 hex characters (128 bits): safe in a
// URL path segment and in every phone's provisioning-server field.
func newProvisioningSecret() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// GetTenantBranding returns branding settings for the current tenant
func (h *Handler) GetTenantBranding(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	if tenantID == 0 {
		h.logWarn("SETTINGS", "GetTenantBranding: Tenant ID required", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Tenant ID required"})
	}

	var tenant models.Tenant
	if err := h.DB.First(&tenant, tenantID).Error; err != nil {
		h.logWarn("SETTINGS", "GetTenantBranding: Tenant not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Tenant not found"})
	}

	return c.JSON(fiber.Map{
		"data": fiber.Map{
			"whitelabel_enabled": tenant.WhitelabelEnabled,
			"name":               tenant.WhitelabelName,
			"logo_url":           tenant.WhitelabelLogo,
			"primary_color":      tenant.WhitelabelPrimary,
		},
	})
}

// UpdateTenantBranding updates branding settings
func (h *Handler) UpdateTenantBranding(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	if tenantID == 0 {
		h.logWarn("SETTINGS", "UpdateTenantBranding: Tenant ID required", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Tenant ID required"})
	}

	var tenant models.Tenant
	if err := h.DB.First(&tenant, tenantID).Error; err != nil {
		h.logWarn("SETTINGS", "UpdateTenantBranding: Tenant not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Tenant not found"})
	}

	var req struct {
		WhitelabelEnabled bool   `json:"whitelabel_enabled"`
		Name              string `json:"name"`
		LogoURL           string `json:"logo_url"`
		PrimaryColor      string `json:"primary_color"`
	}
	if err := c.BodyParser(&req); err != nil {
		h.logWarn("SETTINGS", "UpdateTenantBranding: Invalid request body", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}

	tenant.WhitelabelEnabled = req.WhitelabelEnabled
	tenant.WhitelabelName = req.Name
	tenant.WhitelabelLogo = req.LogoURL
	tenant.WhitelabelPrimary = req.PrimaryColor

	if err := h.DB.Save(&tenant).Error; err != nil {
		h.logError("SETTINGS", "UpdateTenantBranding: Failed to save branding", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save branding"})
	}

	return c.JSON(fiber.Map{"message": "Branding updated"})
}

// GetTenantSMTP returns SMTP settings for the current tenant
func (h *Handler) GetTenantSMTP(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	if tenantID == 0 {
		h.logWarn("SETTINGS", "GetTenantSMTP: Tenant ID required", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Tenant ID required"})
	}

	var tenant models.Tenant
	if err := h.DB.First(&tenant, tenantID).Error; err != nil {
		h.logWarn("SETTINGS", "GetTenantSMTP: Tenant not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Tenant not found"})
	}

	var settings TenantSettings
	if tenant.Settings != "" && tenant.Settings != "{}" {
		json.Unmarshal([]byte(tenant.Settings), &settings)
	}

	return c.JSON(fiber.Map{
		"data": fiber.Map{
			"override":   settings.SMTPOverride,
			"host":       settings.SMTPHost,
			"port":       settings.SMTPPort,
			"username":   settings.SMTPUsername,
			"from_email": settings.SMTPFromEmail,
			"encryption": settings.SMTPEncryption,
		},
	})
}

// UpdateTenantSMTP updates SMTP settings
func (h *Handler) UpdateTenantSMTP(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	if tenantID == 0 {
		h.logWarn("SETTINGS", "UpdateTenantSMTP: Tenant ID required", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Tenant ID required"})
	}

	var tenant models.Tenant
	if err := h.DB.First(&tenant, tenantID).Error; err != nil {
		h.logWarn("SETTINGS", "UpdateTenantSMTP: Tenant not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Tenant not found"})
	}

	var settings TenantSettings
	if tenant.Settings != "" && tenant.Settings != "{}" {
		json.Unmarshal([]byte(tenant.Settings), &settings)
	}
	before := settings

	var req struct {
		Override   bool   `json:"override"`
		Host       string `json:"host"`
		Port       string `json:"port"`
		Username   string `json:"username"`
		Password   string `json:"password"`
		FromEmail  string `json:"from_email"`
		Encryption string `json:"encryption"`
	}
	if err := c.BodyParser(&req); err != nil {
		h.logWarn("SETTINGS", "UpdateTenantSMTP: Invalid request body", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}

	settings.SMTPOverride = req.Override
	settings.SMTPHost = req.Host
	settings.SMTPPort = req.Port
	settings.SMTPUsername = req.Username
	if req.Password != "" {
		settings.SMTPPassword = req.Password
	}
	settings.SMTPFromEmail = req.FromEmail
	settings.SMTPEncryption = req.Encryption

	if err := h.saveTenantSettingsChanges(tenant.ID, before, settings); err != nil {
		h.logError("SETTINGS", "UpdateTenantSMTP: Failed to save SMTP settings", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save SMTP settings"})
	}

	return c.JSON(fiber.Map{"message": "SMTP settings updated"})
}

// TestTenantSMTP sends a test email
func (h *Handler) TestTenantSMTP(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	claims := middleware.GetClaims(c)

	// Get tenant SMTP settings
	var tenant models.Tenant
	if err := h.DB.First(&tenant, tenantID).Error; err != nil {
		h.logWarn("SETTINGS", "TestTenantSMTP: Tenant not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Tenant not found"})
	}

	// Test the tenant's own server, through the same code voicemail mail
	// uses (including the chosen encryption).
	cfg := emailsvc.TenantConfig(tenant.Settings)
	if cfg.SMTPHost == "" || cfg.FromAddress == "" {
		h.logWarn("SETTINGS", "TestTenantSMTP: SMTP not configured", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "SMTP host and from email are required"})
	}

	// Recipient: the current user's email, else the sender address
	recipient := cfg.FromAddress
	if claims != nil && claims.Email != "" {
		recipient = claims.Email
	}

	if err := emailsvc.New(cfg).SendTest(recipient); err != nil {
		return c.Status(http.StatusBadGateway).JSON(fiber.Map{
			"error":   "SMTP test failed",
			"details": err.Error(),
		})
	}

	resp := fiber.Map{"message": "Test email sent successfully", "recipient": recipient}
	if h.EmailService.IsEnabled() {
		resp["note"] = "The server's global SMTP is configured, so voicemail email uses it, not this one."
	} else if !cfg.Enabled {
		resp["note"] = "Turn on SMTP override to use this server for voicemail email."
	}
	return c.JSON(resp)
}

// GetTenantMessaging returns messaging/SMS settings
func (h *Handler) GetTenantMessaging(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	if tenantID == 0 {
		h.logWarn("SETTINGS", "GetTenantMessaging: Tenant ID required", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Tenant ID required"})
	}

	var tenant models.Tenant
	if err := h.DB.First(&tenant, tenantID).Error; err != nil {
		h.logWarn("SETTINGS", "GetTenantMessaging: Tenant not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Tenant not found"})
	}

	var settings TenantSettings
	if tenant.Settings != "" && tenant.Settings != "{}" {
		json.Unmarshal([]byte(tenant.Settings), &settings)
	}

	return c.JSON(fiber.Map{
		"data": fiber.Map{
			"provider":    settings.MessagingProvider,
			"account_sid": settings.MessagingAccountSID,
		},
	})
}

// UpdateTenantMessaging updates messaging settings
func (h *Handler) UpdateTenantMessaging(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	if tenantID == 0 {
		h.logWarn("SETTINGS", "UpdateTenantMessaging: Tenant ID required", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Tenant ID required"})
	}

	var tenant models.Tenant
	if err := h.DB.First(&tenant, tenantID).Error; err != nil {
		h.logWarn("SETTINGS", "UpdateTenantMessaging: Tenant not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Tenant not found"})
	}

	var settings TenantSettings
	if tenant.Settings != "" && tenant.Settings != "{}" {
		json.Unmarshal([]byte(tenant.Settings), &settings)
	}
	before := settings

	var req struct {
		Provider   string `json:"provider"`
		AccountSID string `json:"account_sid"`
		AuthToken  string `json:"auth_token"`
	}
	if err := c.BodyParser(&req); err != nil {
		h.logWarn("SETTINGS", "UpdateTenantMessaging: Invalid request body", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}

	settings.MessagingProvider = req.Provider
	settings.MessagingAccountSID = req.AccountSID
	if req.AuthToken != "" {
		settings.MessagingAuthToken = req.AuthToken
	}

	if err := h.saveTenantSettingsChanges(tenant.ID, before, settings); err != nil {
		h.logError("SETTINGS", "UpdateTenantMessaging: Failed to save messaging settings", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save messaging settings"})
	}

	return c.JSON(fiber.Map{"message": "Messaging settings updated"})
}

// GetTenantHospitality returns hospitality settings
func (h *Handler) GetTenantHospitality(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	if tenantID == 0 {
		h.logWarn("SETTINGS", "GetTenantHospitality: Tenant ID required", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Tenant ID required"})
	}

	var tenant models.Tenant
	if err := h.DB.First(&tenant, tenantID).Error; err != nil {
		h.logWarn("SETTINGS", "GetTenantHospitality: Tenant not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Tenant not found"})
	}

	var settings TenantSettings
	if tenant.Settings != "" && tenant.Settings != "{}" {
		json.Unmarshal([]byte(tenant.Settings), &settings)
	}

	return c.JSON(fiber.Map{
		"data": fiber.Map{
			"enabled": settings.HospitalityEnabled,
		},
	})
}

// UpdateTenantHospitality updates hospitality settings
func (h *Handler) UpdateTenantHospitality(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	if tenantID == 0 {
		h.logWarn("SETTINGS", "UpdateTenantHospitality: Tenant ID required", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Tenant ID required"})
	}

	var tenant models.Tenant
	if err := h.DB.First(&tenant, tenantID).Error; err != nil {
		h.logWarn("SETTINGS", "UpdateTenantHospitality: Tenant not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Tenant not found"})
	}

	var settings TenantSettings
	if tenant.Settings != "" && tenant.Settings != "{}" {
		json.Unmarshal([]byte(tenant.Settings), &settings)
	}
	before := settings

	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := c.BodyParser(&req); err != nil {
		h.logWarn("SETTINGS", "UpdateTenantHospitality: Invalid request body", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}

	settings.HospitalityEnabled = req.Enabled

	if err := h.saveTenantSettingsChanges(tenant.ID, before, settings); err != nil {
		h.logError("SETTINGS", "UpdateTenantHospitality: Failed to save hospitality settings", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save hospitality settings"})
	}

	return c.JSON(fiber.Map{"message": "Hospitality settings updated"})
}

// saveTenantSettingsChanges writes the settings keys that differ between
// before (as read) and after into the tenant's stored settings, re-read
// under a row lock. The settings page saves its sections in parallel; each
// used to write back the whole object it had read, so whichever finished
// last undid the others (a new country or time zone was lost).
func (h *Handler) saveTenantSettingsChanges(tenantID uint, before, after TenantSettings) error {
	asMap := func(v TenantSettings) map[string]interface{} {
		m := map[string]interface{}{}
		raw, _ := json.Marshal(v)
		_ = json.Unmarshal(raw, &m)
		return m
	}
	b, a := asMap(before), asMap(after)
	changed := map[string]interface{}{}
	for k, v := range a {
		if !reflect.DeepEqual(b[k], v) {
			changed[k] = v
		}
	}
	if len(changed) == 0 {
		return nil
	}
	return h.DB.Transaction(func(tx *gorm.DB) error {
		q := tx.Select("id", "settings")
		if tx.Dialector.Name() == "postgres" {
			q = q.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		var t models.Tenant
		if err := q.First(&t, tenantID).Error; err != nil {
			return err
		}
		stored := map[string]interface{}{}
		_ = json.Unmarshal([]byte(t.Settings), &stored)
		for k, v := range changed {
			stored[k] = v
		}
		out, _ := json.Marshal(stored)
		return tx.Model(&models.Tenant{}).Where("id = ?", tenantID).Update("settings", string(out)).Error
	})
}
