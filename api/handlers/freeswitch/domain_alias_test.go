package freeswitch

import (
	"strings"
	"testing"

	"callsign/models"
)

// The internal profile's <domain name="all" alias="true"> aliases every
// domain in the purpose=gateways answer; each enabled tenant must be there.
func TestGatewaysAnswerListsTenantDomains(t *testing.T) {
	h, _ := newDialplanTestHandler(t) // tenants a.test and b.test
	h.DB.Create(&models.Tenant{Name: "Off", Domain: "off.test", Enabled: true})
	h.DB.Model(&models.Tenant{}).Where("domain = ?", "off.test").Update("enabled", false)
	if err := h.DB.AutoMigrate(&models.Gateway{}, &models.Tenant{}, &models.RoutingGrant{}); err != nil {
		t.Fatal(err)
	}
	out := h.handleDirectoryGateways(&XMLCurlRequest{Profile: "internal"})
	for _, d := range []string{"a.test", "b.test"} {
		if strings.Count(out, `<domain name="`+d+`">`) != 1 {
			t.Errorf("%s missing or repeated:\n%s", d, out)
		}
	}
	if strings.Contains(out, "off.test") {
		t.Error("disabled tenant listed")
	}
	if !strings.HasSuffix(strings.TrimSpace(out), "</document>") || strings.Count(out, "<section") != 1 {
		t.Errorf("malformed:\n%s", out)
	}
}
