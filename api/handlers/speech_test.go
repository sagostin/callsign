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

	// Live calls in another format: checked, and part of the test.
	if st, raw := doJSON(t, app, "PUT", "/sp/"+idText(a.ID), `{"live_format":"telepathy"}`); st != 400 {
		t.Fatalf("unknown live format: %d %s", st, raw)
	}
	doJSON(t, app, "PUT", "/sp/"+idText(a.ID), `{"api_key":"sk-secret","live_streaming":true,"live_format":"deepgram","live_model":"nova-3"}`)
	_, raw = doJSON(t, app, "POST", "/sp/"+idText(a.ID)+"/test", "")
	var live struct {
		OK   bool
		Live struct {
			OK    bool
			Error string
		}
		Profile speechProfileView
	}
	json.Unmarshal(raw, &live)
	if !live.OK || live.Live.OK || live.Live.Error == "" || live.Profile.LastTestOK || live.Profile.LiveFormat != "deepgram" {
		t.Fatalf("a server that doesn't stream: %s", raw)
	}
	// Its own format is the same as none chosen.
	_, raw = doJSON(t, app, "PUT", "/sp/"+idText(a.ID), `{"live_streaming":false,"live_format":"openai"}`)
	json.Unmarshal(raw, &a)
	if a.LiveFormat != "" {
		t.Fatalf("live format %q", a.LiveFormat)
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

// One provider transcribes and another reads aloud, each with its own default.
func TestSpeechProfileJobs(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.TenantProfile{}, &models.ModuleState{}, &models.SettingValue{}, &models.SpeechProfile{}, &models.LLMProfile{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		w.Header().Set("Content-Type", "audio/pcm")
		w.Write(make([]byte, 16000))
	}))
	defer srv.Close()
	h := &Handler{DB: db}
	app := tenantApp(1)
	app.Get("/sp", h.ListSpeechProfiles)
	app.Post("/sp", h.CreateSpeechProfile)
	app.Put("/sp/:id", h.UpdateSpeechProfile)
	app.Delete("/sp/:id", h.DeleteSpeechProfile)
	app.Post("/sp/:id/default", h.MakeDefaultSpeechProfile)
	app.Post("/sp/:id/test", h.TestSpeechProfile)
	app.Put("/values/:module/:key", h.SetSystemSettingValue)
	app.Get("/own", h.ListTenantSpeechProfiles)
	add := func(body string) (p speechProfileView) {
		t.Helper()
		st, raw := doJSON(t, app, "POST", "/sp", body)
		if json.Unmarshal(raw, &p); st != 201 {
			t.Fatalf("%s: %d %s", body, st, raw)
		}
		return p
	}
	def := func() string {
		var names []string
		db.Model(&models.SpeechProfile{}).Where("is_default = ?", true).Pluck("name", &names)
		return strings.Join(names, ",")
	}
	refused := func(method, path, body, want string) {
		t.Helper()
		if st, raw := doJSON(t, app, method, path, body); st != 400 || !strings.Contains(string(raw), want) {
			t.Errorf("%s %s %s: %d %s", method, path, body, st, raw)
		}
	}

	voice := add(`{"name":"Voice","format":"elevenlabs","base_url":"` + srv.URL + `","transcribes":false,"speaks":true}`)
	var saved models.SpeechProfile
	db.First(&saved, voice.ID)
	if voice.Transcribes || saved.Transcribes || voice.IsDefault || def() != "" {
		t.Fatalf("a voice-only provider transcribes: %+v", saved)
	}
	refused("POST", "/sp", `{"name":"x","format":"openai","transcribes":false}`, "what the provider does")
	refused("POST", "/sp/"+idText(voice.ID)+"/default", "", "only reads text aloud")
	refused("PUT", "/sp/"+idText(voice.ID), `{"speaks":false}`, "what the provider does")

	// The first that transcribes is the default, though it isn't the first.
	both := add(`{"name":"Both","format":"openai","speaks":true}`)
	other := add(`{"name":"Other","format":"deepgram"}`)
	if !both.IsDefault || !both.Transcribes || other.IsDefault {
		t.Errorf("defaults: %+v %+v", both, other)
	}
	// Turning transcription off, or deleting, passes the default on, never to a voice.
	doJSON(t, app, "PUT", "/sp/"+idText(both.ID), `{"transcribes":false}`)
	if def() != "Other" {
		t.Errorf("default after turning transcription off: %q", def())
	}
	doJSON(t, app, "DELETE", "/sp/"+idText(other.ID), "")
	if def() != "" {
		t.Errorf("a voice became the default: %q", def())
	}
	if st, raw := doJSON(t, app, "PUT", "/sp/"+idText(both.ID), `{"transcribes":true}`); st != 200 || def() != "Both" || !strings.Contains(string(raw), `"is_default":true`) {
		t.Errorf("the only one that transcribes: %q %s", def(), raw)
	}

	// A voice's test is speaking.
	if st, raw := doJSON(t, app, "POST", "/sp/"+idText(voice.ID)+"/test", ""); st != 200 || !strings.Contains(string(raw), `"ok":true`) ||
		!strings.Contains(string(raw), `"last_test_ok":true`) || len(asked) != 1 || !strings.Contains(asked[0], "/text-to-speech/") {
		t.Errorf("voice test: %d %s %v", st, raw, asked)
	}

	// The voice in use, for the system and for a tenant that inherits it.
	inUse := func(path string) (v struct {
		SpokenVoice struct {
			ProfileID uint `json:"profile_id"`
			Name      string
			Own       bool
			Missing   bool
		} `json:"spoken_voice"`
	}) {
		_, raw := doJSON(t, app, "GET", path, "")
		json.Unmarshal(raw, &v)
		return v
	}
	if v := inUse("/sp").SpokenVoice; v.ProfileID != 0 || v.Name == "" || v.Own {
		t.Errorf("built in: %+v", v)
	}
	if st, raw := doJSON(t, app, "PUT", "/values/call_handling/spoken_voice", `{"value":"profile:`+idText(voice.ID)+`|"}`); st != 200 {
		t.Fatalf("set: %d %s", st, raw)
	}
	if v := inUse("/sp").SpokenVoice; v.ProfileID != voice.ID || v.Name != "Voice" || !v.Own {
		t.Errorf("system: %+v", v)
	}
	if v := inUse("/own").SpokenVoice; v.ProfileID != voice.ID || v.Own {
		t.Errorf("tenant: %+v", v)
	}
	// A tenant without the transcription module can have its own voice only.
	app.Post("/own", h.CreateTenantSpeechProfile)
	refused("POST", "/own", `{"name":"Mine","format":"elevenlabs","speaks":true}`, "turned off")
	if st, raw := doJSON(t, app, "POST", "/own", `{"name":"Mine","format":"elevenlabs","speaks":true,"transcribes":false}`); st != 201 {
		t.Errorf("own voice: %d %s", st, raw)
	}
	doJSON(t, app, "PUT", "/sp/"+idText(voice.ID), `{"enabled":false}`)
	if v := inUse("/sp").SpokenVoice; !v.Missing {
		t.Errorf("off: %+v", v)
	}
}
