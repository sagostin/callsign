package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"callsign/config"
	"callsign/models"
)

// Greetings speak through the speech profiles a tenant may use.
func TestGreetingVoices(t *testing.T) {
	var status atomic.Int32
	status.Store(200)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/voices" {
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"voices":[{"voice_id":"brand","name":"Brand","labels":{"gender":"female"}}]}`))
			return
		}
		if st := int(status.Load()); st != 200 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(st)
			w.Write([]byte(`{"detail":{"message":"Invalid API key"}}`))
			return
		}
		w.Header().Set("Content-Type", "audio/pcm")
		w.Write(make([]byte, 1600))
	}))
	defer srv.Close()

	db := newTestDB(t, &models.Tenant{}, &models.TenantProfile{}, &models.ModuleState{}, &models.SettingValue{},
		&models.SpeechProfile{}, &models.GreetingScript{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	db.Create(&models.Tenant{ID: 2, Name: "U", Domain: "u.test", Enabled: true})
	sys := models.SpeechProfile{Name: "ElevenLabs", Format: models.SpeechFormatElevenLabs, BaseURL: srv.URL, Enabled: true, Speaks: true, TimeoutSec: 5}
	db.Create(&sys)
	db.Create(&models.SpeechProfile{Name: "Transcribes only", Format: models.SpeechFormatDeepgram, Enabled: true, TimeoutSec: 5})
	two := uint(2)
	other := models.SpeechProfile{TenantID: &two, Name: "U's voice", Format: models.SpeechFormatOpenAI, Enabled: true, Speaks: true}
	db.Create(&other)

	h := &Handler{DB: db, Config: &config.Config{MediaBasePath: t.TempDir()}}
	app := tenantApp(1)
	app.Get("/voices", h.ListTTSVoices)
	app.Post("/scripts", h.CreateGreetingScript)
	app.Post("/scripts/:id/generate", h.GenerateGreeting)
	key := fmt.Sprintf("profile:%d", sys.ID)

	_, raw := doJSON(t, app, "GET", "/voices", "")
	body := string(raw)
	if !strings.Contains(body, `"id":"`+key+`"`) || !strings.Contains(body, `"voice_id":"brand"`) || !strings.Contains(body, `"provider":"flite"`) ||
		strings.Contains(body, "Transcribes only") || strings.Contains(body, "U's voice") {
		t.Fatalf("voices: %s", raw)
	}

	// Another tenant's voice can't be used.
	if st, raw := doJSON(t, app, "POST", "/scripts", fmt.Sprintf(`{"name":"G","script_text":"Hi","provider":"profile:%d"}`, other.ID)); st != 400 {
		t.Errorf("other tenant's profile: %d %s", st, raw)
	}

	st, raw := doJSON(t, app, "POST", "/scripts", `{"name":"Main","script_text":"Thanks for calling.","provider":"`+key+`","voice_id":"brand","generate":true}`)
	var out struct{ Data models.GreetingScript }
	json.Unmarshal(raw, &out)
	g := out.Data
	if st != 201 || g.Status != models.GreetingStatusReady || g.ProfileID == nil || *g.ProfileID != sys.ID || g.Provider != "elevenlabs" {
		t.Fatalf("create: %d %s", st, raw)
	}
	if b, _ := os.ReadFile(g.FilePath); len(b) != 44+1600 || string(b[:4]) != "RIFF" {
		t.Errorf("audio file: %d bytes", len(b))
	}

	// Saved before profiles: "elevenlabs" takes the tenant's ElevenLabs profile.
	old := models.GreetingScript{TenantID: ptrUint(1), Name: "Old", ScriptText: "Hello", Provider: "elevenlabs", VoiceID: "brand", Speed: 1}
	db.Create(&old)
	st, raw = doJSON(t, app, "POST", fmt.Sprintf("/scripts/%d/generate", old.ID), "")
	db.First(&old, old.ID)
	if st != 200 || old.ProfileID == nil || *old.ProfileID != sys.ID {
		t.Errorf("old greeting: %d %s", st, raw)
	}

	// The provider's refusal is the greeting's error, and leaves no file.
	status.Store(401)
	st, raw = doJSON(t, app, "POST", fmt.Sprintf("/scripts/%d/generate", g.ID), "")
	json.Unmarshal(raw, &out)
	if st != 500 || out.Data.Status != models.GreetingStatusError || !strings.Contains(out.Data.Error, "Invalid API key") {
		t.Errorf("refused: %d %s", st, raw)
	}
	if _, err := os.Stat(out.Data.FilePath); err != nil {
		t.Errorf("the last good audio was removed: %v", err)
	}
	status.Store(200)

	// Calls kept on our servers: the outside voice is gone, and its greetings
	// can't be made.
	if err := models.SetSettingValue(db, models.SettingScopeTenant, 1, models.ModuleTranscription, models.SetTRThirdParty,
		models.SettingSet{Value: json.RawMessage("false")}); err != nil {
		t.Fatal(err)
	}
	if _, raw := doJSON(t, app, "GET", "/voices", ""); strings.Contains(string(raw), key) {
		t.Errorf("third party off, voices: %s", raw)
	}
	if st, raw := doJSON(t, app, "POST", fmt.Sprintf("/scripts/%d/generate", g.ID), ""); st != 500 || !strings.Contains(string(raw), "isn't available") {
		t.Errorf("third party off, generate: %d %s", st, raw)
	}
}
