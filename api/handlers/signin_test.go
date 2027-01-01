package handlers

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"callsign/config"
	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// signInApp is the sign-in routes as the router mounts them.
func signInApp(t *testing.T) (*fiber.App, *Handler) {
	return signInAppWith(t, nil, nil)
}

// signInAppWith also mounts more public and signed-in routes: public ones
// must come before the signed-in group's middleware.
func signInAppWith(t *testing.T, public, protected func(h *Handler, r fiber.Router)) (*fiber.App, *Handler) {
	t.Helper()
	db := newTestDB(t, &models.Tenant{}, &models.User{}, &models.Extension{}, &models.AuthSession{},
		&models.AuditLog{}, &models.SettingValue{})
	h := NewHandler(db, &config.Config{JWTSecret: strings.Repeat("s", 32)})
	tenant := models.Tenant{Name: "Acme", Domain: "acme.test", Enabled: true}
	if err := db.Create(&tenant).Error; err != nil {
		t.Fatal(err)
	}
	for _, u := range []struct {
		name string
		role models.UserRole
	}{{"admin", models.RoleTenantAdmin}, {"pat", models.RoleUser}} {
		user := models.User{Username: u.name, Email: u.name + "@acme.test", Role: u.role, TenantID: &tenant.ID, Enabled: true}
		user.SetPassword("correct horse")
		if err := db.Create(&user).Error; err != nil {
			t.Fatal(err)
		}
	}
	app := fiber.New()
	api := app.Group("/api")
	api.Post("/auth/login", h.Login)
	api.Post("/auth/admin/login", h.AdminLogin)
	api.Post("/auth/refresh", h.RefreshToken)
	if public != nil {
		public(h, api)
	}
	p := api.Group("", h.Auth.RequireAuth(), func(c *fiber.Ctx) error {
		if id, ok := c.Locals("tenant_id").(uint); ok {
			c.Locals("scoped_tenant_id", id)
		}
		return c.Next()
	})
	p.Get("/auth/me", func(c *fiber.Ctx) error { return c.JSON(middleware.GetClaims(c)) })
	p.Post("/auth/logout", h.Logout)
	p.Put("/auth/password", h.ChangePassword)
	p.Get("/auth/sessions", h.ListMySessions)
	p.Delete("/auth/sessions/:id", h.EndMySession)
	p.Post("/auth/sessions/end-others", h.EndMyOtherSessions)
	p.Put("/users/:id", h.UpdateUser)
	p.Post("/users/:id/sessions/end", h.EndUserSessions)
	if protected != nil {
		protected(h, p)
	}
	return app, h
}

func call(t *testing.T, app *fiber.App, method, path, token, body string) (int, map[string]interface{}) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "TestBrowser/1.0")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	var out map[string]interface{}
	json.Unmarshal(b, &out)
	return resp.StatusCode, out
}

func signIn(t *testing.T, app *fiber.App, path, name string) string {
	t.Helper()
	code, out := call(t, app, "POST", path, "", `{"username":"`+name+`","password":"correct horse","domain":"acme.test"}`)
	tok, _ := out["token"].(string)
	if code != 200 || tok == "" {
		t.Fatalf("sign in as %s: %d %v", name, code, out)
	}
	return tok
}

