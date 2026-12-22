package models

import (
	"strings"

	"gorm.io/gorm"
)

// AuthenticatedExtension returns the extension number a call's endpoint
// signed in as, or "" when the call didn't come from one of the tenant's
// endpoints.
//
// authUser is the SIP digest username FreeSWITCH verified for the call
// (the sip_auth_username channel variable); it's only set when the INVITE
// passed authentication against the directory. Caller ID number is never
// used here: the phone, a trunk or a dialplan can set it to anything.
//
// An endpoint counts as the extension's own when it is:
//   - the extension itself (by number or number alias);
//   - a device registering with its own credentials whose first line is the
//     extension (a shared phone with several lines only owns its first line);
//   - a softphone or app registered for the extension, while the extension
//     may use them.
func AuthenticatedExtension(db *gorm.DB, tenantID uint, authUser string) string {
	authUser = strings.TrimSpace(authUser)
	if db == nil || tenantID == 0 || authUser == "" {
		return ""
	}

	var ext Extension
	if err := db.Where("tenant_id = ? AND enabled = ? AND (extension = ? OR (number_alias = ? AND number_alias <> ''))",
		tenantID, true, authUser, authUser).First(&ext).Error; err == nil {
		return ext.Extension
	}

	var device Device
	if err := db.Where("tenant_id = ? AND registration_user = ? AND enabled = ?", tenantID, authUser, true).
		First(&device).Error; err == nil {
		var line DeviceLine
		if err := db.Where("device_id = ? AND enabled = ? AND line_type IN ?", device.ID, true, ringingLineTypes).
			Order("line_number").First(&line).Error; err != nil || line.ExtensionID == nil {
			return ""
		}
		if err := db.Where("id = ? AND tenant_id = ? AND enabled = ?", *line.ExtensionID, tenantID, true).
			First(&ext).Error; err != nil {
			return ""
		}
		return ext.Extension
	}

	var reg ClientRegistration
	if err := db.Where("tenant_id = ? AND registration_user = ? AND enabled = ? AND extension_id IS NOT NULL",
		tenantID, authUser, true).First(&reg).Error; err == nil {
		if err := db.Where("id = ? AND tenant_id = ? AND enabled = ?", *reg.ExtensionID, tenantID, true).
			First(&ext).Error; err != nil {
			return ""
		}
		if reg.EndpointType != EndpointTypeDevice && !SoftphoneAllowed(db, &ext) {
			return ""
		}
		return ext.Extension
	}
	return ""
}

// AuthenticatedExtensionForCall is AuthenticatedExtension for a call known by
// its domain. realm is the sip_auth_realm the endpoint authenticated in; when
// it's set it must be the call's domain, so an endpoint of one tenant can't
// claim an extension number of another.
func AuthenticatedExtensionForCall(db *gorm.DB, domain, authUser, realm string) string {
	if db == nil || domain == "" || authUser == "" {
		return ""
	}
	if realm != "" && !strings.EqualFold(realm, domain) {
		return ""
	}
	var tenant Tenant
	if err := db.Where("domain = ?", domain).First(&tenant).Error; err != nil {
		return ""
	}
	return AuthenticatedExtension(db, tenant.ID, authUser)
}
