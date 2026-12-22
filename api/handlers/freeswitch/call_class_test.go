package freeswitch

import (
	"strings"
	"testing"

	"callsign/models"
)

func TestOutboundRoutesCheckCallClass(t *testing.T) {
	h, _ := newDialplanTestHandler(t)
	h.DB.AutoMigrate(&models.DefaultOutboundRoute{}, &models.Gateway{}, &models.ExtensionProfile{})
	gw := models.Gateway{GatewayName: "carrier", Enabled: true}
	h.DB.Create(&gw)
	h.DB.Create(&models.DefaultOutboundRoute{Name: "intl", GatewayID: gw.ID, DigitPrefix: "011", DigitMin: 10, DigitMax: 20, TollAllow: "international", Enabled: true})
	h.DB.Create(&models.DefaultOutboundRoute{Name: "e911", GatewayID: gw.ID, DigitPrefix: "911", DigitMin: 3, DigitMax: 3, TollAllow: "emergency", Enabled: true})
	req := &XMLCurlRequest{Context: "a.test"}

	xml := h.buildOutboundRouteDialplans(req)
	intl := xml[strings.Index(xml, `name="outbound_intl"`):strings.Index(xml, `name="outbound_e911"`)]
	if !strings.Contains(intl, `field="${toll_allow}"`) || !strings.Contains(intl, `data="OUTGOING_CALL_BARRED"`) {
		t.Fatalf("international route must check toll_allow:\n%s", intl)
	}
	if strings.Index(intl, "toll_allow") > strings.Index(intl, `application="bridge"`) {
		t.Fatal("the check must come before the bridge")
	}
	if e := xml[strings.Index(xml, `name="outbound_e911"`):]; strings.Contains(e, "toll_allow") {
		t.Fatalf("emergency route must not be restricted:\n%s", e)
	}

	// Every tenant context starts with the number guard; public doesn't.
	if !strings.Contains(h.buildMultiDialplan(req), "call_class_guard_outbound") {
		t.Fatal("tenant context needs the call class guard")
	}
	if strings.Contains(h.buildMultiDialplan(&XMLCurlRequest{Context: "public"}), "call_class_guard") {
		t.Fatal("public context must not carry the guard")
	}
}

func TestDirectoryUsesProfileCallClasses(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	h.DB.AutoMigrate(&models.ExtensionProfile{})
	p := models.ExtensionProfile{TenantID: tenant.ID, Name: "Lobby", Permissions: models.ExtensionPermissions{Outbound: false, Recording: true}}
	h.DB.Create(&p)
	var ext models.Extension
	h.DB.Where("extension = ?", "1001").First(&ext)
	ext.ProfileID = &p.ID
	ext.TollAllow = "" // the profile wins

	var b strings.Builder
	h.writeTollAllow(&b, &ext)
	if !strings.Contains(b.String(), `name="toll_allow" value="none"`) {
		t.Fatalf("profile with outbound off: %s", b.String())
	}
	ext.ProfileID = nil
	b.Reset()
	h.writeTollAllow(&b, &ext)
	if b.String() != "" {
		t.Fatalf("no restriction should write nothing: %q", b.String())
	}
}