func TestSignInSessions(t *testing.T) {
	app, h := signInApp(t)
	laptop := signIn(t, app, "/api/auth/login", "pat")
	phone := signIn(t, app, "/api/auth/login", "pat")

	code, out := call(t, app, "GET", "/api/auth/sessions", laptop, "")
	list, _ := out["data"].([]interface{})
	if code != 200 || len(list) != 2 {
		t.Fatalf("sessions: %d %v", code, out)
	}
	var current, other float64
	for _, x := range list {
		s := x.(map[string]interface{})
		if s["user_agent"] != "TestBrowser/1.0" || s["method"] != "password" {
			t.Fatalf("session row: %v", s)
		}
		if s["current"] == true {
			current = s["id"].(float64)
		} else {
			other = s["id"].(float64)
		}
	}
	if current == 0 || other == 0 {
		t.Fatalf("current and other: %v", list)
	}

	// Refresh is public and gives a working token.
	code, out = call(t, app, "POST", "/api/auth/refresh", laptop, "")
	if code != 200 || out["token"] == "" {
		t.Fatalf("refresh: %d %v", code, out)
	}
	laptop = out["token"].(string)

	// Ending the phone's session from the laptop.
	if code, _ := call(t, app, "DELETE", "/api/auth/sessions/"+ftoa(other), laptop, ""); code != 200 {
		t.Fatalf("end other: %d", code)
	}
	if code, _ := call(t, app, "GET", "/api/auth/me", phone, ""); code != 401 {
		t.Fatalf("the ended session still works: %d", code)
	}
	if code, _ := call(t, app, "POST", "/api/auth/refresh", phone, ""); code != 401 {
		t.Fatalf("the ended session refreshes: %d", code)
	}

	// A password change keeps this session and ends the rest.
	tablet := signIn(t, app, "/api/auth/login", "pat")
	if code, out := call(t, app, "PUT", "/api/auth/password", laptop, `{"current_password":"correct horse","new_password":"battery staple"}`); code != 200 {
		t.Fatalf("password: %d %v", code, out)
	}
	if code, _ := call(t, app, "GET", "/api/auth/me", tablet, ""); code != 401 {
		t.Fatalf("another session survived a password change: %d", code)
	}
	if code, _ := call(t, app, "GET", "/api/auth/me", laptop, ""); code != 200 {
		t.Fatalf("the session that changed it was ended: %d", code)
	}

	// Signing out ends this one.
	call(t, app, "POST", "/api/auth/logout", laptop, "")
	if code, _ := call(t, app, "GET", "/api/auth/me", laptop, ""); code != 401 {
		t.Fatalf("signed-out token still works: %d", code)
	}
	var logins int64
	h.DB.Model(&models.AuditLog{}).Where("action = ? AND success = ?", models.AuditActionLogin, true).Count(&logins)
	if logins != 3 {
		t.Fatalf("%d audited sign-ins", logins)
	}
}

func TestAdminEndsSessions(t *testing.T) {
	app, h := signInApp(t)
	admin := signIn(t, app, "/api/auth/admin/login", "admin")
	pat := signIn(t, app, "/api/auth/login", "pat")
	var u models.User
	h.DB.Where("username = ?", "pat").First(&u)
	id := uitoa(u.ID)

	// Sign out everywhere.
	if code, out := call(t, app, "POST", "/api/users/"+id+"/sessions/end", admin, ""); code != 200 || out["ended"] != float64(1) {
		t.Fatalf("end user sessions: %d %v", code, out)
	}
	if code, _ := call(t, app, "GET", "/api/auth/me", pat, ""); code != 401 {
		t.Fatalf("after sign-out everywhere: %d", code)
	}

	// A role change ends sessions; so does turning the account off, which
	// also stops it signing in.
	pat = signIn(t, app, "/api/auth/login", "pat")
	if code, out := call(t, app, "PUT", "/api/users/"+id, admin, `{"role":"tenant_admin"}`); code != 200 {
		t.Fatalf("role change: %d %v", code, out)
	}
	if code, _ := call(t, app, "GET", "/api/auth/me", pat, ""); code != 401 {
		t.Fatalf("after a role change: %d", code)
	}
	pat = signIn(t, app, "/api/auth/login", "pat")
	call(t, app, "PUT", "/api/users/"+id, admin, `{"first_name":"Pat"}`)
	if code, _ := call(t, app, "GET", "/api/auth/me", pat, ""); code != 200 {
		t.Fatalf("a name change ended the session: %d", code)
	}
	call(t, app, "PUT", "/api/users/"+id, admin, `{"enabled":false}`)
	if code, _ := call(t, app, "GET", "/api/auth/me", pat, ""); code != 401 {
		t.Fatalf("after turning the account off: %d", code)
	}
	code, out := call(t, app, "POST", "/api/auth/login", "", `{"username":"pat","password":"correct horse","domain":"acme.test"}`)
	if code != 403 || !strings.Contains(out["error"].(string), "turned off") {
		t.Fatalf("turned-off sign-in: %d %v", code, out)
	}

	// An admin can't turn themselves off.
	var me models.User
	h.DB.Where("username = ?", "admin").First(&me)
	if code, _ := call(t, app, "PUT", "/api/users/"+uitoa(me.ID), admin, `{"enabled":false}`); code != 400 {
		t.Fatalf("turning yourself off: %d", code)
	}
}

