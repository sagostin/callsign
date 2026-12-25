package handlers

import (
	"encoding/json"
	"testing"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/utils/totp"

	"github.com/gofiber/fiber/v2"
)

// require sets require_two_step for the test tenant (id 1), or the system
// admin setting when tenant is 0.
func require(t *testing.T, h *Handler, tenant uint, value string) {
	t.Helper()
	scope, key := models.SettingScopeTenant, models.SetSIRequireTwoStep
	if tenant == 0 {
		scope, key = models.SettingScopeSystem, models.SetSIRequireTwoStepSystemAdmins
	}
	if err := models.SetSettingValue(h.DB, scope, tenant, models.SettingsSignIn, key,
		models.SettingSet{Value: json.RawMessage(value)}); err != nil {
		t.Fatal(err)
	}
}

func requireApp(t *testing.T) (*fiber.App, *Handler) {
	app, h := mfaApp(t)
	h.DB.AutoMigrate(&models.TenantProfile{}, &models.ClientRegistration{}, &models.ModuleState{})
	return app, h
}

func TestRequiredTwoStepSetupOnly(t *testing.T) {
	app, h := requireApp(t)
	require(t, h, 1, `"admins"`)

	// A plain user isn't covered.
	code, out := call(t, app, "POST", "/api/auth/login", "", `{"username":"pat","password":"correct horse","domain":"acme.test"}`)
	if code != 200 || out["two_step_setup_required"] != false {
		t.Fatalf("user sign-in: %d %v", code, out)
	}

	// The tenant admin gets a setup-only session.
	code, out = call(t, app, "POST", "/api/auth/admin/login", "", `{"username":"admin","password":"correct horse","domain":"acme.test"}`)
	tok, _ := out["token"].(string)
	if code != 200 || tok == "" || out["two_step_setup_required"] != true {
		t.Fatalf("admin sign-in: %d %v", code, out)
	}
	// (The test app's /auth/me answers with the token's claims.)
	if code, out := call(t, app, "GET", "/api/auth/me", tok, ""); code != 200 || out["setup"] != true {
		t.Fatalf("/auth/me in setup: %d %v", code, out)
	}
	// Anything else is refused with the setup code.
	code, out = call(t, app, "GET", "/api/auth/sessions", tok, "")
	if code != 403 || out["code"] != middleware.SetupRequiredCode {
		t.Fatalf("other route in setup: %d %v", code, out)
	}
	// So are sockets.
	if _, err := h.Auth.VerifyToken(tok); err != middleware.ErrSetupOnly {
		t.Fatalf("socket check of a setup token: %v", err)
	}

	// Setting up works from the setup-only session.
	secret, codes := setUpTOTP(t, app, tok, "correct horse")
	if len(codes) != 10 {
		t.Fatalf("recovery codes: %v", codes)
	}
	// The session renews into a full one.
	code, out = call(t, app, "POST", "/api/auth/refresh", tok, "")
	full, _ := out["token"].(string)
	if code != 200 || full == "" {
		t.Fatalf("refresh after setup: %d %v", code, out)
	}
	if code, _ := call(t, app, "GET", "/api/auth/sessions", full, ""); code != 200 {
		t.Fatalf("full session after setup: %d", code)
	}

	// Next time it's two steps, and the session is full from the start.
	ch := challengeFor(t, app, "/api/auth/admin/login", `{"username":"admin","password":"correct horse","domain":"acme.test"}`)
	next, _ := totp.Code(secret, totp.Step(time.Now())+1)
	code, out = call(t, app, "POST", "/api/auth/mfa/verify", "", `{"challenge":"`+ch+`","code":"`+next+`"}`)
	if code != 200 || out["two_step_setup_required"] != false {
		t.Fatalf("second step: %d %v", code, out)
	}
	if code, _ := call(t, app, "GET", "/api/auth/sessions", out["token"].(string), ""); code != 200 {
		t.Fatalf("session after two steps: %d", code)
	}
}

