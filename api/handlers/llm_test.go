package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

func TestLLMProfiles(t *testing.T) {
	db := newTestDB(t, &models.LLMProfile{})
	h := &Handler{DB: db}
	app := fiber.New()
	app.Get("/lm", h.ListLLMProfiles)
	app.Post("/lm", h.CreateLLMProfile)
	app.Put("/lm/:id", h.UpdateLLMProfile)
	app.Delete("/lm/:id", h.DeleteLLMProfile)
	app.Post("/lm/:id/default", h.MakeDefaultLLMProfile)
	app.Post("/lm/:id/test", h.TestLLMProfile)

	for body, want := range map[string]string{
		`{"format":"anthropic","model":"m"}`:                                    "name",
		`{"name":"x","format":"gemini","model":"m"}`:                            "format",
		`{"name":"x","format":"anthropic"}`:                                     "model",
		`{"name":"x","format":"openai_chat","model":"m","base_url":"ftp://x"}`:  "http",
		`{"name":"x","format":"anthropic","model":"m","auth_header":"api-key"}`: "api-key",
		`{"name":"x","format":"openai_chat","model":"m","timeout_sec":1}`:       "timeout",
		`{"name":"x","format":"openai_chat","model":"m","max_input_tokens":-1}`: "input",
	} {
		if st, raw := doJSON(t, app, "POST", "/lm", body); st != 400 || !strings.Contains(string(raw), want) {
			t.Errorf("%s: %d %s", body, st, raw)
		}
	}

	ok := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-secret" {
			w.WriteHeader(401)
			w.Write([]byte(`{"error":{"message":"Incorrect API key provided"}}`))
			return
		}
		if !ok {
			w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"content":"Here is a summary: the caller wants a refund."}}]}`))
			return
		}
		w.Write([]byte(`{"model":"m1","choices":[{"finish_reason":"stop","message":{"content":"{\"summary\":\"Sam was charged twice; Dana will refund today.\",\"action_items\":[\"Refund the second payment\"],\"sentiment\":\"neutral\"}"}}],"usage":{"prompt_tokens":150,"completion_tokens":40}}`))
	}))
	defer srv.Close()

	var a, b llmProfileView
	_, raw := doJSON(t, app, "POST", "/lm", `{"name":"Local","format":"openai_chat","model":"m1","base_url":"`+srv.URL+`/v1/","api_key":"sk-secret","on_prem":true}`)
	json.Unmarshal(raw, &a)
	if !a.IsDefault || !a.HasAPIKey || !a.OnPrem || a.BaseURL != srv.URL+"/v1" || strings.Contains(string(raw), "sk-secret") || a.TimeoutSec != 120 {
		t.Fatalf("first: %s", raw)
	}
	_, raw = doJSON(t, app, "POST", "/lm", `{"name":"Claude","format":"anthropic","model":"claude-opus-5-6","api_key":"ak"}`)
	json.Unmarshal(raw, &b)
	if b.IsDefault {
		t.Fatal("second became the default")
	}
	_, raw = doJSON(t, app, "GET", "/lm", "")
	if !strings.Contains(string(raw), `"formats"`) || !strings.Contains(string(raw), "claude-opus-5-6") || strings.Contains(string(raw), "sk-secret") {
		t.Errorf("list: %s", raw)
	}

	// Test: a good answer.
	_, raw = doJSON(t, app, "POST", "/lm/1/test", "")
	var res struct {
		OK          bool                   `json:"ok"`
		Error       string                 `json:"error"`
		Answer      map[string]interface{} `json:"answer"`
		InputTokens int                    `json:"input_tokens"`
		Profile     llmProfileView         `json:"profile"`
	}
	json.Unmarshal(raw, &res)
	if !res.OK || res.Answer["sentiment"] != "neutral" || res.InputTokens != 150 || !res.Profile.LastTestOK || res.Profile.LastTestedAt == nil {
		t.Fatalf("test: %s", raw)
	}
	// An answer that isn't JSON fails the test, saying why.
	ok = false
	_, raw = doJSON(t, app, "POST", "/lm/1/test", "")
	res.OK, res.Error = true, ""
	json.Unmarshal(raw, &res)
	if res.OK || !strings.Contains(res.Error, "structured output") || res.Profile.LastTestOK {
		t.Fatalf("not json: %s", raw)
	}
	// A wrong key.
	doJSON(t, app, "PUT", "/lm/1", `{"api_key":"wrong"}`)
	_, raw = doJSON(t, app, "POST", "/lm/1/test", "")
	json.Unmarshal(raw, &res)
	if res.OK || !strings.Contains(res.Error, "Incorrect API key") {
		t.Fatalf("bad key: %s", raw)
	}

	// Edit keeps the key unless cleared; default moves; delete hands it on.
	_, raw = doJSON(t, app, "PUT", "/lm/2", `{"model":"claude-opus-5-5"}`)
	json.Unmarshal(raw, &b)
	if !b.HasAPIKey || b.Model != "claude-opus-5-5" {
		t.Fatalf("edit: %s", raw)
	}
	_, raw = doJSON(t, app, "PUT", "/lm/2", `{"clear_api_key":true}`)
	json.Unmarshal(raw, &b)
	if b.HasAPIKey {
		t.Fatal("key not cleared")
	}
	if st, _ := doJSON(t, app, "PUT", "/lm/2", `{"model":""}`); st != 400 {
		t.Error("emptied model accepted")
	}
	doJSON(t, app, "POST", "/lm/2/default", "")
	var first models.LLMProfile
	db.First(&first, 1)
	if first.IsDefault {
		t.Fatal("old default kept")
	}
	if st, _ := doJSON(t, app, "DELETE", "/lm/2", ""); st != 204 {
		t.Fatal("delete")
	}
	db.First(&first, 1)
	if !first.IsDefault {
		t.Fatal("default not handed on")
	}
	if st, _ := doJSON(t, app, "POST", "/lm/9/test", ""); st != 404 {
		t.Error("missing profile")
	}
	// A tenant's profile isn't a system one.
	tid := uint(3)
	db.Create(&models.LLMProfile{TenantID: &tid, Name: "BYOK", Format: models.LLMFormatAnthropic, Model: "m"})
	if st, _ := doJSON(t, app, "PUT", "/lm/3", `{"name":"x"}`); st != 404 {
		t.Error("tenant profile reachable")
	}
}