func TestSignInLimits(t *testing.T) {
	app, _ := signInApp(t)
	wrong := `{"username":"pat","password":"guess","domain":"acme.test"}`
	for i := 1; i <= 5; i++ {
		if code, _ := call(t, app, "POST", "/api/auth/login", "", wrong); code != 401 {
			t.Fatalf("attempt %d: %d", i, code)
		}
	}
	// Even the right password waits now, and so would a name that
	// doesn't exist: the answer says nothing about the account.
	code, out := call(t, app, "POST", "/api/auth/login", "", `{"username":"pat","password":"correct horse","domain":"acme.test"}`)
	if msg, _ := out["error"].(string); code != http.StatusTooManyRequests || !strings.Contains(msg, "Try again in") {
		t.Fatalf("after 5 failures: %d %v", code, out)
	}
	for i := 1; i <= 5; i++ {
		call(t, app, "POST", "/api/auth/login", "", `{"username":"nobody","password":"x","domain":"acme.test"}`)
	}
	if code, _ := call(t, app, "POST", "/api/auth/login", "", `{"username":"nobody","password":"x","domain":"acme.test"}`); code != http.StatusTooManyRequests {
		t.Fatalf("unknown name after 5 failures: %d", code)
	}
	// The admin sign-in counts separately, and another account is fine.
	signIn(t, app, "/api/auth/admin/login", "admin")
}

func uitoa(v uint) string   { return jsonNum(float64(v)) }
func ftoa(v float64) string { return jsonNum(v) }
func jsonNum(v float64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// People changing their own password follow the same rule as new ones do.
func TestOwnPasswordLength(t *testing.T) {
	app, h := signInAppWith(t, nil, func(h *Handler, p fiber.Router) {
		p.Put("/extension/portal/password", h.ChangeExtensionPassword)
	})
	var pat models.User
	h.DB.Where("username = ?", "pat").First(&pat)
	ext := models.Extension{Extension: "101", TenantID: *pat.TenantID, UserID: &pat.ID, Enabled: true}
	ext.SetWebPassword("correct horse")
	if err := h.DB.Create(&ext).Error; err != nil {
		t.Fatal(err)
	}
	tok := signIn(t, app, "/api/auth/login", "pat")
	for _, path := range []string{"/api/auth/password", "/api/extension/portal/password"} {
		put := func(pw string) int {
			code, _ := call(t, app, "PUT", path, tok, `{"current_password":"correct horse","new_password":"`+pw+`"}`)
			return code
		}
		for _, pw := range []string{"", "seven77", strings.Repeat("x", 73)} {
			if code := put(pw); code != 400 {
				t.Errorf("%s with %d characters: %d", path, len(pw), code)
			}
		}
		if code := put("eight888"); code != 200 {
			t.Errorf("%s with 8 characters: %d", path, code)
		}
	}
	h.DB.First(&pat, pat.ID)
	h.DB.First(&ext, ext.ID)
	if !pat.CheckPassword("eight888") || !ext.CheckWebPassword("eight888") {
		t.Error("the new passwords don't work")
	}
}
