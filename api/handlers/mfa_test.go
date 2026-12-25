package handlers

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"callsign/models"
	"callsign/utils/totp"

	"github.com/gofiber/fiber/v2"
)

// mfaApp is signInApp plus the two-step routes.
func mfaApp(t *testing.T) (*fiber.App, *Handler) {
	app, h := signInAppWith(t, func(h *Handler, api fiber.Router) {
		api.Post("/auth/mfa/verify", h.VerifyMFA)
		api.Post("/auth/extension/login", h.ExtensionLogin)
	}, func(h *Handler, p fiber.Router) {
		p.Get("/auth/mfa", h.GetMyMFA)
		p.Post("/auth/mfa/totp", h.StartTOTP)
		p.Post("/auth/mfa/totp/:id/confirm", h.ConfirmTOTP)
		p.Post("/auth/mfa/recovery-codes", h.NewMyRecoveryCodes)
		p.Post("/auth/mfa/off", h.TurnOffMyMFA)
		p.Post("/users/:id/mfa/reset", h.ResetUserMFA)
		p.Post("/extensions/:ext/mfa/reset", h.ResetExtensionMFA)
	})
	h.DB.AutoMigrate(&models.MFAFactor{}, &models.MFARecoveryCode{})
	return app, h
}

func now() string {
	c, _ := totp.Code(secretNow, totp.Step(time.Now()))
	return c
}

var secretNow string

// setUpTOTP turns two-step sign-in on for the token's account and returns
// its secret and recovery codes.
func setUpTOTP(t *testing.T, app *fiber.App, tok, password string) (string, []string) {
	t.Helper()
	code, out := call(t, app, "POST", "/api/auth/mfa/totp", tok, `{"password":"`+password+`"}`)
	if code != 200 {
		t.Fatalf("start setup: %d %v", code, out)
	}
	secret := out["secret"].(string)
	id := jsonNum(out["id"].(float64))
	c, _ := totp.Code(secret, totp.Step(time.Now()))
	code, out = call(t, app, "POST", "/api/auth/mfa/totp/"+id+"/confirm", tok, `{"code":"`+c+`"}`)
	if code != 200 {
		t.Fatalf("confirm: %d %v", code, out)
	}
	var codes []string
	for _, x := range out["recovery_codes"].([]interface{}) {
		codes = append(codes, x.(string))
	}
	return secret, codes
}

// password signs in with the password alone and returns the challenge.
func challengeFor(t *testing.T, app *fiber.App, path, body string) string {
	t.Helper()
	code, out := call(t, app, "POST", path, "", body)
	ch, _ := out["challenge"].(string)
	if code != 200 || out["mfa_required"] != true || ch == "" || out["token"] != nil {
		t.Fatalf("password step: %d %v", code, out)
	}
	return ch
}

