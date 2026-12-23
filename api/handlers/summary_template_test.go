package handlers

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"callsign/models"
)

// Summary templates: a tenant's and the system's editor, the preview, and
// custom fields labelled in a summary.
func TestSummaryTemplateEndpoints(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.TenantProfile{}, &models.ModuleState{}, &models.SettingValue{},
		&models.LLMProfile{}, &models.AIJob{}, &models.TranscriptSummary{}, &models.SummaryTemplate{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	db.Create(&models.Tenant{ID: 2, Name: "U", Domain: "u.test", Enabled: true})
	on := true
	for _, id := range []uint{1, 2} {
		if err := models.SetTenantModule(db, id, models.ModuleTranscription, &on); err != nil {
			t.Fatal(err)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		content, _ := json.Marshal(`{"summary":"Sam called about a double charge.","caller_name":"Sam","callback_number":"","action_items":[],"urgency":"normal","plan":"gold"}`)
		if !strings.Contains(string(raw), `"plan"`) {
			content, _ = json.Marshal(`{"summary":"x"}`)
		}
		fmt.Fprintf(w, `{"model":"m","choices":[{"finish_reason":"stop","message":{"content":%s}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`, content)
	}))
	defer srv.Close()
	db.Create(&models.LLMProfile{Name: "Rack", Format: models.LLMFormatOpenAIChat, BaseURL: srv.URL + "/v1", Model: "m", IsDefault: true, Enabled: true})

	h := &Handler{DB: db}
	tenant := func(id uint) func(string, string, string) (int, []byte) {
		app := tenantApp(id)
		app.Get("/t", h.ListTenantSummaryTemplates)
		app.Put("/t/:kind", h.SaveTenantSummaryTemplate)
		app.Delete("/t/:kind", h.ResetTenantSummaryTemplate)
		app.Post("/t/:kind/preview", h.PreviewTenantSummaryTemplate)
		return func(m, p, b string) (int, []byte) { return doJSON(t, app, m, p, b) }
	}
	t1, t2 := tenant(1), tenant(2)
	sysApp := tenantApp(0)
	sysApp.Put("/s/:kind", h.SaveSystemSummaryTemplate)
	sysApp.Get("/s", h.ListSystemSummaryTemplates)

	using := func(raw []byte, kind string) string {
		var out struct {
			Data json.RawMessage `json:"data"`
		}
		json.Unmarshal(raw, &out)
		var views []summaryTemplateView
		if json.Unmarshal(out.Data, &views) != nil {
			var one summaryTemplateView
			json.Unmarshal(out.Data, &one)
			views = append(views, one)
		}
		for _, v := range views {
			if v.SourceType == kind {
				return v.Using
			}
		}
		return "?"
	}
	if st, raw := t1("GET", "/t", ""); st != 200 || using(raw, "voicemail") != "built_in" ||
		!strings.Contains(string(raw), `"key":"callback_number"`) || !strings.Contains(string(raw), `"destination":"127.0.0.1"`) {
		t.Fatalf("list: %d %s", st, raw)
	}

	// The system's template applies to every tenant until one saves its own.
	if st, raw := doJSON(t, sysApp, "PUT", "/s/voicemail", `{"instructions":"Be brief."}`); st != 200 || using(raw, "voicemail") != "system" {
		t.Fatalf("system save: %d %s", st, raw)
	}
	body := `{"instructions":"We sell plans.","language":"English","urgent_subject":false,
		"fields":[{"label":"Plan","type":"choice","options":["gold","silver"],"instruction":"The plan they're on."}]}`
	if st, raw := t1("PUT", "/t/voicemail", body); st != 200 || using(raw, "voicemail") != "tenant" ||
		!strings.Contains(string(raw), `"key":"plan"`) || !strings.Contains(string(raw), `"version":1`) {
		t.Fatalf("tenant save: %d %s", st, raw)
	}
	if _, raw := t2("GET", "/t", ""); using(raw, "voicemail") != "system" {
		t.Errorf("tenant 2 sees tenant 1's template: %s", raw)
	}
	if st, raw := t1("PUT", "/t/voicemail", `{"fields":[{"label":"Summary","type":"text","instruction":"x"}]}`); st != 400 ||
		!strings.Contains(string(raw), "built-in field") {
		t.Errorf("reserved key: %d %s", st, raw)
	}
	if st, _ := t1("PUT", "/t/fax", `{}`); st != 404 {
		t.Errorf("unknown kind: %d", st)
	}

	// The preview runs the draft, not the saved template.
	if st, raw := t1("POST", "/t/voicemail/preview", body); st != 200 || !strings.Contains(string(raw), `"plan":"gold"`) ||
		!strings.Contains(string(raw), `"provider":"Rack"`) {
		t.Fatalf("preview: %d %s", st, raw)
	}
	if st, raw := t1("POST", "/t/voicemail/preview", `{"fields":[{"label":"Plan","type":"choice","options":["gold"],"instruction":"x"}]}`); st != 400 ||
		!strings.Contains(string(raw), "between 2") {
		t.Errorf("bad draft: %d %s", st, raw)
	}
	// Calls kept on our servers: this model isn't marked as ours.
	if err := models.SetSettingValue(db, models.SettingScopeTenant, 1, models.ModuleTranscription, models.SetTRThirdParty, models.SettingSet{Value: json.RawMessage("false")}); err != nil {
		t.Fatal(err)
	}
	if st, raw := t1("POST", "/t/voicemail/preview", body); st != 503 || !strings.Contains(string(raw), "stay on our own servers") {
		t.Errorf("outside off: %d %s", st, raw)
	}

	// Reset goes back to the system's.
	if st, raw := t1("DELETE", "/t/voicemail", ""); st != 200 || using(raw, "voicemail") != "system" {
		t.Errorf("reset: %d %s", st, raw)
	}

	// A summary made with a version keeps its labels after a reset.
	var old models.SummaryTemplate
	db.Unscoped().Where("tenant_id = ?", 1).First(&old)
	db.Create(&models.TranscriptSummary{TenantID: 1, SourceType: models.AISourceRecording, SourceID: 9, Template: "recording",
		TemplateVersion: 1, CustomTemplateID: &old.ID, CustomVersion: old.Version, Fields: `{"summary":"x","plan":"gold"}`, Summary: "x"})
	out := h.summaryFor(models.AISourceRecording, 9, models.AIJobDone, "")
	if out == nil || out.CustomVersion != 1 || len(out.CustomFields) != 1 || out.CustomFields[0].Label != "Plan" {
		t.Errorf("labels: %+v", out)
	}
}
