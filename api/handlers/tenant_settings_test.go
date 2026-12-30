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

// The system admin's tenant form sends only its own settings. Saving it used
// to drop the rest: the tenant's mail server, caller ID and country.
func TestUpdateTenantKeepsOtherSettings(t *testing.T) {
	db := newTestDB(t, &models.TenantProfile{}, &models.Tenant{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true,
		Settings: `{"smtp_host":"mail.t.test","country":"GB","recording_storage_gb":5}`})
	h := &Handler{DB: db}
	app := tenantApp(1)
	app.Put("/tenants/:id", h.UpdateTenant)

	stored := func() map[string]interface{} {
		var tn models.Tenant
		db.First(&tn, 1)
		m := map[string]interface{}{}
		json.Unmarshal([]byte(tn.Settings), &m)
		return m
	}
	if st, raw := doJSON(t, app, "PUT", "/tenants/1", `{"name":"T2","settings":"{\"recording_storage_gb\":null,\"brand_name\":\"B\"}"}`); st != 200 {
		t.Fatalf("status %d: %s", st, raw)
	}
	if m := stored(); m["smtp_host"] != "mail.t.test" || m["country"] != "GB" || m["brand_name"] != "B" || m["recording_storage_gb"] != nil {
		t.Errorf("stored %v", m)
	}
	if st, _ := doJSON(t, app, "PUT", "/tenants/1", `{"settings":"{oops"}`); st != 400 {
		t.Errorf("bad settings: status %d", st)
	}
	if st, _ := doJSON(t, app, "PUT", "/tenants/1", `{"name":"T3"}`); st != 200 || stored()["country"] != "GB" {
		t.Errorf("a save without settings: %d, %v", st, stored())
	}
}

// The system admin's tenant form: mistakes are named by their field, and a
// plan can be taken away again.
func TestUpdateTenantBasics(t *testing.T) {
	db := newTestDB(t, &models.TenantProfile{}, &models.Tenant{})
	plan := models.TenantProfile{Name: "Gold"}
	db.Create(&plan)
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "Old_Name", Enabled: true, ProfileID: &plan.ID, Settings: `{"max_extensions":5}`})
	db.Create(&models.Tenant{ID: 2, Name: "U", Domain: "u.test", Enabled: true})
	h := &Handler{DB: db}
	app := tenantApp(1)
	app.Put("/tenants/:id", h.UpdateTenant)
	app.Post("/tenants", h.CreateTenant)
	for body, field := range map[string]string{
		`{"name":" "}`:         "name",
		`{"domain":""}`:        "domain",
		`{"domain":"u.test"}`:  "domain",
		`{"domain":"no dots"}`: "domain",
		`{"profile_id":99}`:    "profile_id",
	} {
		st, raw := doJSON(t, app, "PUT", "/tenants/1", body)
		if st != 400 || !strings.Contains(string(raw), `"field":"`+field+`"`) {
			t.Errorf("%s: %d %s", body, st, raw)
		}
	}
	if st, raw := doJSON(t, app, "POST", "/tenants", `{"name":"V","domain":"u.test"}`); st != 400 {
		t.Errorf("create with a used domain: %d %s", st, raw)
	}
	// A domain from before the rule stays, and the plan goes.
	if st, raw := doJSON(t, app, "PUT", "/tenants/1", `{"name":" New ","domain":"Old_Name","description":"d","profile_id":null}`); st != 200 {
		t.Fatalf("save: %d %s", st, raw)
	}
	var tn models.Tenant
	db.First(&tn, 1)
	if tn.Name != "New" || tn.Domain != "Old_Name" || tn.Description != "d" || tn.ProfileID != nil || !strings.Contains(tn.Settings, "max_extensions") {
		t.Fatalf("stored %q %q %q plan %v %s", tn.Name, tn.Domain, tn.Description, tn.ProfileID, tn.Settings)
	}
}
