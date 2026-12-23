package handlers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// AI summaries: the Summarize buttons, what the pages and the public API
// get back, and that deleting the audio deletes the summary.
func TestSummaryEndpoints(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.TenantProfile{}, &models.ModuleState{}, &models.SettingValue{},
		&models.SpeechProfile{}, &models.LLMProfile{}, &models.AIJob{}, &models.TranscriptSummary{}, &models.SummaryTemplate{}, &models.VoicemailBox{},
		&models.VoicemailMessage{}, &models.CallRecording{}, &models.Transcription{}, &models.TranscriptionSegment{},
		&models.Extension{}, &models.User{}, &models.APIKey{}, &models.APIIdempotency{}, &models.EventSubscription{}, &models.Connector{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	db.Create(&models.User{ID: 7, TenantID: ptrUint(1), Username: "u7", Email: "u7@t.test", Extension: "1001", Role: models.RoleUser})
	db.Create(&models.Extension{ID: 11, TenantID: 1, Extension: "1001"})
	box := models.VoicemailBox{TenantID: 1, Extension: "1001", ExtensionID: 11}
	db.Create(&box)
	wav := filepath.Join(t.TempDir(), "m.wav")
	os.WriteFile(wav, []byte("RIFF....WAVE"), 0o600)
	msg := models.VoicemailMessage{TenantID: 1, BoxID: box.ID, FilePath: wav, Duration: 8, TranscriptionStatus: models.AIJobDone,
		Transcription: "Hi, it's John. Call me back."}
	db.Create(&msg)
	rec := models.CallRecording{TenantID: 1, CallUUID: "c1", Direction: "inbound", CallerNumber: "+15125550100", CalleeNumber: "1001",
		Duration: 30, FilePath: wav, Channels: 2, StartTime: time.Now()}
	db.Create(&rec)
	secret := models.CallRecording{TenantID: 1, CallUUID: "c2", Direction: "inbound", CalleeNumber: "1001", Duration: 30,
		FilePath: wav, StartTime: time.Now(), IsConfidential: true}
	db.Create(&secret)

	h := &Handler{DB: db}
	as := func(claims *middleware.Claims) *fiber.App {
		app := fiber.New()
		app.Use(func(c *fiber.Ctx) error {
			c.Locals("claims", claims)
			c.Locals("role", claims.Role)
			c.Locals("user_id", claims.UserID)
			c.Locals("tenant_id", uint(1))
			return c.Next()
		})
		app.Post("/vm/:id/summarize", h.SummarizeVoicemail)
		app.Get("/boxes/:ext/messages", h.ListVoicemailMessages)
		app.Post("/rec/:id/summarize", h.SummarizeRecording)
		app.Get("/rec/:id/transcription", h.GetRecordingTranscription)
		app.Delete("/rec/:id", h.DeleteRecording)
		return app
	}
	user := as(&middleware.Claims{UserID: 7, Role: models.RoleUser})
	admin := as(&middleware.Claims{UserID: 1, Role: models.RoleTenantAdmin})
	on := true
	models.SetTenantModule(db, 1, models.ModuleTranscription, &on)
	models.SetTenantModule(db, 1, models.ModuleRecording, &on)
	vmPath := "/vm/" + idText(msg.ID) + "/summarize"

	// No language model: the list says why, the button gets 503.
	if _, raw := doJSON(t, user, "GET", "/boxes/1001/messages", ""); !strings.Contains(string(raw), `"summary":{"available":false`) ||
		!strings.Contains(string(raw), "No language model") {
		t.Fatalf("list without a model: %s", raw)
	}
	if st, _ := doJSON(t, user, "POST", vmPath, ""); st != 503 {
		t.Fatalf("no model: %d", st)
	}
	db.Create(&models.LLMProfile{Name: "Claude", Format: models.LLMFormatAnthropic, Model: "claude-opus-5-6", IsDefault: true, Enabled: true})
	if _, raw := doJSON(t, user, "GET", "/boxes/1001/messages", ""); !strings.Contains(string(raw), `"summary":{"available":true,"mode":"on_demand","provider":"Claude","destination":"api.anthropic.com"}`) {
		t.Fatalf("list: %s", raw)
	}
	if st, raw := doJSON(t, user, "POST", vmPath, ""); st != 202 || !strings.Contains(string(raw), `"summary_status":"queued"`) ||
		!strings.Contains(string(raw), `"summary":{"status":"queued"}`) {
		t.Fatalf("summarize voicemail: %d %s", st, raw)
	}

	// A finished summary, as the list shows it.
	fields := `{"summary":"John wants a call back.","caller_name":"John","callback_number":"","action_items":["Call John"],"urgency":"high"}`
	db.Create(&models.TranscriptSummary{TenantID: 1, SourceType: models.AISourceVoicemail, SourceID: msg.ID, ProfileName: "Claude",
		Model: "claude-opus-5-6", Template: "voicemail", TemplateVersion: 1, Fields: fields, Summary: "John wants a call back."})
	db.Model(&msg).Updates(map[string]interface{}{"summary_status": models.AIJobDone, "summary": "John wants a call back.", "summary_urgency": "high"})
	_, raw := doJSON(t, user, "GET", "/boxes/1001/messages", "")
	var list struct {
		Data      []models.VoicemailMessage `json:"data"`
		Summaries map[string]summaryOut     `json:"summaries"`
	}
	json.Unmarshal(raw, &list)
	s := list.Summaries[idText(msg.ID)]
	if list.Data[0].SummaryUrgency != "high" || s.Status != "done" || s.Fields["urgency"] != "high" || s.Provider != "Claude" || s.SummarizedAt == nil {
		t.Fatalf("list summaries: %s", raw)
	}

	// Mode off.
	off, _ := json.Marshal(models.TranscribeOff)
	models.SetSettingValue(db, models.SettingScopeTenant, 1, models.ModuleTranscription, models.SetSMVoicemailMode, models.SettingSet{Value: off})
	if st, raw := doJSON(t, user, "POST", vmPath, ""); st != 403 || !strings.Contains(string(raw), "turned off") {
		t.Fatalf("off: %d %s", st, raw)
	}

	// Recordings: a plain user may summarize their own call, not a
	// confidential one; asking with no transcript transcribes it first.
	db.Create(&models.SpeechProfile{Name: "Whisper", Format: models.SpeechFormatOpenAI, IsDefault: true, Enabled: true})
	if st, raw := doJSON(t, user, "POST", "/rec/"+idText(rec.ID)+"/summarize", ""); st != 202 || !strings.Contains(string(raw), `"status":"queued"`) ||
		!strings.Contains(string(raw), `"summary":{"status":"queued"}`) {
		t.Fatalf("summarize recording: %d %s", st, raw)
	}
	var kinds []string
	db.Model(&models.AIJob{}).Where("source_type = ? AND source_id = ?", models.AISourceRecording, rec.ID).Order("id").Pluck("kind", &kinds)
	if strings.Join(kinds, ",") != "transcribe,summarize" {
		t.Errorf("jobs %v", kinds)
	}
	if st, _ := doJSON(t, user, "POST", "/rec/"+idText(secret.ID)+"/summarize", ""); st != 403 {
		t.Fatalf("confidential as a user: %d", st)
	}
	if _, raw := doJSON(t, user, "GET", "/rec/"+idText(secret.ID)+"/transcription", ""); !strings.Contains(string(raw), "can summarize a confidential") {
		t.Fatalf("confidential availability: %s", raw)
	}
	if _, raw := doJSON(t, admin, "GET", "/rec/"+idText(rec.ID)+"/transcription", ""); !strings.Contains(string(raw), `"summary":{"available":true`) {
		t.Fatalf("recording availability: %s", raw)
	}

	// Deleting the recording deletes its summary.
	db.Create(&models.TranscriptSummary{TenantID: 1, SourceType: models.AISourceRecording, SourceID: rec.ID, Fields: "{}", Summary: "x"})
	if st, _ := doJSON(t, admin, "DELETE", "/rec/"+idText(rec.ID)+"?kind=call", ""); st != 200 {
		t.Fatalf("delete: %d", st)
	}
	var left int64
	db.Model(&models.TranscriptSummary{}).Where("source_type = ? AND source_id = ?", models.AISourceRecording, rec.ID).Count(&left)
	if left != 0 {
		t.Fatal("summary left behind")
	}

	// Public API.
	keys := tenantApp(1)
	keys.Post("/keys", h.CreateAPIKey)
	st, kraw := doJSON(t, keys, "POST", "/keys", `{"name":"k","scopes":["transcripts:write","voicemail:read"]}`)
	if st != 201 {
		t.Fatalf("key: %d", st)
	}
	i := strings.Index(string(kraw), `"token":"`)
	tok := strings.SplitN(string(kraw)[i+9:], `"`, 2)[0]
	v1 := fiber.New()
	v1.Use(middleware.RequireAPIKey(db, middleware.NewRateLimiter(1000, 1000)))
	v1.Get("/voicemails/:id/transcript", middleware.RequireScope("voicemail:read"), h.V1VoicemailTranscript)
	v1.Post("/voicemails/:id/summarize", middleware.RequireScope("transcripts:write"), h.V1SummarizeVoicemail)
	st, raw, _ = keyRequest(t, v1, "GET", "/voicemails/"+msg.UUID.String()+"/transcript", tok, "")
	if st != 200 || !strings.Contains(string(raw), `"summary":{"status":"done","fields":{`) || !strings.Contains(string(raw), `"template":"voicemail"`) {
		t.Fatalf("v1 transcript: %d %s", st, raw)
	}
	if st, raw, _ := keyRequest(t, v1, "POST", "/voicemails/"+msg.UUID.String()+"/summarize", tok, ""); st != 403 || !strings.Contains(string(raw), "summaries_off") {
		t.Fatalf("v1 summarize, off: %d %s", st, raw)
	}
	auto, _ := json.Marshal(models.TranscribeAutomatic)
	models.SetSettingValue(db, models.SettingScopeTenant, 1, models.ModuleTranscription, models.SetSMVoicemailMode, models.SettingSet{Value: auto})
	db.Where("1 = 1").Delete(&models.AIJob{})
	if st, raw, _ := keyRequest(t, v1, "POST", "/voicemails/"+msg.UUID.String()+"/summarize", tok, ""); st != 202 || !strings.Contains(string(raw), `"status":"queued"`) {
		t.Fatalf("v1 summarize: %d %s", st, raw)
	}
}
