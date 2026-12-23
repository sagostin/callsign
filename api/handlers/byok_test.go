package handlers

import (
	"encoding/json"
	"strings"
	"testing"

	"callsign/models"
)

// A tenant's own AI providers: its plan's switch, private addresses,
// another tenant's providers, and going back to the system's.
func TestTenantProviderEndpoints(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.TenantProfile{}, &models.ModuleState{}, &models.SettingValue{},
		&models.SpeechProfile{}, &models.LLMProfile{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	db.Create(&models.Tenant{ID: 2, Name: "U", Domain: "u.test", Enabled: true})
	db.Create(&models.LLMProfile{Name: "System Claude", Format: models.LLMFormatAnthropic, Model: "claude-opus-5-6", IsDefault: true, Enabled: true})
	h := &Handler{DB: db}
	as := func(id uint) func(string, string, string) (int, []byte) {
		app := tenantApp(id)
		app.Get("/lm", h.ListTenantLLMProfiles)
		app.Post("/lm", h.CreateTenantLLMProfile)
		app.Delete("/lm/default", h.UseSystemLLMProfile)
		app.Put("/lm/:id", h.UpdateTenantLLMProfile)
		app.Delete("/lm/:id", h.DeleteTenantLLMProfile)
		app.Post("/lm/:id/default", h.UseTenantLLMProfile)
		app.Post("/sp", h.CreateTenantSpeechProfile)
		return func(m, p, b string) (int, []byte) { return doJSON(t, app, m, p, b) }
	}
	t1, t2 := as(1), as(2)

	if st, raw := t1("GET", "/lm", ""); st != 200 || !strings.Contains(string(raw), `"allowed":true`) ||
		!strings.Contains(string(raw), `"system_model":{"destination":"api.anthropic.com","name":"System Claude"}`) {
		t.Fatalf("list: %d %s", st, raw)
	}
	// Our network is off limits to a tenant's own provider.
	if st, raw := t1("POST", "/lm", `{"name":"Mine","format":"openai_chat","base_url":"http://10.0.0.5:11434/v1","model":"m"}`); st != 400 ||
		!strings.Contains(string(raw), "can't be used") {
		t.Errorf("private address: %d %s", st, raw)
	}
	if st, raw := t1("POST", "/sp", `{"name":"Mine","format":"openai","base_url":"http://127.0.0.1:9000/v1"}`); st != 400 {
		t.Errorf("private speech address: %d %s", st, raw)
	}
	st, raw := t1("POST", "/lm", `{"name":"Acme Claude","format":"anthropic","model":"claude-opus-5-6","api_key":"sk-test","on_prem":true,"fallback_to_system":true}`)
	var p models.LLMProfile
	json.Unmarshal(raw, &p)
	if st != 201 || p.TenantID == nil || *p.TenantID != 1 || !p.IsDefault || p.OnPrem || !p.FallbackToSystem || strings.Contains(string(raw), "sk-test") {
		t.Fatalf("create: %d %s", st, raw)
	}
	id := idText(p.ID)

	// Another tenant can't see or change it.
	if st, _ := t2("PUT", "/lm/"+id, `{"name":"Stolen"}`); st != 404 {
		t.Errorf("other tenant update: %d", st)
	}
	if st, _ := t2("DELETE", "/lm/"+id, ""); st != 404 {
		t.Errorf("other tenant delete: %d", st)
	}
	if _, raw := t2("GET", "/lm", ""); strings.Contains(string(raw), "Acme") {
		t.Errorf("other tenant list: %s", raw)
	}

	// Going back to the system's keeps it, unused.
	if st, _ := t1("DELETE", "/lm/default", ""); st != 200 {
		t.Errorf("use system: %d", st)
	}
	db.First(&p, p.ID)
	if p.IsDefault {
		t.Error("still in use")
	}
	if st, _ := t1("POST", "/lm/"+id+"/default", ""); st != 200 {
		t.Errorf("use own: %d", st)
	}

	// The plan turns its own providers off: no new ones or changes, but it
	// can still remove what it has.
	if err := models.SetSettingValue(db, models.SettingScopeSystem, 0, models.ModuleTranscription, models.SetTRBYOK,
		models.SettingSet{Value: json.RawMessage("false")}); err != nil {
		t.Fatal(err)
	}
	if st, raw := t1("POST", "/lm", `{"name":"Another","format":"anthropic","model":"m"}`); st != 403 || !strings.Contains(string(raw), "plan doesn't allow") {
		t.Errorf("BYOK off create: %d %s", st, raw)
	}
	if st, _ := t1("PUT", "/lm/"+id, `{"name":"Renamed"}`); st != 403 {
		t.Errorf("BYOK off update: %d", st)
	}
	if _, raw := t1("GET", "/lm", ""); !strings.Contains(string(raw), `"allowed":false`) {
		t.Errorf("BYOK off list: %s", raw)
	}
	if st, _ := t1("DELETE", "/lm/"+id, ""); st != 204 {
		t.Errorf("BYOK off delete: %d", st)
	}
	// The system's default is untouched by any of it.
	var sys models.LLMProfile
	db.Where("tenant_id IS NULL").First(&sys)
	if !sys.IsDefault {
		t.Error("the system default changed")
	}
}
