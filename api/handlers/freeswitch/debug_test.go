package freeswitch

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"callsign/models"
	"callsign/services/xmlcache"

	"github.com/gofiber/fiber/v2"
)

// A tenant sees how calls to its own numbers are answered, and nobody else's.
func TestTenantDebuggerShowsOwnNumbersOnly(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	h.Cache = xmlcache.New()
	if err := h.DB.AutoMigrate(&models.Gateway{}, &models.Tenant{}, &models.RoutingGrant{}); err != nil {
		t.Fatal(err)
	}
	h.DB.Create(&models.Destination{TenantID: tenant.ID, DestinationNumber: "+15551234567", Enabled: true, DestinationType: models.DestRingGroup, DestinationTarget: "1"})
	h.DB.Create(&models.Destination{TenantID: 2, DestinationNumber: "+15557654321", Enabled: true, DestinationType: models.DestRingGroup, DestinationTarget: "2"})

	app := fiber.New()
	app.Get("/debug", func(c *fiber.Ctx) error {
		c.Locals("tenant_id", tenant.ID)
		return h.DebugDialplanTenant(c)
	})
	see := func(number string) string {
		resp, err := app.Test(httptest.NewRequest("GET", "/debug?context=public&destination_number="+url.QueryEscape(number), nil))
		if err != nil {
			t.Fatal(err)
		}
		var out struct{ XML string }
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out.XML
	}
	if x := see("+15551234567"); !strings.Contains(x, "a.test") {
		t.Errorf("own number: %q", x)
	}
	inbound(h, "15557654321") // and nothing left by a real call either
	for _, n := range []string{"+15557654321", "15557654321", "5557654321", "+15550000000", ""} {
		if x := see(n); x != "" {
			t.Errorf("%q: %s", n, x)
		}
	}
}
