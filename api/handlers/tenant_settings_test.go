package handlers

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"callsign/models"
)

// POST /tenant/provisioning-secret issues a new secret, stores it and
// returns it; the settings PUT ignored the old generate flag, so the
// button never did anything.
func TestRegenerateProvisioningSecret(t *testing.T) {
	db := newTestDB(t, &models.TenantProfile{}, &models.Tenant{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test"})
	db.Create(&models.Tenant{ID: 2, Name: "U", Domain: "u.test", ProvisioningSecret: "keep"})

	h := &Handler{DB: db}
	app := tenantApp(1)
	app.Post("/secret", h.RegenerateProvisioningSecret)

	var secrets []string
	for i := 0; i < 2; i++ {
		st, raw := doJSON(t, app, "POST", "/secret", "")
		if st != 200 {
			t.Fatalf("status %d: %s", st, raw)
		}
		var out struct {
			Data struct {
				Secret string `json:"provisioning_secret"`
			} `json:"data"`
		}
		json.Unmarshal(raw, &out)
		if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(out.Data.Secret) {
			t.Fatalf("secret %q not 32 hex chars", out.Data.Secret)
		}
		var tn models.Tenant
		db.First(&tn, 1)
		if tn.ProvisioningSecret != out.Data.Secret {
			t.Fatalf("stored %q, returned %q", tn.ProvisioningSecret, out.Data.Secret)
		}
		secrets = append(secrets, out.Data.Secret)
	}
	if secrets[0] == secrets[1] {
		t.Fatal("regenerate returned the same secret twice")
	}
	var other models.Tenant
	db.First(&other, 2)
	if other.ProvisioningSecret != "keep" {
		t.Fatalf("other tenant's secret changed to %q", other.ProvisioningSecret)
	}
}

// A page that saves only its own settings (the provisioning page's syslog
// form, for one) must not blank every other setting, and stored secrets are
// never echoed back.
func TestUpdateTenantSettingsKeepsUnsentFields(t *testing.T) {
	db := newTestDB(t, &models.TenantProfile{}, &models.Tenant{})
	stored, _ := json.Marshal(TenantSettings{SMTPHost: "mail.t.test", SMTPPassword: "hunter2", Timezone: "UTC"})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Settings: string(stored)})

	h := &Handler{DB: db}
	app := tenantApp(1)
	app.Put("/settings", h.UpdateTenantSettings)

	st, raw := doJSON(t, app, "PUT", "/settings", `{"timezone":"America/Toronto"}`)
	if st != 200 {
		t.Fatalf("status %d: %s", st, raw)
	}
	if strings.Contains(string(raw), "hunter2") {
		t.Fatalf("SMTP password echoed: %s", raw)
	}
	var tn models.Tenant
	db.First(&tn, 1)
	var got TenantSettings
	json.Unmarshal([]byte(tn.Settings), &got)
	if got.Timezone != "America/Toronto" || got.SMTPHost != "mail.t.test" || got.SMTPPassword != "hunter2" {
		t.Fatalf("settings after partial save = %+v", got)
	}
}
