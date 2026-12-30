package handlers

import (
	"testing"

	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// An extension signs in on a portal address that isn't its tenant's with
// its full address, 1001@acme.test; without one it's told how. Its
// softphone registers under its own tenant's domain.
func TestExtensionSignInAddress(t *testing.T) {
	app, h := signInAppWith(t, func(h *Handler, api fiber.Router) {
		api.Post("/auth/extension/login", h.ExtensionLogin)
	}, func(h *Handler, p fiber.Router) {
		p.Get("/extension/portal/webrtc-config", h.GetWebRTCConfig)
	})
	h.DB.AutoMigrate(&models.ClientRegistration{}, &models.ModuleState{}, &models.TenantProfile{})
	h.Config.SIPWssURL, h.Config.SIPDomain = "wss://pbx.example:7443", "fallback.example"
	ext := models.Extension{TenantID: 1, Extension: "1001", Enabled: true}
	ext.SetWebPassword("portal pass")
	if err := h.DB.Create(&ext).Error; err != nil {
		t.Fatal(err)
	}
	login := func(extension, domain string) (int, map[string]interface{}) {
		return call(t, app, "POST", "/api/auth/extension/login", "",
			`{"extension":"`+extension+`","password":"portal pass","domain":"`+domain+`"}`)
	}

	// The test request's host, example.com, is no tenant's; nor is a local one.
	for _, d := range []string{"", "127.0.0.1", "portal.msp.example"} {
		if code, out := login("1001", d); code != 400 || out["code"] != "domain_required" {
			t.Fatalf("domain %q: %d %v", d, code, out)
		}
	}
	// The full address works, whatever the portal's address.
	code, out := login(" 1001@ACME.test ", "portal.msp.example")
	tok, _ := out["token"].(string)
	if code != 200 || tok == "" || out["sip_domain"] != "acme.test" {
		t.Fatalf("full address: %d %v", code, out)
	}
	// A typed domain that isn't a tenant's is just wrong credentials.
	if code, out := login("1001@nobody.test", ""); code != 401 {
		t.Fatalf("unknown typed domain: %d %v", code, out)
	}
	// The tenant's own address still works on its own.
	if code, _ := login("1001", "acme.test"); code != 200 {
		t.Fatalf("tenant domain: %d", code)
	}

	// The softphone's config names the tenant's domain, not SIP_DOMAIN.
	if code, out := call(t, app, "GET", "/api/extension/portal/webrtc-config", tok, ""); code != 200 ||
		out["sip_domain"] != "acme.test" || out["enabled"] != true {
		t.Fatalf("webrtc config: %d %v", code, out)
	}
	// With no address of its own set, it's the website's.
	h.Config.SIPWssURL = ""
	if _, out := call(t, app, "GET", "/api/extension/portal/webrtc-config", tok, ""); out["wss_url"] != "/sip" || out["enabled"] != true {
		t.Fatalf("webrtc config by default: %v", out)
	}
}
