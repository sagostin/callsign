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

func TestSpeechProfiles(t *testing.T) {
	db := newTestDB(t, &models.SpeechProfile{})
	h := &Handler{DB: db}
	app := fiber.New()
	app.Get("/sp", h.ListSpeechProfiles)
	app.Post("/sp", h.CreateSpeechProfile)
	app.Put("/sp/:id", h.UpdateSpeechProfile)
	app.Delete("/sp/:id", h.DeleteSpeechProfile)
	app.Post("/sp/:id/default", h.MakeDefaultSpeechProfile)
	app.Post("/sp/:id/test", h.TestSpeechProfile)

	for body, want := range map[string]string{
		`{"format":"openai"}`:                                        "name",
		`{"name":"x","format":"google"}`:                             "format",
		`{"name":"x","format":"openai","base_url":"ftp://x"}`:        "http",
		`{"name":"x","format":"openai","auth_header":"X-Key"}`:       "api-key",
		`{"name":"x","format":"deepgram","timeout_sec":1}`:           "timeout",
		`{"name":"x","format":"elevenlabs","language":"en US"}`:      "language",
		`{"name":"x","format":"openai","max_file_mb":0,"model":"m"}`: "size",
	} {
		if st, raw := doJSON(t, app, "POST", "/sp", body); st != 400 || !strings.Contains(string(raw), want) {
			t.Errorf("%s: %d %s", body, st, raw)
		}
	}

	// A stand-in OpenAI-format server that hears the sample.
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if r.Header.Get("Authorization") != "Bearer sk-secret" {
			w.WriteHeader(401)
			w.Write([]byte(`{"error":{"message":"Incorrect API key provided"}}`))
			return
		}
		w.Write([]byte(`{"text":"This is a CallSign transcription test.","language":"en","segments":[{"start":0,"end":2,"text":"x"}]}`))
	}))
	defer srv.Close()

	var a, b speechProfileView
	_, raw := doJSON(t, app, "POST", "/sp", `{"name":"Whisper","format":"openai","base_url":"`+srv.URL+`/v1/","api_key":"sk-secret"}`)
	json.Unmarshal(raw, &a)
	if !a.IsDefault || !a.HasAPIKey || a.BaseURL != srv.URL+"/v1" || strings.Contains(string(raw), "sk-secret") || a.TimeoutSec != 120 || a.MaxFileMB != 25 {
		t.Fatalf("first: %s", raw)
	}
	_, raw = doJSON(t, app, "POST", "/sp", `{"name":"Deepgram","format":"deepgram","api_key":"dg"}`)
	json.Unmarshal(raw, &b)
	if b.IsDefault {
		t.Fatal("second became the default")
	}
	if st, raw := doJSON(t, app, "GET", "/sp", ""); st != 200 || strings.Contains(string(raw), "sk-secret") || !strings.Contains(string(raw), `"formats"`) {
		t.Fatalf("list: %s", raw)
	}

	// Test: the sample goes through, the result is kept.
	st, raw := doJSON(t, app, "POST", "/sp/"+idText(a.ID)+"/test", "")
	var res struct {
		OK      bool
		Text    string
		Profile speechProfileView
	}
	json.Unmarshal(raw, &res)
	if st != 200 || !res.OK || !strings.Contains(res.Text, "CallSign") || !res.Profile.LastTestOK || res.Profile.LastTestedAt == nil {
		t.Fatalf("test: %d %s", st, raw)
	}
	// A wrong key: the provider's reason, kept on the profile.
	doJSON(t, app, "PUT", "/sp/"+idText(a.ID), `{"api_key":"sk-wrong"}`)
	_, raw = doJSON(t, app, "POST", "/sp/"+idText(a.ID)+"/test", "")
	json.Unmarshal(raw, &res)
	if res.OK || res.Profile.LastTestOK || !strings.Contains(res.Profile.LastTestError, "Incorrect API key") || gotAuth != "Bearer sk-wrong" {
		t.Fatalf("wrong key: %s", raw)
	}
	// Editing without a key keeps it; removing it clears it.
	_, raw = doJSON(t, app, "PUT", "/sp/"+idText(a.ID), `{"model":"large-v3"}`)
	json.Unmarshal(raw, &a)
	if !a.HasAPIKey || a.Model != "large-v3" {
		t.Fatalf("kept key: %s", raw)
	}
	_, raw = doJSON(t, app, "PUT", "/sp/"+idText(a.ID), `{"clear_api_key":true}`)
	json.Unmarshal(raw, &a)
	if a.HasAPIKey {
		t.Fatal("key not removed")
	}

	// Default moves, and passes on when the default is deleted.
	doJSON(t, app, "POST", "/sp/"+idText(b.ID)+"/default", "")
	var p models.SpeechProfile
	db.First(&p, a.ID)
	if p.IsDefault {
		t.Fatal("two defaults")
	}
	doJSON(t, app, "DELETE", "/sp/"+idText(b.ID), "")
	db.First(&p, a.ID)
	if !p.IsDefault {
		t.Fatal("no default after deleting it")
	}
	tenant := uint(1)
	db.Create(&models.SpeechProfile{TenantID: &tenant, Name: "BYOK", Format: "openai"})
	var byok models.SpeechProfile
	db.Where("tenant_id = 1").First(&byok)
	if st, _ := doJSON(t, app, "PUT", "/sp/"+idText(byok.ID), `{"name":"mine"}`); st != 404 {
		t.Fatal("a tenant profile through the system API")
	}
}
