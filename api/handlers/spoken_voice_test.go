package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"callsign/config"
	"callsign/models"
	"callsign/services/esl"
	"callsign/services/tts"
)

// A tenant picks its voice, hears it, and its menus are ready in it.
func TestSpokenVoice(t *testing.T) {
	audioRoots(t)
	var mu sync.Mutex
	var said []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/voices" {
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"voices":[{"voice_id":"brand","name":"Brand"}]}`))
			return
		}
		b := make([]byte, 4096)
		n, _ := r.Body.Read(b)
		mu.Lock()
		said = append(said, r.URL.Path+" "+string(b[:n]))
		mu.Unlock()
		w.Header().Set("Content-Type", "audio/pcm")
		w.Write(make([]byte, 16000))
	}))
	defer srv.Close()
	heard := func(text string) int {
		mu.Lock()
		defer mu.Unlock()
		n := 0
		for _, s := range said {
			if strings.Contains(s, "/text-to-speech/brand") && strings.Contains(s, `"`+text+`"`) {
				n++
			}
		}
		return n
	}
	waitFor := func(text string) {
		t.Helper()
		for i := 0; i < 200 && heard(text) == 0; i++ {
			time.Sleep(20 * time.Millisecond)
		}
		if heard(text) != 1 {
			t.Errorf("%q was said %d times", text, heard(text))
		}
	}

	db := newTestDB(t, &models.Tenant{}, &models.TenantProfile{}, &models.ModuleState{}, &models.SettingValue{}, &models.SpeechProfile{}, &models.SpeechUsage{},
		&models.IVRMenu{}, &models.IVRMenuOption{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	db.Create(&models.SpeechProfile{Name: "Cloud", Format: models.SpeechFormatElevenLabs, BaseURL: srv.URL, Enabled: true, Speaks: true, TimeoutSec: 5})
	two := uint(2)
	db.Create(&models.SpeechProfile{TenantID: &two, Name: "Theirs", Format: models.SpeechFormatElevenLabs, BaseURL: srv.URL, Enabled: true, Speaks: true, TimeoutSec: 5})
	speaker, err := tts.NewService(&config.Config{TTSCachePath: t.TempDir()}, db)
	if err != nil {
		t.Fatal(err)
	}
	menu := models.IVRMenu{TenantID: 1, Name: "Main", Extension: "500", Enabled: true, FlowData: models.IVRFlowData{Nodes: []models.IVRFlowNode{
		{ID: "a", Type: models.IVRNodeGather, Config: map[string]interface{}{"ttsText": "Press one.", "ttsVoice": "kal"}},
		{ID: "b", Type: models.IVRNodePlayTTS, Config: map[string]interface{}{"text": "Hello ${caller_id_name}"}},
		{ID: "c", Type: models.IVRNodePlayTTS, Config: map[string]interface{}{"text": "Robot.", "voice": "flite|kal"}},
	}}}
	db.Create(&menu)

	h := &Handler{DB: db, Config: &config.Config{}, ESLManager: &esl.Manager{TTS: speaker}}
	app := tenantApp(1)
	app.Get("/values", h.GetTenantSettingValues)
	app.Put("/values/:module/:key", h.SetTenantSettingValue)
	app.Post("/listen", h.ListenToVoice)
	const path = "/values/call_handling/spoken_voice"

	if st, raw := doJSON(t, app, "GET", "/values", ""); st != 200 || !strings.Contains(string(raw), `{"value":"profile:1|brand","label":"Cloud: Brand"}`) || strings.Contains(string(raw), "Theirs") {
		t.Fatalf("choices: %d %.600s", st, raw)
	}
	for _, v := range []string{"profile:2|brand", "profile:9|x", "loud", "flite|nobody", "flite|kal|x"} {
		if st, _ := doJSON(t, app, "PUT", path, `{"value":"`+v+`"}`); st != 400 {
			t.Errorf("%s: %d", v, st)
		}
	}
	if len(said) != 0 {
		t.Fatalf("sent before a voice was chosen: %v", said)
	}
	if st, raw := doJSON(t, app, "PUT", path, `{"value":"profile:1|brand"}`); st != 200 {
		t.Fatalf("set: %d %s", st, raw)
	}
	// Its menus are made ready, but for what's filled in during a call and
	// steps with a voice of their own.
	waitFor("Press one.")

	if st, raw := doJSON(t, app, "POST", "/listen", `{"text":"Hi ${caller_id_name}"}`); st != 200 || !strings.HasPrefix(string(raw), "RIFF") {
		t.Errorf("listen: %d %.80s", st, raw)
	}
	waitFor("Hi caller id name")
	if st, _ := doJSON(t, app, "POST", "/listen", `{"voice":"profile:2|brand"}`); st != 400 {
		t.Errorf("another tenant's voice: %d", st)
	}
	app.Get("/usage", h.GetTenantUsage)
	db.AutoMigrate(&models.Extension{}, &models.Device{}, &models.Queue{}, &models.Conference{}, &models.RingGroup{}, &models.VoicemailBox{}, &models.FaxBox{}, &models.User{}, &models.CallRecording{})
	db.Model(&models.Tenant{}).Where("id = 1").Update("settings", `{"spoken_characters":1030}`)
	db.Model(&models.SpeechUsage{}).Where("tenant_id = 1").Update("characters", 1027)
	if st, raw := doJSON(t, app, "GET", "/usage", ""); st != 200 || !strings.Contains(string(raw), `"used":1027,"limit":1030,"text":"1,027 of 1,030"`) {
		t.Errorf("usage: %d %s", st, raw)
	}
	if st, _ := doJSON(t, app, "POST", "/listen", `{"text":"Past the limit"}`); st != 429 {
		t.Errorf("listening past the limit: %d", st)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(said) != 2 {
		t.Errorf("said: %v", said)
	}
}
