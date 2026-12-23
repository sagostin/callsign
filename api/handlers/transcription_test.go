package handlers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

func TestVoicemailTranscribe(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.TenantProfile{}, &models.ModuleState{}, &models.SettingValue{},
		&models.SpeechProfile{}, &models.AIJob{}, &models.VoicemailBox{}, &models.VoicemailMessage{}, &models.Extension{},
		&models.User{}, &models.APIKey{}, &models.APIIdempotency{}, &models.EventSubscription{}, &models.Connector{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	db.Create(&models.User{ID: 7, TenantID: ptrUint(1), Username: "u7", Email: "u7@t.test", Extension: "1001", Role: models.RoleUser})
	mineBox := models.VoicemailBox{TenantID: 1, Extension: "1001", ExtensionID: 11}
	otherBox := models.VoicemailBox{TenantID: 1, Extension: "1002", ExtensionID: 12}
	db.Create(&mineBox)
	db.Create(&otherBox)
	wav := filepath.Join(t.TempDir(), "m.wav")
	os.WriteFile(wav, []byte("RIFF....WAVE"), 0o600)
	mine := models.VoicemailMessage{TenantID: 1, BoxID: mineBox.ID, FilePath: wav, Duration: 8}
	other := models.VoicemailMessage{TenantID: 1, BoxID: otherBox.ID, FilePath: wav, Duration: 8}
	db.Create(&mine)
	db.Create(&other)

	h := &Handler{DB: db}
	as := func(claims *middleware.Claims) *fiber.App {
		app := fiber.New()
		app.Use(func(c *fiber.Ctx) error {
			c.Locals("claims", claims)
			c.Locals("role", claims.Role)
			c.Locals("tenant_id", uint(1))
			return c.Next()
		})
		app.Post("/vm/:id/transcribe", h.TranscribeVoicemail)
		app.Get("/boxes/:ext/messages", h.ListVoicemailMessages)
		return app
	}
	user := as(&middleware.Claims{UserID: 7, Role: models.RoleUser})
	ext := as(&middleware.Claims{Role: models.RoleUser, ExtensionID: ptrUint(12)})
	admin := as(&middleware.Claims{UserID: 1, Role: models.RoleTenantAdmin})
	path := func(m models.VoicemailMessage) string { return "/vm/" + idText(m.ID) + "/transcribe" }

	// The module is off by default.
	if st, raw := doJSON(t, user, "POST", path(mine), ""); st != 403 || !strings.Contains(string(raw), "isn't turned on") {
		t.Fatalf("module off: %d %s", st, raw)
	}
	_, raw := doJSON(t, user, "GET", "/boxes/1001/messages", "")
	if !strings.Contains(string(raw), `"transcription":{"available":false`) {
		t.Fatalf("list: %s", raw)
	}
	on := true
	models.SetTenantModule(db, 1, models.ModuleTranscription, &on)
	if st, raw := doJSON(t, user, "POST", path(mine), ""); st != 503 || !strings.Contains(string(raw), "Speech Providers") {
		t.Fatalf("no provider: %d %s", st, raw)
	}
	db.Create(&models.SpeechProfile{Name: "Whisper", Format: models.SpeechFormatOpenAI, IsDefault: true, Enabled: true, TimeoutSec: 5, MaxFileMB: 25})

	// Someone else's mailbox looks like it doesn't exist.
	if st, _ := doJSON(t, user, "POST", path(other), ""); st != 404 {
		t.Fatalf("user, other box: %d", st)
	}
	if st, _ := doJSON(t, ext, "POST", path(mine), ""); st != 404 {
		t.Fatalf("extension login, other box: %d", st)
	}
	st, raw := doJSON(t, user, "POST", path(mine), "")
	var res struct {
		Data models.VoicemailMessage
		Job  string
	}
	json.Unmarshal(raw, &res)
	if st != 202 || res.Data.TranscriptionStatus != models.AIJobQueued || res.Job == "" {
		t.Fatalf("own box: %d %s", st, raw)
	}
	var job models.AIJob
	db.First(&job)
	if job.Trigger != models.AITriggerOnDemand || job.RequestedBy == nil || *job.RequestedBy != 7 {
		t.Fatalf("job: %+v", job)
	}
	if st, _ := doJSON(t, ext, "POST", path(other), ""); st != 202 {
		t.Fatalf("extension login, own box: %d", st)
	}
	if st, _ := doJSON(t, admin, "POST", path(other), ""); st != 202 {
		t.Fatalf("admin: %d", st)
	}
	var n int64
	db.Model(&models.AIJob{}).Count(&n)
	if n != 2 {
		t.Fatalf("%d jobs, want 2 (the second ask joined)", n)
	}
	_, raw = doJSON(t, user, "GET", "/boxes/1001/messages", "")
	if !strings.Contains(string(raw), `"available":true`) || !strings.Contains(string(raw), `"provider":"Whisper"`) {
		t.Fatalf("list: %s", raw)
	}

	// Usage & Limits shows the month's minutes once the module is on.
	db.Model(&models.AIJob{}).Where("id = ?", job.ID).Updates(map[string]interface{}{"state": models.AIJobDone, "billed_sec": 61})
	if u := h.transcriptionUsage(1); u == nil || u.Resource != "transcription_minutes" || u.Used != 2 || u.Limit != -1 {
		t.Fatalf("usage: %+v", u)
	}

	// Public API.
	keys := tenantApp(1)
	keys.Post("/keys", h.CreateAPIKey)
	token := func(scopes string) string {
		st, raw := doJSON(t, keys, "POST", "/keys", `{"name":"k","scopes":[`+scopes+`]}`)
		if st != 201 {
			t.Fatalf("key: %d %s", st, raw)
		}
		i := strings.Index(string(raw), `"token":"`)
		return strings.SplitN(string(raw)[i+9:], `"`, 2)[0]
	}
	readTok, writeTok := token(`"voicemail:read"`), token(`"transcripts:write"`)
	v1 := fiber.New()
	v1.Use(middleware.RequireAPIKey(db, middleware.NewRateLimiter(1000, 1000)))
	v1.Get("/voicemails/:id/transcript", middleware.RequireScope("voicemail:read"), h.V1VoicemailTranscript)
	v1.Post("/voicemails/:id/transcribe", middleware.RequireScope("transcripts:write"), h.V1TranscribeVoicemail)

	db.Model(&models.VoicemailMessage{}).Where("id = ?", mine.ID).Updates(map[string]interface{}{
		"transcription_status": models.AIJobDone, "transcription": "Call me back", "transcription_language": "en",
		"transcription_segments": `[{"start":0,"end":1,"text":"Call me back"}]`})
	st, raw, _ = keyRequest(t, v1, "GET", "/voicemails/"+mine.UUID.String()+"/transcript", readTok, "")
	if st != 200 || !strings.Contains(string(raw), `"status":"done"`) || !strings.Contains(string(raw), `"text":"Call me back"`) ||
		!strings.Contains(string(raw), `"segments":[{"start":0,"end":1,"text":"Call me back"}]`) {
		t.Fatalf("transcript: %d %s", st, raw)
	}
	if st, raw, _ := keyRequest(t, v1, "POST", "/voicemails/"+mine.UUID.String()+"/transcribe", readTok, ""); st != 403 {
		t.Fatalf("read key transcribing: %d %s", st, raw)
	}
	// Done already: asking again transcribes it again.
	st, raw, _ = keyRequest(t, v1, "POST", "/voicemails/"+mine.UUID.String()+"/transcribe", writeTok, "")
	if st != 202 || !strings.Contains(string(raw), `"status":"queued"`) {
		t.Fatalf("v1 transcribe: %d %s", st, raw)
	}
	off := false
	models.SetTenantModule(db, 1, models.ModuleTranscription, &off)
	st, raw, _ = keyRequest(t, v1, "POST", "/voicemails/"+other.UUID.String()+"/transcribe", writeTok, "")
	if st != 403 || problemCode(raw) != "transcription_off" {
		t.Fatalf("v1 module off: %d %s", st, raw)
	}
}

func ptrUint(v uint) *uint { return &v }
