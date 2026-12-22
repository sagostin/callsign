package freeswitch

import (
	"regexp"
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

func TestCallerIDStep(t *testing.T) {
	h, _ := newDialplanTestHandler(t)
	xml := h.buildMultiDialplan(&XMLCurlRequest{Context: "a.test"})
	out := strings.Index(xml, `name="outbound_caller_id_number"`)
	sos := strings.Index(xml, `name="emergency_caller_id_number"`)
	if out < 0 || sos < out {
		t.Fatalf("caller ID step missing or emergency not last:\n%s", xml)
	}
	if !strings.Contains(xml, `data="effective_caller_id_number=${outbound_caller_id_number}"`) ||
		!strings.Contains(xml, `data="effective_caller_id_number=${emergency_caller_id_number}"`) {
		t.Fatal("caller ID step must set effective_caller_id_number")
	}
	if strings.Contains(h.buildMultiDialplan(&XMLCurlRequest{Context: "public"}), "outbound_caller_id") {
		t.Fatal("public context must not carry the caller ID step")
	}
}

func TestDirectoryWritesResolvedCallerIDs(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	h.DB.AutoMigrate(&models.Location{}, &models.SystemNumber{})
	h.DB.Model(&tenant).Update("settings", `{"fallback_caller_id":"+14155550100"}`)
	var ext models.Extension
	h.DB.Where("extension = ?", "1001").First(&ext)
	var b strings.Builder
	h.writeCallerIDs(&b, &ext)
	for _, want := range []string{`name="outbound_caller_id_number" value="+14155550100"`, `name="emergency_caller_id_number" value="+14155550100"`} {
		if !strings.Contains(b.String(), want) {
			t.Fatalf("missing %s in %s", want, b.String())
		}
	}
}

func TestOutboundRoutePatternKeepsPrefix(t *testing.T) {
	for _, c := range []struct {
		prefix          string
		min, max, strip int
		dial, want      string
	}{
		{"911", 3, 3, 0, "911", "911"},
		{"1", 11, 11, 0, "14155550100", "14155550100"},
		{"1", 11, 11, 1, "14155550100", "4155550100"},
		{"011", 10, 20, 0, "011442071234567", "011442071234567"},
		{"011", 10, 20, 3, "011442071234567", "442071234567"},
		{"", 7, 11, 0, "5551234", "5551234"},
		{"9", 8, 12, 1, "95551234", "5551234"},
		{"", 10, 10, 2, "4155550100", "55550100"},
	} {
		re := regexp.MustCompile(outboundRoutePattern(c.prefix, c.min, c.max, c.strip))
		m := re.FindStringSubmatch(c.dial)
		if m == nil || m[1] != c.want {
			t.Errorf("%+v: pattern %s gave %v, want %s", c, re, m, c.want)
		}
	}
	if regexp.MustCompile(outboundRoutePattern("911", 3, 3, 0)).MatchString("9110") {
		t.Error("911 route must not match longer numbers")
	}
}
