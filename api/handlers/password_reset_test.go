package handlers

import (
	"fmt"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"callsign/models"
	"callsign/services/email"

	"github.com/gofiber/fiber/v2"
)

// canMail gives the server an email server and an address.
func canMail(t *testing.T, h *Handler) *mailServer {
	t.Helper()
	smtp := startMail(t)
	h.EmailService = email.New(&email.Config{Enabled: true, SMTPHost: "127.0.0.1", SMTPPort: smtp.port,
		FromAddress: "pbx@example.test", FromName: "PBX"})
	h.Config.PublicURL = "https://pbx.example.test"
	t.Cleanup(resetMail.Wait)
	return smtp
}

var resetLink = regexp.MustCompile(`https://pbx\.example\.test/reset-password#token=([\w-]+)\s`)

// askReset asks for a reset and returns the token emailed ("" for none).
func askReset(t *testing.T, app *fiber.App, smtp *mailServer, addr string) string {
	t.Helper()
	smtp.mu.Lock()
	smtp.last = ""
	smtp.mu.Unlock()
	code, out := call(t, app, "POST", "/api/auth/password/reset", "", `{"email":"`+addr+`"}`)
	if code != 200 || out["message"] != resetSent {
		t.Fatalf("ask for %s: %d %v", addr, code, out)
	}
	resetMail.Wait()
	m := resetLink.FindStringSubmatch(smtp.mail())
	if m == nil {
		if smtp.mail() != "" {
			t.Fatalf("no link in: %s", smtp.mail())
		}
		return ""
	}
	return m[1]
}

func setByLink(t *testing.T, app *fiber.App, token, password string) (int, map[string]interface{}) {
	return call(t, app, "POST", "/api/auth/password/reset/confirm", "", fmt.Sprintf(`{"token":%q,"password":%q}`, token, password))
}

func TestPasswordResetByEmail(t *testing.T) {
	app, h, _ := ssoApp(t)
	smtp := canMail(t, h)
	old := signIn(t, app, "/api/auth/admin/login", "admin")
	try := func(pw string) int {
		code, _ := call(t, app, "POST", "/api/auth/admin/login", "", `{"username":"admin","password":"`+pw+`","domain":"acme.test"}`)
		return code
	}

	first := askReset(t, app, smtp, "admin@acme.test")
	token := askReset(t, app, smtp, " Admin@ACME.test ")
	if first == "" || token == "" || first == token {
		t.Fatal("no links")
	}
	if !strings.Contains(smtp.mail(), "To: admin@acme.test") || !strings.Contains(smtp.mail(), "account, admin.") {
		t.Fatalf("mail: %s", smtp.mail())
	}
	var stored int64
	h.DB.Model(&models.PasswordResetToken{}).Where("token = ?", token).Count(&stored)
	if stored != 0 {
		t.Fatal("the token itself is stored")
	}

	// A password that's refused doesn't use the link up.
	for _, pw := range []string{"", "short", strings.Repeat("x", 73)} {
		if code, out := setByLink(t, app, token, pw); code != 400 || out["code"] != nil {
			t.Fatalf("password of %d: %d %v", len(pw), code, out)
		}
	}
	code, out := setByLink(t, app, token, "new password")
	if code != 200 || out["username"] != "admin" || out["domain"] != "acme.test" || out["token"] != nil {
		t.Fatalf("set: %d %v", code, out)
	}
	if try("correct horse") != 401 || try("new password") != 200 {
		t.Fatal("the new password isn't the one that works")
	}
	if code, _ := call(t, app, "GET", "/api/auth/me", old, ""); code != 401 {
		t.Fatalf("old session still works: %d", code)
	}
	// Used, and the other link sent before it.
	for _, tok := range []string{token, first, "", "nonsense"} {
		if code, out := setByLink(t, app, tok, "another password"); code != 400 || out["code"] != "link_over" {
			t.Fatalf("link %q: %d %v", tok, code, out)
		}
	}
	var audit models.AuditLog
	if h.DB.Where("resource = ?", "password").First(&audit).Error != nil || audit.Username != "admin" {
		t.Fatalf("audit: %+v", audit)
	}
}

