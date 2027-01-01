package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"callsign/config"
	"callsign/models"
	"callsign/services/audio"
)

// Greetings speak through the speech profiles a tenant may use.
func TestGreetingVoices(t *testing.T) {
	audioRoots(t)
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
		w.Write(make([]byte, 16000)) // half a second
	}))
	defer srv.Close()

	db := newTestDB(t, &models.Tenant{}, &models.TenantProfile{}, &models.ModuleState{}, &models.SettingValue{},
		&models.SpeechProfile{}, &models.SpeechUsage{}, &models.GreetingScript{}, &models.MediaFile{})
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
	app.Post("/speak", h.SpeakMediaFile)
	app.Put("/:id", h.UpdateMediaFile)
	key := fmt.Sprintf("profile:%d", sys.ID)

	_, raw := doJSON(t, app, "GET", "/voices", "")
	body := string(raw)
	if !strings.Contains(body, `"id":"`+key+`"`) || !strings.Contains(body, `"voice_id":"brand"`) || !strings.Contains(body, `"provider":"flite"`) ||
		strings.Contains(body, "Transcribes only") || strings.Contains(body, "U's voice") {
		t.Fatalf("voices: %s", raw)
	}

	// Another tenant's voice can't be used.
	if st, raw := doJSON(t, app, "POST", "/speak", fmt.Sprintf(`{"name":"G","text":"Hi","provider":"profile:%d"}`, other.ID)); st != 400 {
		t.Errorf("other tenant's profile: %d %s", st, raw)
	}

	made := func(raw []byte) models.MediaFile {
		t.Helper()
		var out struct{ Data models.MediaFile }
		json.Unmarshal(raw, &out)
		var m models.MediaFile
		for i := 0; i < 200; i++ {
			m = models.MediaFile{}
			db.First(&m, out.Data.ID)
			if m.Status != models.MediaMaking {
				return m
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("still being made: %s", raw)
		return m
	}
	st, raw := doJSON(t, app, "POST", "/speak", `{"name":"Main menu","text":"Thanks for calling.","provider":"`+key+`","voice_id":"brand"}`)
	g := made(raw)
	if st != 201 || g.Status != "" || g.ProfileID == nil || *g.ProfileID != sys.ID || g.Path != "tenants/1/media/recording/Main_menu.wav" && g.Path != "tenants/1/media/recording/Main-menu.wav" {
		t.Fatalf("create: %d %s, then %+v", st, raw, g)
	}
	if s := audio.Seconds(g.PlaybackPath); s < 0.4 || s > 0.6 {
		t.Errorf("audio is %.2f s", s)
	}

	// Other words go in the same file, so menus that play it say them.
	st, raw = doJSON(t, app, "PUT", fmt.Sprintf("/%d", g.ID), `{"text":"Thanks for calling us."}`)
	if again := made(raw); st != 200 || again.Status != "" || again.Path != g.Path || again.Text != "Thanks for calling us." || again.VoiceID != "brand" {
		t.Errorf("said again: %d %+v", st, again)
	}
	// Only a new name doesn't speak again.
	if st, raw := doJSON(t, app, "PUT", fmt.Sprintf("/%d", g.ID), `{"name":"Welcome"}`); st != 200 || strings.Contains(string(raw), models.MediaMaking) {
		t.Errorf("rename: %d %s", st, raw)
	}

	// The provider's refusal is the recording's error, and the last good
	// audio still plays.
	status.Store(401)
	_, raw = doJSON(t, app, "PUT", fmt.Sprintf("/%d", g.ID), `{"text":"Hello"}`)
	if bad := made(raw); bad.Status != models.MediaFailed || !strings.Contains(bad.Error, "Invalid API key") || audio.Seconds(g.PlaybackPath) == 0 {
		t.Errorf("refused: %+v", bad)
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
	_, raw = doJSON(t, app, "PUT", fmt.Sprintf("/%d", g.ID), `{"text":"Hello again"}`)
	if bad := made(raw); !strings.Contains(bad.Error, "isn't available") {
		t.Errorf("third party off: %+v", bad)
	}
}
