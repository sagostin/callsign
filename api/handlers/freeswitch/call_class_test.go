package freeswitch

import (
	"regexp"
	"strings"
	"testing"

	"callsign/models"
)

func TestOutboundRoutesCheckCallClass(t *testing.T) {
	h, _ := newDialplanTestHandler(t)
	h.DB.AutoMigrate(&models.DefaultOutboundRoute{}, &models.Gateway{}, &models.Tenant{}, &models.RoutingGrant{}, &models.ExtensionProfile{})
	gw := models.Gateway{GatewayName: "carrier", Enabled: true}
	h.DB.Create(&gw)
	h.DB.Create(&models.DefaultOutboundRoute{Name: "premium", GatewayID: gw.ID, DigitPrefix: "+1900", DigitMin: 11, DigitMax: 11, TollAllow: "premium", Enabled: true})
	h.DB.Create(&models.DefaultOutboundRoute{Name: "intl", GatewayID: gw.ID, DigitPrefix: "+", DigitMin: 8, DigitMax: 15, TollAllow: "international", Enabled: true})
	h.DB.Create(&models.DefaultOutboundRoute{Name: "e911", GatewayID: gw.ID, DigitPrefix: "911", DigitMin: 3, DigitMax: 3, TollAllow: "emergency", Enabled: true})
	req := &XMLCurlRequest{Context: "a.test"}

	to := func(number string) string {
		return h.buildOutboundRoute(&XMLCurlRequest{Context: "a.test", DestinationNumber: number})
	}
	prem := to("+19005550100")
	if !strings.Contains(prem, `field="${toll_allow}"`) || !strings.Contains(prem, `data="OUTGOING_CALL_BARRED"`) {
		t.Fatalf("premium route must check toll_allow:\n%s", prem)
	}
	if strings.Index(prem, "toll_allow") > strings.Index(prem, `application="bridge"`) {
		t.Fatal("the check must come before the bridge")
	}
	if !strings.Contains(prem, `data="callsign_route_class=premium"`) {
		t.Fatal("the route's class must be set for the call record")
	}
	// International is decided by the number and the tenant's country (the
	// guard), not by the route, which serves tenants in every country.
	if intl := strings.ReplaceAll(to("+442071234567"), ";international;", ""); strings.Contains(intl, "international") || !strings.Contains(intl, `expression="^(?!none$)"`) {
		t.Fatalf("international route must only bar outbound-off callers (the guard decides the rest):\n%s", intl)
	}
	// Only the first matching route is tried, and it ends the call.
	if strings.Count(prem, `application="bridge"`) != 1 || strings.Contains(prem, "outbound_intl") ||
		strings.Index(prem, `application="hangup" data="${originate_disposition}"`) < strings.Index(prem, `application="bridge"`) {
		t.Fatalf("one route, ending the call after its bridge:\n%s", prem)
	}
	if e := to("911"); strings.Contains(e, "toll_allow") {
		t.Fatalf("emergency route must not be restricted:\n%s", e)
	}

	// Every tenant context starts with translation, then the number guard;
	// public has neither.
	multi := h.buildMultiDialplan(req)
	if !strings.Contains(multi, "call_class_guard_outbound") {
		t.Fatal("tenant context needs the call class guard")
	}
	tr := strings.Index(multi, `data="+1$1 XML a.test"`)
	if tr < 0 || tr > strings.Index(multi, "call_class_guard_outbound") {
		t.Fatalf("tenant context must translate to E.164 before the guard:\n%s", multi[:min(len(multi), 1500)])
	}
	if !strings.Contains(multi, `expression="^(011|\+(?!1))"`) {
		t.Fatal("US tenant: international is 011 or a country code other than 1")
	}
	if p := h.buildMultiDialplan(&XMLCurlRequest{Context: "public"}); strings.Contains(p, "call_class_guard") || strings.Contains(p, "number_translation") {
		t.Fatal("public context must not carry the guard")
	}
}

func TestDirectoryUsesProfileCallClasses(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	h.DB.AutoMigrate(&models.ExtensionProfile{}, &models.ClassOfService{})
	on := true
	inside := models.ClassOfService{TenantID: tenant.ID, Key: "internal_only", Name: "Internal", TollAllow: models.TollNone, Tags: []string{}}
	h.DB.Create(&inside)
	p := models.ExtensionProfile{TenantID: tenant.ID, Name: "Lobby", ClassOfServiceID: &inside.ID, Permissions: models.ExtensionPermissions{Recording: &on}}
	h.DB.Create(&p)
	var ext models.Extension
	h.DB.Where("extension = ?", "1001").First(&ext)
	ext.ProfileID = &p.ID
	ext.TollAllow = "" // the profile wins

	var b strings.Builder
	h.writeTollAllow(&b, &ext)
	if !strings.Contains(b.String(), `name="toll_allow" value="none"`) {
		t.Fatalf("profile with internal calls only: %s", b.String())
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
		// + routes: lengths count digits; strip counts the + as one.
		{"+1", 11, 11, 0, "+14155550100", "+14155550100"},
		{"+1", 11, 11, 1, "+14155550100", "14155550100"},
		{"+1", 11, 11, 2, "+14155550100", "4155550100"},
		{"+", 8, 15, 0, "+442071234567", "+442071234567"},
		{"+", 8, 15, 1, "+442071234567", "442071234567"},
		{"+44", 11, 13, 3, "+442071234567", "2071234567"},
	} {
		re := regexp.MustCompile(models.RoutePattern(c.prefix, c.min, c.max, c.strip))
		m := re.FindStringSubmatch(c.dial)
		if m == nil || m[1] != c.want {
			t.Errorf("%+v: pattern %s gave %v, want %s", c, re, m, c.want)
		}
	}
	if regexp.MustCompile(models.RoutePattern("911", 3, 3, 0)).MatchString("9110") {
		t.Error("911 route must not match longer numbers")
	}
	if regexp.MustCompile(models.RoutePattern("", 7, 11, 0)).MatchString("+14155550100") {
		t.Error("a route without + must not match E.164 numbers")
	}
	if regexp.MustCompile(models.RoutePattern("+1", 11, 11, 0)).MatchString("+1415555010") {
		t.Error("+1 route must check the length")
	}
}
