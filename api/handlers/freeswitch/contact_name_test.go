package freeswitch

import (
	"strings"
	"testing"

	"callsign/models"
	"callsign/services/xmlcache"
)

// A contact's name goes on the call before anything uses it, for each caller,
// though the number's dialplan is cached.
func TestContactNameOnCalls(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	h.Cache = xmlcache.New()
	if err := h.DB.AutoMigrate(&models.ProviderBlock{}, &models.EmergencyCall{}, &models.Gateway{}, &models.Tenant{}, &models.Contact{}); err != nil {
		t.Fatal(err)
	}
	h.DB.Create(&models.Destination{TenantID: tenant.ID, DestinationNumber: "+15551234567", Enabled: true, CallerIDNamePrefix: "Sales: ",
		DestinationType: models.DestRingGroup, DestinationTarget: "6000"})
	in := func(from string) string {
		return h.handleDialplan(&XMLCurlRequest{Section: "dialplan", Context: "public", DestinationNumber: "15551234567", CallerIDNumber: from})
	}
	if x := in("+14155550100"); strings.Contains(x, "caller_id_name=A") || strings.Contains(x, "<!--") {
		t.Fatalf("no contacts yet:\n%s", x)
	}
	h.DB.Create(&models.Contact{TenantID: tenant.ID, FirstName: "Ana: ${hostname}", LastName: "<L> & Co", Phone: "(415) 555-0100"})
	h.DB.Create(&models.Contact{TenantID: tenant.ID + 1, FirstName: "Theirs", Phone: "4155550101"})
	x := in("+14155550100")
	want := `<action application="set_profile_var" data="caller_id_name=Ana - {hostname} (L) &amp; Co"/>`
	if !strings.Contains(x, want) || strings.Index(x, want) > strings.Index(x, "effective_caller_id_name=Sales") {
		t.Errorf("no name, or too late:\n%s", x)
	}
	for _, from := range []string{"+14155550101", "", "anonymous"} {
		if x := in(from); strings.Contains(x, "set_profile_var") || strings.Contains(x, "<!--") {
			t.Errorf("%q has a name:\n%s", from, x)
		}
	}
}