func TestTwoStepSignIn(t *testing.T) {
	app, h := mfaApp(t)
	laptop := signIn(t, app, "/api/auth/login", "pat")
	phone := signIn(t, app, "/api/auth/login", "pat")

	// Setup asks for the password again.
	if code, _ := call(t, app, "POST", "/api/auth/mfa/totp", laptop, `{"password":"nope"}`); code != http.StatusForbidden {
		t.Fatalf("setup without the password: %d", code)
	}
	code, out := call(t, app, "POST", "/api/auth/mfa/totp", laptop, `{"password":"correct horse"}`)
	if code != 200 || !strings.HasPrefix(out["uri"].(string), "otpauth://totp/CallSign:pat@acme.test?") {
		t.Fatalf("setup: %d %v", code, out)
	}
	// A wrong code doesn't confirm it, and an unconfirmed setup doesn't
	// change sign-in.
	if code, _ := call(t, app, "POST", "/api/auth/mfa/totp/"+jsonNum(out["id"].(float64))+"/confirm", laptop, `{"code":"000000"}`); code != 400 {
		t.Fatalf("wrong confirm code: %d", code)
	}
	signIn(t, app, "/api/auth/login", "pat")

	secret, codes := setUpTOTP(t, app, laptop, "correct horse")
	secretNow = secret
	if len(codes) != 10 || len(codes[0]) != 11 || codes[0][5] != '-' {
		t.Fatalf("recovery codes: %v", codes)
	}
	// Turning it on signs the account out everywhere else.
	if code, _ := call(t, app, "GET", "/api/auth/me", phone, ""); code != 401 {
		t.Fatalf("other session after turning 2FA on: %d", code)
	}
	if code, out := call(t, app, "GET", "/api/auth/mfa", laptop, ""); code != 200 || out["enabled"] != true || out["recovery_codes_left"] != float64(10) {
		t.Fatalf("status: %d %v", code, out)
	}

	// Signing in now takes two steps.
	pw := `{"username":"pat","password":"correct horse","domain":"acme.test"}`
	ch := challengeFor(t, app, "/api/auth/login", pw)
	// The challenge isn't an access token.
	if code, _ := call(t, app, "GET", "/api/auth/me", ch, ""); code != 401 {
		t.Fatalf("challenge used as a token: %d", code)
	}
	if code, _ := call(t, app, "POST", "/api/auth/mfa/verify", "", `{"challenge":"`+ch+`","code":"123456"}`); code != 401 {
		t.Fatalf("wrong code: %d", code)
	}
	// The code from setup was already used (its step is spent); the next
	// step's code works.
	next, _ := totp.Code(secret, totp.Step(time.Now())+1)
	code, out = call(t, app, "POST", "/api/auth/mfa/verify", "", `{"challenge":"`+ch+`","code":"`+next+`"}`)
	tok, _ := out["token"].(string)
	if code != 200 || tok == "" || out["user"] == nil {
		t.Fatalf("second step: %d %v", code, out)
	}
	if code, _ := call(t, app, "GET", "/api/auth/me", tok, ""); code != 200 {
		t.Fatalf("token after two steps: %d", code)
	}
	// The same code can't be used twice.
	ch = challengeFor(t, app, "/api/auth/login", pw)
	if code, _ := call(t, app, "POST", "/api/auth/mfa/verify", "", `{"challenge":"`+ch+`","code":"`+next+`"}`); code != 401 {
		t.Fatalf("replayed code: %d", code)
	}
	var s models.AuthSession
	h.DB.Order("id DESC").Where("revoked_at IS NULL").First(&s)
	if s.Method != models.SessionPasswordTOTP {
		t.Fatalf("session method %q", s.Method)
	}

	// A recovery code works once, typed any way.
	typed := strings.ToUpper(strings.ReplaceAll(codes[3], "-", " "))
	code, out = call(t, app, "POST", "/api/auth/mfa/verify", "", `{"challenge":"`+ch+`","code":"`+typed+`"}`)
	if code != 200 || out["token"] == nil {
		t.Fatalf("recovery code: %d %v", code, out)
	}
	ch = challengeFor(t, app, "/api/auth/login", pw)
	if code, _ := call(t, app, "POST", "/api/auth/mfa/verify", "", `{"challenge":"`+ch+`","code":"`+codes[3]+`"}`); code != 401 {
		t.Fatalf("recovery code used twice: %d", code)
	}
	var audited int64
	h.DB.Model(&models.AuditLog{}).Where("resource = ? AND new_value LIKE ?", "two_step_sign_in", "%recovery code%").Count(&audited)
	if audited != 1 {
		t.Fatalf("%d audit rows for the recovery code", audited)
	}

	// New codes need the password and void the old ones.
	tok2, _ := out["token"].(string)
	code, out = call(t, app, "POST", "/api/auth/mfa/recovery-codes", tok2, `{"password":"correct horse"}`)
	if code != 200 || len(out["recovery_codes"].([]interface{})) != 10 {
		t.Fatalf("new codes: %d %v", code, out)
	}
	ch = challengeFor(t, app, "/api/auth/login", pw)
	if code, _ := call(t, app, "POST", "/api/auth/mfa/verify", "", `{"challenge":"`+ch+`","code":"`+codes[5]+`"}`); code != 401 {
		t.Fatalf("an old recovery code still works: %d", code)
	}

	// Turning it off needs the password; then sign-in is one step again.
	if code, _ := call(t, app, "POST", "/api/auth/mfa/off", tok2, `{"password":"wrong"}`); code != 403 {
		t.Fatalf("off without the password: %d", code)
	}
	if code, _ := call(t, app, "POST", "/api/auth/mfa/off", tok2, `{"password":"correct horse"}`); code != 200 {
		t.Fatalf("off: %d", code)
	}
	signIn(t, app, "/api/auth/login", "pat")
}

