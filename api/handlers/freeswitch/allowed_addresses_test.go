package freeswitch

import (
	"strings"
	"testing"

	"callsign/models"
	"callsign/services/xmlcache"
)

// FreeSWITCH is told where an extension's phones may be: also for a device
// that signs in as itself, not for the portal.
func TestDirectoryAllowedAddresses(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	h.DB.AutoMigrate(&models.ExtensionProfile{}, &models.ClassOfService{}, &models.VoicemailBox{}, &models.Device{}, &models.DeviceLine{},
		&models.ClientRegistration{}, &models.ModuleState{}, &models.TenantProfile{})
	profile := models.ExtensionProfile{TenantID: tenant.ID, Name: "Desks", AllowedAddresses: "203.0.113.0/24"}
	h.DB.Create(&profile)
	var ext models.Extension
	h.DB.Where("extension = ?", "1001").First(&ext)
	h.DB.Model(&ext).Update("profile_id", profile.ID)
	device := models.Device{TenantID: tenant.ID, MAC: "001122334455", RegistrationUser: "d_001122334455", RegistrationPass: "x", Enabled: true}
	h.DB.Create(&device)
	h.DB.Create(&models.DeviceLine{DeviceID: device.ID, LineNumber: 1, ExtensionID: &ext.ID})
	h.DB.Create(&models.ClientRegistration{TenantID: tenant.ID, ExtensionID: &ext.ID, RegistrationUser: "web_1001", RegistrationPass: "x", Enabled: true})

	check := func(user, want string) {
		t.Helper()
		h.Cache = xmlcache.New()
		xml := h.handleDirectoryUser(&XMLCurlRequest{Section: "directory", User: user, Domain: "a.test"})
		if !strings.Contains(xml, `id="`+user+`"`) {
			t.Fatalf("%s isn't there: %s", user, xml)
		}
		if want == "" && strings.Contains(xml, "auth-acl") || want != "" && !strings.Contains(xml, `<param name="auth-acl" value="`+want+`"/>`) {
			t.Errorf("%s: want %q in %s", user, want, xml)
		}
	}
	check("1001", "203.0.113.0/24")
	check("d_001122334455", "203.0.113.0/24")
	check("web_1001", "")
	h.DB.Model(&ext).Update("allowed_addresses", "198.51.100.7, 2001:db8::/32")
	check("1001", "198.51.100.7/32,2001:db8::/32")
	h.DB.Model(&ext).Update("allowed_addresses", "any")
	check("1001", "")
	check("d_001122334455", "")
}
