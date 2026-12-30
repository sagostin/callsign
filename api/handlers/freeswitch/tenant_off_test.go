package freeswitch

import (
	"strings"
	"testing"
	"time"

	"callsign/models"
)

// A tenant that is turned off: outside numbers are refused before any stored
// dial plan, bridges out are gone, and its extensions still reach each other.
func TestTenantOffDialplan(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	if err := h.DB.AutoMigrate(&models.Bridge{}, &models.Dialplan{}, &models.DialplanDetail{}, &models.EmergencyCall{}); err != nil {
		t.Fatal(err)
	}
	h.DB.Create(&models.Bridge{TenantID: &tenant.ID, Name: "Partner", Extension: "7000", Enabled: true,
		Address: "desk@partner.example", RingSeconds: 30})
	h.DB.Create(&models.Dialplan{DialplanName: "raw", DialplanContext: "global", Enabled: true, DialplanXML: `<extension name="raw_plan"/>`})
	h.DB.Create(&models.Destination{TenantID: tenant.ID, DestinationNumber: "+15551234567", Enabled: true, DestinationType: models.DestRingGroup, DestinationTarget: "1"})
	plan := func(domain string) string {
		return h.buildMultiDialplan(&XMLCurlRequest{Context: domain, DestinationNumber: "1001"})
	}
	if x := plan("a.test"); strings.Contains(x, "tenant_off_guard") || !strings.Contains(x, `name="bridge_`) {
		t.Fatal("while on:", x)
	}
	h.DB.Model(&tenant).Update("enabled", false)
	x := plan("a.test")
	guard, raw := strings.Index(x, "tenant_off_guard"), strings.Index(x, "raw_plan")
	if guard < 0 || raw < guard || strings.Contains(x, `name="bridge_`) || !strings.Contains(x, "1001") {
		t.Error("while off:", x)
	}
	if strings.Contains(plan("b.test"), "tenant_off_guard") {
		t.Error("another tenant is held too")
	}

	if inbound(h, "15551234567") != "" {
		t.Error("a call from outside got in")
	}
	h.DB.Create(&models.EmergencyCall{TenantID: tenant.ID, CallID: "a", Number: "911", StartedAt: time.Now().Add(-10 * time.Minute)})
	if inbound(h, "15551234567") == "" {
		t.Error("emergency services can't call back")
	}
}