func TestTwoStepLimitsAndChallenges(t *testing.T) {
	app, _ := mfaApp(t)
	tok := signIn(t, app, "/api/auth/admin/login", "admin")
	secretNow, _ = setUpTOTP(t, app, tok, "correct horse")
	pw := `{"username":"admin","password":"correct horse","domain":"acme.test"}`

	// Wrong codes count with wrong passwords: after 5, even the right code
	// waits.
	for i := 0; i < 5; i++ {
		ch := challengeFor(t, app, "/api/auth/admin/login", pw)
		call(t, app, "POST", "/api/auth/mfa/verify", "", `{"challenge":"`+ch+`","code":"000000"}`)
	}
	if code, _ := call(t, app, "POST", "/api/auth/admin/login", "", pw); code != http.StatusTooManyRequests {
		t.Fatalf("password after 5 bad codes: %d", code)
	}

	// A made-up or tampered challenge is refused.
	for _, bad := range []string{"", "x.y.z", tok} {
		if code, _ := call(t, app, "POST", "/api/auth/mfa/verify", "", `{"challenge":"`+bad+`","code":"`+now()+`"}`); code != 401 {
			t.Fatalf("challenge %q: %d", bad, code)
		}
	}
}

func TestExtensionTwoStepAndAdminReset(t *testing.T) {
	app, h := mfaApp(t)
	h.DB.AutoMigrate(&models.ClientRegistration{}, &models.ModuleState{}, &models.TenantProfile{})
	ext := models.Extension{TenantID: 1, Extension: "1001", Enabled: true}
	ext.SetWebPassword("portal pass")
	if err := h.DB.Create(&ext).Error; err != nil {
		t.Fatal(err)
	}
	login := `{"extension":"1001","password":"portal pass","domain":"acme.test"}`
	code, out := call(t, app, "POST", "/api/auth/extension/login", "", login)
	etok, _ := out["token"].(string)
	if code != 200 || etok == "" {
		t.Fatalf("portal sign-in: %d %v", code, out)
	}
	secret, _ := setUpTOTP(t, app, etok, "portal pass")
	code, out = call(t, app, "POST", "/api/auth/mfa/totp", etok, `{"password":"portal pass"}`)
	if !strings.HasPrefix(out["uri"].(string), "otpauth://totp/CallSign:1001@acme.test?") {
		t.Fatalf("portal label: %v", out["uri"])
	}

	ch := challengeFor(t, app, "/api/auth/extension/login", login)
	next, _ := totp.Code(secret, totp.Step(time.Now())+1)
	code, out = call(t, app, "POST", "/api/auth/mfa/verify", "", `{"challenge":"`+ch+`","code":"`+next+`"}`)
	ex, _ := out["extension"].(map[string]interface{})
	if code != 200 || out["token"] == nil || ex == nil || ex["extension"] != "1001" {
		t.Fatalf("portal second step: %d %v", code, out)
	}
	portal := out["token"].(string)

	// The tenant admin resets it: the extension is signed out, and signs in
	// with the password alone.
	admin := signIn(t, app, "/api/auth/admin/login", "admin")
	if code, out := call(t, app, "POST", "/api/extensions/"+uitoa(ext.ID)+"/mfa/reset", admin, ""); code != 200 {
		t.Fatalf("reset: %d %v", code, out)
	}
	if code, _ := call(t, app, "GET", "/api/auth/me", portal, ""); code != 401 {
		t.Fatalf("portal session after reset: %d", code)
	}
	if code, out := call(t, app, "POST", "/api/auth/extension/login", "", login); code != 200 || out["token"] == nil {
		t.Fatalf("after reset: %d %v", code, out)
	}

	// And a user, the same way.
	pat := signIn(t, app, "/api/auth/login", "pat")
	setUpTOTP(t, app, pat, "correct horse")
	var u models.User
	h.DB.Where("username = ?", "pat").First(&u)
	if code, _ := call(t, app, "POST", "/api/users/"+uitoa(u.ID)+"/mfa/reset", admin, ""); code != 200 {
		t.Fatalf("user reset: %d", code)
	}
	signIn(t, app, "/api/auth/login", "pat")
	if models.HasMFA(h.DB, models.SubjectOfUser(&u)) || models.RecoveryCodeCount(h.DB, models.SubjectOfUser(&u)) != 0 {
		t.Fatal("reset left a factor or codes")
	}
}
