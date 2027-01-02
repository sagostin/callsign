package handlers

import (
	"encoding/json"
	"strings"
	"testing"

	"callsign/models"
	emailsvc "callsign/services/email"

	"github.com/gofiber/fiber/v2"
)

func clearMailEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"SMTP_HOST", "SMTP_PORT", "SMTP_USER", "SMTP_PASS", "SMTP_PASSWORD", "SMTP_FROM_ADDRESS", "SMTP_FROM", "SMTP_FROM_NAME"} {
		t.Setenv(k, "")
	}
}

// Global Settings' email server saves, applies without a restart, and never
// shows its password.
func TestSystemEmailSettings(t *testing.T) {
	clearMailEnv(t)
	db := newTestDB(t, &models.SystemEmailSettings{})
	mailer := emailsvc.New(SystemEmailConfig(db))
	h := &Handler{DB: db, EmailService: mailer}
	app := tenantApp(1)
	app.Get("/email", h.GetSystemEmail)
	app.Put("/email", h.UpdateSystemEmail)
	app.Post("/email/test", h.TestSystemEmail)

	if st, raw := doJSON(t, app, "GET", "/email", ""); st != 200 || !strings.Contains(string(raw), `"source":"none"`) {
		t.Fatalf("nothing set up: %d %s", st, raw)
	}
	if st, _ := doJSON(t, app, "POST", "/email/test", ""); st != 400 {
		t.Fatalf("test without a server: %d, want 400", st)
	}

	// Each bad value is refused, and named.
	for field, body := range map[string]string{
		"host":        `{"enabled":true,"host":"","from_address":"a@b.test"}`,
		"port":        `{"enabled":true,"host":"mail.test","port":"99999","from_address":"a@b.test"}`,
		"from":        `{"enabled":true,"host":"mail.test","from_address":"nobody"}`,
		"encryption":  `{"enabled":true,"host":"mail.test","from_address":"a@b.test","encryption":"x"}`,
		"encryption ": `{"enabled":true,"host":"mail.test","username":"u","from_address":"a@b.test","encryption":"none"}`,
		"from_name":   `{"from_name":"A\r\nBcc: x@y.test"}`,
	} {
		st, raw := doJSON(t, app, "PUT", "/email", body)
		if st != 400 || !strings.Contains(string(raw), `"field":"`+strings.TrimSpace(field)+`"`) {
			t.Errorf("%s: %d %s", field, st, raw)
		}
	}
	if mailer.IsEnabled() {
		t.Fatal("a refused save changed the server in use")
	}

	st, raw := doJSON(t, app, "PUT", "/email", `{"enabled":true,"host":" mail.test ","port":"2525","username":"u","password":"hunter2","from_address":"pbx@mail.test"}`)
	if st != 200 || strings.Contains(string(raw), "hunter2") || !strings.Contains(string(raw), `"password_set":true`) || !strings.Contains(string(raw), `"source":"saved"`) {
		t.Fatalf("save: %d %s", st, raw)
	}
	if !mailer.IsEnabled() || mailer.Source() != "mail.test" {
		t.Fatal("the running mailer didn't switch")
	}

	// A save without a password keeps it; clearing the username forgets it.
	doJSON(t, app, "PUT", "/email", `{"from_name":"Desk"}`)
	cfg := SystemEmailConfig(db)
	if cfg.SMTPPass != "hunter2" || cfg.SMTPHost != "mail.test" || cfg.SMTPPort != "2525" || cfg.FromName != "Desk" {
		t.Fatalf("after a partial save: host %q port %q name %q, password kept %v", cfg.SMTPHost, cfg.SMTPPort, cfg.FromName, cfg.SMTPPass == "hunter2")
	}
	doJSON(t, app, "PUT", "/email", `{"username":"","password":""}`)
	if SystemEmailConfig(db).SMTPPass != "" {
		t.Fatal("password kept without a username")
	}

	// Off: the environment's server applies again.
	t.Setenv("SMTP_HOST", "env.test")
	t.Setenv("SMTP_FROM", "env@env.test")
	if st, raw := doJSON(t, app, "PUT", "/email", `{"enabled":false}`); st != 200 || !strings.Contains(string(raw), `"source":"environment"`) {
		t.Fatalf("off: %d %s", st, raw)
	}
	if mailer.Source() != "env.test" {
		t.Fatalf("mailer uses %q, want the environment's", mailer.Source())
	}
}

// Passwords in a tenant's settings are stored sealed, work, and are never
// in an answer.
func TestTenantPasswordsSealed(t *testing.T) {
	t.Setenv("ENCRYPTION_KEY", "test-key-for-tenant-settings-ok!")
	t.Setenv("ENCRYPTION_SALT", "test-salt-for-settings")
	db := newTestDB(t, &models.TenantProfile{}, &models.Tenant{}, &models.Extension{}, &models.ModuleState{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Settings: `{"country":"US"}`})
	h := &Handler{DB: db}
	app := tenantApp(1)
	app.Put("/smtp", h.UpdateTenantSMTP)
	app.Put("/settings", h.UpdateTenantSettings)
	app.Get("/tenants", h.ListTenants)
	app.Get("/tenants/:id", h.GetTenant)
	app.Put("/tenants/:id", h.UpdateTenant)
	check := func(step, want string) {
		t.Helper()
		var tn models.Tenant
		db.First(&tn, 1)
		if strings.Contains(tn.Settings, want) || !strings.Contains(tn.Settings, `"smtp_password":"enc:`) {
			t.Errorf("%s: not stored sealed", step)
		}
		if got := emailsvc.TenantConfig(tn.Settings).SMTPPass; got != want {
			t.Errorf("%s: mail would use %q", step, got)
		}
	}
	send := func(method, path, body string) string {
		t.Helper()
		st, raw := doJSON(t, app, method, path, body)
		if st != 200 {
			t.Fatalf("%s %s: %d %s", method, path, st, raw)
		}
		if s := string(raw); strings.Contains(s, "hunter") || strings.Contains(s, "enc:") {
			t.Errorf("%s %s shows the password: %s", method, path, s)
		}
		return string(raw)
	}
	send("PUT", "/smtp", `{"override":true,"host":"mail.t.test","port":"587","username":"u","password":"hunter2","from_email":"a@t.test"}`)
	check("set", "hunter2")
	send("PUT", "/smtp", `{"port":"2525"}`)
	check("another field", "hunter2")
	send("PUT", "/settings", `{"operator_ext":"1001"}`)
	check("the settings page", "hunter2")
	send("PUT", "/settings", `{"smtp_password":"hunter3"}`)
	check("changed", "hunter3")
	send("GET", "/tenants", "")
	send("PUT", "/tenants/1", send("GET", "/tenants/1", ""))
	check("a system admin's save", "hunter3")
}

