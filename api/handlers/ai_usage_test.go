package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"callsign/config"
	"callsign/middleware"
	"callsign/models"
	"callsign/services/audio"
	"callsign/services/esl"
	"callsign/services/tts"
	"callsign/utils/egress"

	"github.com/gofiber/fiber/v2"
)

// Text is heard first and then saved as a recording, a mailbox's greeting or
// a person's own: made, and counted, once. What was used is there by tenant,
// provider and month.
func TestSpokenOnceAndCounted(t *testing.T) {
	audioRoots(t)
	root := esl.VoicemailRoot
	esl.VoicemailRoot = t.TempDir()
	defer func() { esl.VoicemailRoot = root }()
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/voices" {
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"voices":[]}`))
			return
		}
		asked.Add(1)
		w.Header().Set("Content-Type", "audio/pcm")
		w.Write(make([]byte, 16000))
	}))
	defer srv.Close()
	egress.SetAllowedCIDRs([]string{"127.0.0.0/8"})
	t.Cleanup(func() { egress.SetAllowedCIDRs(nil) })

	db := newTestDB(t, &models.Tenant{}, &models.TenantProfile{}, &models.ModuleState{}, &models.SettingValue{}, &models.SpeechProfile{},
		&models.SpeechUsage{}, &models.SpokenByProvider{}, &models.AIJob{}, &models.GreetingScript{}, &models.MediaFile{}, &models.Extension{},
		&models.VoicemailBox{}, &models.VoicemailMessage{}, &models.OnCallList{})
	db.Create(&models.Tenant{ID: 1, Name: "Acme", Domain: "t.test", Enabled: true, Settings: `{"spoken_characters":30}`})
	db.Create(&models.Tenant{ID: 2, Name: "Beta", Domain: "u.test", Enabled: true})
	ext := models.Extension{TenantID: 1, Extension: "101", Enabled: true}
	db.Create(&ext)
	db.Create(&models.VoicemailBox{TenantID: 1, Extension: "101"})
	ours := models.SpeechProfile{Name: "Ours", Format: models.SpeechFormatElevenLabs, BaseURL: srv.URL, Enabled: true, Speaks: true, TimeoutSec: 5}
	db.Create(&ours)
	one := uint(1)
	theirs := models.SpeechProfile{TenantID: &one, Name: "Theirs", Format: models.SpeechFormatElevenLabs, BaseURL: srv.URL, Enabled: true, Speaks: true, TimeoutSec: 5}
	db.Create(&theirs)

	cfg := &config.Config{MediaBasePath: t.TempDir(), TTSCachePath: t.TempDir()}
	s, err := tts.NewService(cfg, db)
	if err != nil {
		t.Fatal(err)
	}
	h := &Handler{DB: db, Config: cfg, ESLManager: &esl.Manager{TTS: s}}
	app := tenantApp(1)
	app.Get("/voices", h.ListTTSVoices)
	app.Post("/listen", h.ListenToVoice)
	app.Post("/speak", h.SpeakMediaFile)
	app.Post("/boxes/:ext/greeting", h.UploadMailboxGreeting)
	app.Get("/usage", h.GetTenantAIUsage)
	app.Get("/system/usage", h.GetAIUsage)
	me := fiber.New()
	me.Use(func(c *fiber.Ctx) error {
		c.Locals("claims", &middleware.Claims{TenantID: &one, ExtensionID: &ext.ID, Role: models.RoleUser})
		return c.Next()
	})
	me.Post("/listen", h.ListenToGreeting)
	me.Post("/greetings", h.CreateUserGreeting)

	used := func(want int64, asks int32) {
		t.Helper()
		if n, _ := models.SpokenCharacters(db, 1, time.Now()); n != want || asked.Load() != asks {
			t.Errorf("%d characters and %d asked, want %d and %d", n, asked.Load(), want, asks)
		}
	}
	ok := func(app *fiber.App, path, body string, want int) []byte {
		t.Helper()
		st, raw := doJSON(t, app, "POST", path, body)
		if st != want {
			t.Fatalf("POST %s %s: %d %s", path, body, st, raw)
		}
		return raw
	}
	greeting := func() string {
		var b models.VoicemailBox
		db.Where("tenant_id = 1 AND extension = ?", "101").First(&b)
		return b.GreetingPath
	}
	voice := fmt.Sprintf("profile:%d", ours.ID)

	// Heard twice, then a recording: 10 characters.
	ok(app, "/listen", `{"voice":"`+voice+`|brand","text":"Hello you."}`, 200)
	ok(app, "/listen", `{"voice":"`+voice+`|brand","text":"Hello you."}`, 200)
	used(10, 1)
	var rec struct{ Data models.MediaFile }
	json.Unmarshal(ok(app, "/speak", `{"name":"R","text":"Hello you.","provider":"`+voice+`","voice_id":"brand","speed":1}`, 201), &rec)
	for i := 0; i < 200; i++ {
		rec.Data.Status = ""
		if db.First(&rec.Data, rec.Data.ID); rec.Data.Status != models.MediaMaking {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if rec.Data.Status != "" || audio.Seconds(rec.Data.PlaybackPath) == 0 {
		t.Errorf("recording: %+v", rec.Data)
	}
	used(10, 1)
	// Another speed is another sound.
	ok(app, "/listen", `{"voice":"`+voice+`|brand","text":"Hello you.","speed":1.2}`, 200)
	used(20, 2)

	// A mailbox's greeting from text.
	ok(app, "/boxes/101/greeting", `{"text":"Hello you.","provider":"`+voice+`","voice_id":"brand","speed":1.2}`, 200)
	first := greeting()
	if used(20, 2); audio.Seconds(first) == 0 {
		t.Errorf("greeting %q has no sound", first)
	}
	for body, want := range map[string]int{`{"text":" "}`: 400, `{"text":"Hi","provider":"profile:99"}`: 400,
		`{"text":"Far more than is left of it","provider":"` + voice + `"}`: 429} {
		if ok(app, "/boxes/101/greeting", body, want); greeting() != first {
			t.Errorf("%s changed the greeting", body)
		}
	}
	// What a browser records is converted.
	sound, _ := os.ReadFile(first)
	ogg := t.TempDir() + "/r.ogg"
	if _, err := audio.Convert(t.Context(), first, audio.Out{Path: ogg, Rate: audio.VoiceRate}); err == nil {
		sound, _ = os.ReadFile(ogg)
	}
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	f, _ := w.CreateFormFile("file", "recording.webm")
	f.Write(sound)
	w.Close()
	req := httptest.NewRequest("POST", "/boxes/101/greeting", &b)
	req.Header.Set("Content-Type", w.FormDataContentType())
	if resp, err := app.Test(req, 10000); err != nil || resp.StatusCode != 200 {
		raw, _ := io.ReadAll(resp.Body)
		t.Errorf("recorded: %v %s", err, raw)
	} else if _, err := os.Stat(first); err == nil || audio.Seconds(greeting()) == 0 {
		t.Errorf("recorded greeting %q, old one: %v", greeting(), err)
	}

	// A person's own, heard, then made and used.
	ok(me, "/listen", `{"voice":"`+voice+`|brand","text":"It's me"}`, 200)
	raw := ok(me, "/greetings", `{"name":"Me","script_text":"It's me","provider":"`+voice+`","voice_id":"brand","speed":1,"use":true}`, 201)
	if !strings.Contains(string(raw), `"active":true`) || !strings.Contains(string(raw), greeting()) {
		t.Errorf("made and used: %s", raw)
	}
	used(27, 3)

	// Its own provider isn't counted towards the limit, but is shown.
	ok(app, "/listen", fmt.Sprintf(`{"voice":"profile:%d|brand","text":"Theirs"}`, theirs.ID), 200)
	used(27, 4)
	if _, raw := doJSON(t, app, "GET", "/voices", ""); !strings.Contains(string(raw), `"spoken":{"limit":30,"used":27}`) {
		t.Errorf("what's left isn't there: %s", raw)
	}
	// The shared recordings have no tenant.
	if _, err := tts.Speak(t.Context(), db, 0, &ours, "Shared", "", 1); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	last := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).Add(-time.Hour)
	db.Create(&[]models.AIJob{
		{TenantID: 1, Kind: models.AIJobTranscribe, State: models.AIJobDone, BilledSec: 90, CreatedAt: now},
		{TenantID: 1, Kind: models.AIJobTranscribe, State: models.AIJobFailed, BilledSec: 90, CreatedAt: now},
		{TenantID: 1, Kind: models.AIJobSummarize, State: models.AIJobDone, BYOK: true, CreatedAt: now},
		{TenantID: 1, Kind: models.AIJobSummarize, State: models.AIJobDone, CreatedAt: last},
		{TenantID: 2, Kind: models.AIJobSummarize, State: models.AIJobDone, CreatedAt: now},
	})
	var out struct {
		Data      []aiUsage
		Providers []struct {
			Name              string
			Characters, Times int64
		}
	}
	get := func(path string) {
		t.Helper()
		out.Data, out.Providers = nil, nil
		st, raw := doJSON(t, app, "GET", path, "")
		if json.Unmarshal(raw, &out); st != 200 {
			t.Fatalf("%s: %d %s", path, st, raw)
		}
	}
	this, before := now.Format("2006-01"), last.Format("2006-01")
	get("/usage")
	if len(out.Data) != 2 || out.Data[0] != (aiUsage{TenantID: 1, Month: this, Characters: 27, OwnCharacters: 6, Minutes: 1.5, OwnSummaries: 1}) ||
		out.Data[1] != (aiUsage{TenantID: 1, Month: before, Summaries: 1}) {
		t.Errorf("tenant: %+v", out.Data)
	}
	get("/system/usage")
	if len(out.Data) != 3 || out.Data[0].Tenant != "Acme" || out.Data[0].CharacterLimit != 30 || out.Data[1].Tenant != "" || out.Data[1].Characters != 6 || out.Data[2].Tenant != "Beta" {
		t.Errorf("system: %+v", out.Data)
	}
	if len(out.Providers) != 1 || out.Providers[0].Name != "Ours" || out.Providers[0].Characters != 33 || out.Providers[0].Times != 4 {
		t.Errorf("providers: %+v", out.Providers)
	}
	get("/system/usage?month=" + before)
	if len(out.Data) != 1 || out.Data[0].Summaries != 1 {
		t.Errorf("last month: %+v", out.Data)
	}
	if st, _ := doJSON(t, app, "GET", "/system/usage?month=x", ""); st != 400 {
		t.Errorf("a wrong month: %d", st)
	}
}