func TestRequirementTurnedOffFreesSetupSessions(t *testing.T) {
	app, h := requireApp(t)
	require(t, h, 1, `"everyone"`)
	tok := signIn(t, app, "/api/auth/login", "pat")
	if code, _ := call(t, app, "GET", "/api/auth/sessions", tok, ""); code != 403 {
		t.Fatalf("setup session: %d", code)
	}
	require(t, h, 1, `"off"`)
	code, out := call(t, app, "POST", "/api/auth/refresh", tok, "")
	if code != 200 {
		t.Fatalf("refresh: %d %v", code, out)
	}
	if code, _ := call(t, app, "GET", "/api/auth/sessions", out["token"].(string), ""); code != 200 {
		t.Fatalf("after the requirement was turned off: %d", code)
	}
}

func TestRequiredTwoStepPortalAndSystemAdmins(t *testing.T) {
	app, h := requireApp(t)
	ext := models.Extension{TenantID: 1, Extension: "1001", Enabled: true}
	ext.SetWebPassword("portal pass")
	h.DB.Create(&ext)

	// "everyone" covers the portal: no SIP credentials until it's set up.
	require(t, h, 1, `"everyone"`)
	code, out := call(t, app, "POST", "/api/auth/extension/login", "", `{"extension":"1001","password":"portal pass","domain":"acme.test"}`)
	if code != 200 || out["two_step_setup_required"] != true || out["sip_password"] != nil || out["softphone_enabled"] != false {
		t.Fatalf("portal sign-in in setup: %d %v", code, out)
	}
	var regs int64
	h.DB.Model(&models.ClientRegistration{}).Count(&regs)
	if regs != 0 {
		t.Fatal("a setup-only portal sign-in provisioned SIP credentials")
	}

	// The checklist counts who hasn't set it up: one admin, and pat and
	// the extension.
	admins, others := models.TwoStepMissing(h.DB, 1, models.TwoStepEveryone)
	if admins != 1 || others != 2 {
		t.Fatalf("missing: %d admins, %d others", admins, others)
	}
	pat := signIn(t, app, "/api/auth/login", "pat")
	setUpTOTP(t, app, pat, "correct horse")
	if admins, others = models.TwoStepMissing(h.DB, 1, models.TwoStepEveryone); admins != 1 || others != 1 {
		t.Fatalf("after pat: %d admins, %d others", admins, others)
	}

	// System admins follow the system setting, not the tenant's.
	root := models.User{Username: "root", Email: "root@x.test", Role: models.RoleSystemAdmin, Enabled: true}
	root.SetPassword("correct horse")
	h.DB.Create(&root)
	if models.NeedsTwoStepSetup(h.DB, &root, nil) {
		t.Fatal("system admin covered by a tenant setting")
	}
	require(t, h, 0, `true`)
	if !models.NeedsTwoStepSetup(h.DB, &root, nil) {
		t.Fatal("system admin not covered by the system setting")
	}
}

func TestNewInstallRequiresTwoStepForSystemAdmins(t *testing.T) {
	db := newTestDB(t, &models.User{}, &models.SettingValue{}, &models.MFAFactor{})
	if err := models.SeedDefaultAdmin(db); err != nil {
		t.Fatal(err)
	}
	var admin models.User
	db.First(&admin)
	if !models.NeedsTwoStepSetup(db, &admin, nil) {
		t.Fatal("a new install doesn't require two-step sign-in for its system admin")
	}
}

func TestUpgradeDoesntRequireTwoStep(t *testing.T) {
	// An upgrade (users already there) doesn't change it.
	db2 := newTestDB(t, &models.User{}, &models.SettingValue{}, &models.MFAFactor{})
	db2.Create(&models.User{Username: "old", Email: "old@x.test", Role: models.RoleSystemAdmin, Enabled: true})
	models.SeedDefaultAdmin(db2)
	var old models.User
	db2.First(&old)
	if models.NeedsTwoStepSetup(db2, &old, nil) {
		t.Fatal("an upgrade started requiring two-step sign-in")
	}
}
