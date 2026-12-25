package freeswitch

import (
	"strings"
	"testing"

	"callsign/models"
)

// A phone may sign in with the extension's number alias. The digest is
// over the user name it sent, so the directory must hash the alias then,
// and calls to the extension must ring phones registered as the alias.
func TestDirectoryNumberAlias(t *testing.T) {
	h, tenant := newDialplanTestHandler(t) // 1001@a.test, password x
	if err := h.DB.AutoMigrate(&models.Device{}, &models.DeviceLine{}, &models.ClientRegistration{},
		&models.ModuleState{}, &models.SettingValue{}, &models.TenantProfile{}); err != nil {
		t.Fatal(err)
	}
	h.DB.Model(&models.Extension{}).Where("tenant_id = ? AND extension = ?", tenant.ID, "1001").Update("number_alias", "2001")

	var ext models.Extension
	h.DB.Where("extension = ?", "1001").First(&ext)

	asAlias := h.buildDirectoryXML(&ext, &XMLCurlRequest{User: "2001", Domain: "a.test"})
	if !strings.Contains(asAlias, `a1-hash" value="`+generateA1Hash("2001", "a.test", "x")+`"`) {
		t.Errorf("alias sign-in not hashed with the alias:\n%s", asAlias)
	}
	if !strings.Contains(asAlias, `<user id="1001" number-alias="2001"`) {
		t.Errorf("user entry lacks number-alias:\n%s", asAlias)
	}
	if !strings.Contains(asAlias, "sofia_contact(1001@a.test)") || !strings.Contains(asAlias, "sofia_contact(2001@a.test)") {
		t.Errorf("dial string doesn't ring both registrations:\n%s", asAlias)
	}

	asExt := h.buildDirectoryXML(&ext, &XMLCurlRequest{User: "1001", Domain: "a.test"})
	if !strings.Contains(asExt, `a1-hash" value="`+generateA1Hash("1001", "a.test", "x")+`"`) {
		t.Errorf("sign-in as the extension not hashed with it:\n%s", asExt)
	}
}