func TestPasswordResetLinksThatStopWorking(t *testing.T) {
	app, h, _ := ssoApp(t)
	smtp := canMail(t, h)
	over := func(what, token string) {
		t.Helper()
		if token == "" {
			t.Fatalf("%s: no link", what)
		}
		if code, out := setByLink(t, app, token, "new password"); code != 400 || out["code"] != "link_over" {
			t.Fatalf("%s: %d %v", what, code, out)
		}
	}

	token := askReset(t, app, smtp, "admin@acme.test")
	h.DB.Model(&models.PasswordResetToken{}).Where("1 = 1").Update("expires_at", time.Now().Add(-time.Minute))
	over("expired", token)

	token = askReset(t, app, smtp, "admin@acme.test")
	admin := signIn(t, app, "/api/auth/admin/login", "admin")
	if code, out := call(t, app, "PUT", "/api/auth/password", admin, `{"current_password":"correct horse","new_password":"changed since"}`); code != 200 {
		t.Fatalf("change: %d %v", code, out)
	}
	over("password changed since", token)

	var pat models.User
	h.DB.Where("username = ?", "pat").First(&pat)
	token = askReset(t, app, smtp, "pat@acme.test")
	if code, out := call(t, app, "PUT", fmt.Sprintf("/api/users/%d", pat.ID), admin, `{"email":"pat2@acme.test"}`); code != 200 {
		t.Fatalf("new address: %d %v", code, out)
	}
	over("address changed since", token)

	token = askReset(t, app, smtp, "pat2@acme.test")
	h.DB.Model(&pat).Update("enabled", false)
	over("account off", token)
	if askReset(t, app, smtp, "pat2@acme.test") != "" {
		t.Fatal("link for an account that's off")
	}
}

func TestPasswordResetWithSSOOnly(t *testing.T) {
	app, h, idp := ssoApp(t)
	smtp := canMail(t, h)
	token := askReset(t, app, smtp, "admin@acme.test")
	addProvider(t, app, signIn(t, app, "/api/auth/admin/login", "admin"), "/api/tenant/sso-providers", nil, idp)
	h.DB.Model(&models.Tenant{}).Where("1 = 1").Update("password_sign_in", models.PasswordSignInSSOOnly)
	var u models.User
	h.DB.Where("username = ?", "admin").First(&u)
	if !models.PasswordRefused(h.DB, &u) {
		t.Fatal("not SSO only")
	}
	if code, out := setByLink(t, app, token, "new password"); code != 403 || out["code"] != "sso_only" {
		t.Fatalf("link from before: %d %v", code, out)
	}
	if askReset(t, app, smtp, "admin@acme.test") != "" {
		t.Fatal("link with SSO only")
	}
}

func TestPasswordResetLimits(t *testing.T) {
	app, h, _ := ssoApp(t)
	smtp := canMail(t, h)
	// The same with and without an account.
	for _, addr := range []string{"admin@acme.test", "nobody@acme.test"} {
		for i := 0; i < 5; i++ {
			if got := askReset(t, app, smtp, addr); (got != "") != (addr == "admin@acme.test") {
				t.Fatalf("%s: link %q", addr, got)
			}
		}
		code, out := call(t, app, "POST", "/api/auth/password/reset", "", `{"email":"`+strings.ToUpper(addr)+`"}`)
		if msg, _ := out["error"].(string); code != 429 || !strings.HasPrefix(msg, "Too many tries.") {
			t.Fatalf("%s: %d %v", addr, code, out)
		}
	}
	// Guessing links pauses the address, good link or not.
	good := askReset(t, app, smtp, "pat@acme.test")
	last := 0
	for i := 0; i < 30 && last != 429; i++ {
		last, _ = setByLink(t, app, "guess", "new password")
	}
	if code, _ := setByLink(t, app, good, "new password"); last != 429 || code != 429 {
		t.Fatalf("guessing: %d, then %d", last, code)
	}
}

func TestPasswordResetWithoutEmail(t *testing.T) {
	app, h, _ := ssoApp(t)
	options := func() interface{} {
		_, out := call(t, app, "GET", "/api/auth/password/reset", "", "")
		return out["available"]
	}
	refused := func(what string) {
		t.Helper()
		if options() != false {
			t.Fatalf("%s: offered", what)
		}
		for _, addr := range []string{"admin@acme.test", "nobody@acme.test"} {
			if code, out := call(t, app, "POST", "/api/auth/password/reset", "", `{"email":"`+addr+`"}`); code != 503 || out["error"] != noResetEmail {
				t.Fatalf("%s, %s: %d %v", what, addr, code, out)
			}
		}
	}
	refused("nothing set up")
	canMail(t, h)
	if options() != true {
		t.Fatal("not offered")
	}
	h.Config.PublicURL = ""
	refused("no address")
}

// The link never follows the request's Host header.
func TestPasswordResetLinkAddress(t *testing.T) {
	app, h, _ := ssoApp(t)
	smtp := canMail(t, h)
	req := httptest.NewRequest("POST", "/api/auth/password/reset", strings.NewReader(`{"email":"admin@acme.test"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Host = "elsewhere.test"
	req.Header.Set("X-Forwarded-Host", "elsewhere.test")
	if _, err := app.Test(req, -1); err != nil {
		t.Fatal(err)
	}
	resetMail.Wait()
	if m := smtp.mail(); strings.Contains(m, "elsewhere") || !resetLink.MatchString(m) {
		t.Fatalf("mail: %s", m)
	}
}