func TestTenantSMTPSaves(t *testing.T) {
	db := newTestDB(t, &models.TenantProfile{}, &models.Tenant{})
	stored, _ := json.Marshal(TenantSettings{SMTPOverride: true, SMTPHost: "mail.t.test", SMTPUsername: "u", SMTPPassword: "hunter2", SMTPFromEmail: "a@t.test", Timezone: "UTC"})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Settings: string(stored)})
	h := &Handler{DB: db}
	app := tenantApp(1)
	app.Get("/smtp", h.GetTenantSMTP)
	app.Put("/smtp", h.UpdateTenantSMTP)
	now := func() (s TenantSettings) {
		var tn models.Tenant
		db.First(&tn, 1)
		json.Unmarshal([]byte(tn.Settings), &s)
		return
	}

	if _, raw := doJSON(t, app, "GET", "/smtp", ""); strings.Contains(string(raw), "hunter2") || !strings.Contains(string(raw), `"password_set":true`) {
		t.Fatalf("GET: %s", raw)
	}
	if st, raw := doJSON(t, app, "PUT", "/smtp", `{"port":"2525"}`); st != 200 {
		t.Fatalf("partial save: %d %s", st, raw)
	}
	if s := now(); !s.SMTPOverride || s.SMTPHost != "mail.t.test" || s.SMTPPort != "2525" || s.SMTPPassword != "hunter2" || s.Timezone != "UTC" {
		t.Fatal("a partial save lost settings")
	}
	if st, raw := doJSON(t, app, "PUT", "/smtp", `{"host":""}`); st != 400 || !strings.Contains(string(raw), `"field":"host"`) {
		t.Fatalf("on without a host: %d %s", st, raw)
	}
	doJSON(t, app, "PUT", "/smtp", `{"username":"","password":""}`)
	if now().SMTPPassword != "" {
		t.Fatal("password kept without a username")
	}
}

func TestTenantSettingsRefusesBadNameAndZone(t *testing.T) {
	db := newTestDB(t, &models.TenantProfile{}, &models.Tenant{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Settings: `{"timezone":"Europe/Lisbon"}`})
	h := &Handler{DB: db}
	app := tenantApp(1)
	app.Put("/settings", h.UpdateTenantSettings)
	for _, body := range []string{`{"timezone":"Mars/Base"}`, `{"timezone":"Local"}`, `{"name":"  "}`} {
		if st, raw := doJSON(t, app, "PUT", "/settings", body); st != 400 {
			t.Errorf("%s: %d %s", body, st, raw)
		}
	}
	if st, raw := doJSON(t, app, "PUT", "/settings", `{"timezone":"Asia/Kolkata","name":" New "}`); st != 200 {
		t.Fatalf("good save: %d %s", st, raw)
	}
	var tn models.Tenant
	db.First(&tn, 1)
	if tn.Name != "New" || !strings.Contains(tn.Settings, "Asia/Kolkata") {
		t.Fatalf("saved %q %s", tn.Name, tn.Settings)
	}
}

// Changing the domain here follows the setup wizard's rules, and only a
// system admin may.
func TestTenantSettingsDomain(t *testing.T) {
	db := newTestDB(t, &models.TenantProfile{}, &models.Tenant{}, &models.Extension{}, &models.Dialplan{}, &models.ParkSlot{}, &models.QueueAgent{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test"})
	db.Create(&models.Tenant{ID: 2, Name: "U", Domain: "u.test"})
	h := &Handler{DB: db}
	put := func(role models.UserRole, body string) (int, string) {
		app := fiber.New()
		app.Use(func(c *fiber.Ctx) error {
			c.Locals("tenant_id", uint(1))
			c.Locals("role", role)
			return c.Next()
		})
		app.Put("/settings", h.UpdateTenantSettings)
		st, raw := doJSON(t, app, "PUT", "/settings", body)
		return st, string(raw)
	}
	if st, _ := put(models.RoleTenantAdmin, `{"domain":"new.test"}`); st != 403 {
		t.Fatalf("tenant admin: %d, want 403", st)
	}
	for _, d := range []string{"", "nodots", "u.test"} {
		if st, raw := put(models.RoleSystemAdmin, `{"domain":"`+d+`"}`); st != 400 || !strings.Contains(raw, `"field":"domain"`) {
			t.Errorf("%q: %d %s", d, st, raw)
		}
	}
	if st, raw := put(models.RoleSystemAdmin, `{"domain":" New.Test "}`); st != 200 {
		t.Fatalf("good domain: %d %s", st, raw)
	}
	var tn models.Tenant
	if db.First(&tn, 1); tn.Domain != "new.test" {
		t.Fatalf("domain %q", tn.Domain)
	}
}
