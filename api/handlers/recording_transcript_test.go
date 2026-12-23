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

// Recording transcripts: who may ask, confidential recordings, what the
// page and the public API get back.
func TestRecordingTranscriptEndpoints(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.TenantProfile{}, &models.ModuleState{}, &models.SettingValue{},
		&models.SpeechProfile{}, &models.AIJob{}, &models.CallRecording{}, &models.Transcription{}, &models.TranscriptionSegment{},
		&models.Extension{}, &models.User{}, &models.APIKey{}, &models.APIIdempotency{}, &models.EventSubscription{}, &models.Connector{},
		&models.TranscriptSummary{}, &models.SummaryTemplate{}, &models.LLMProfile{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	db.Create(&models.User{ID: 7, TenantID: ptrUint(1), Username: "u7", Email: "u7@t.test", Extension: "1001", Role: models.RoleUser})
	ext := models.Extension{ID: 11, TenantID: 1, Extension: "1001"}
	db.Create(&ext)
	wav := filepath.Join(t.TempDir(), "r.wav")
	os.WriteFile(wav, []byte("RIFF....WAVE"), 0o600)
	mk := func(callee string, confidential bool) models.CallRecording {
		r := models.CallRecording{TenantID: 1, CallUUID: "c-" + callee, Direction: "inbound", CallerNumber: "+15125550100",
			CalleeNumber: callee, Duration: 30, FilePath: wav, Channels: 2, StartTime: time.Now(), IsConfidential: confidential}
		db.Create(&r)
		return r
	}
	mine, other, secret := mk("1001", false), mk("1002", false), mk("1001", true)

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
		app.Get("/rec", h.ListRecordings)
		app.Get("/rec/:id/transcription", h.GetRecordingTranscription)
		app.Post("/rec/:id/transcribe", h.TranscribeRecording)
		return app
	}
	user := as(&middleware.Claims{UserID: 7, Role: models.RoleUser})
	admin := as(&middleware.Claims{UserID: 1, Role: models.RoleTenantAdmin})
	tr := func(r models.CallRecording) string { return "/rec/" + idText(r.ID) + "/transcribe" }

	on := true
	models.SetTenantModule(db, 1, models.ModuleRecording, &on)
	models.SetTenantModule(db, 1, models.ModuleTranscription, &on)
	db.Create(&models.SpeechProfile{Name: "Deepgram", Format: models.SpeechFormatDeepgram, APIKeyEncrypted: models.SealSecret("k"),
		IsDefault: true, Enabled: true})

	// The list says the button can be used, and names the provider.
	if _, raw := doJSON(t, user, "GET", "/rec?kind=call", ""); !strings.Contains(string(raw), `"transcription":{"available":true,"mode":"on_demand"`) ||
		!strings.Contains(string(raw), `"provider":"Deepgram"`) {
		t.Fatalf("list: %s", raw)
	}

	// A plain user: their own calls only, and not confidential ones.
	if st, raw := doJSON(t, user, "POST", tr(mine), ""); st != 202 || !strings.Contains(string(raw), `"status":"queued"`) {
		t.Fatalf("own recording: %d %s", st, raw)
	}
	if st, _ := doJSON(t, user, "POST", tr(other), ""); st != 404 {
		t.Fatalf("someone else's recording: %d", st)
	}
	if st, _ := doJSON(t, user, "POST", tr(secret), ""); st != 403 {
		t.Fatalf("confidential, as a user: %d", st)
	}
	if _, raw := doJSON(t, user, "GET", "/rec/"+idText(secret.ID)+"/transcription", ""); !strings.Contains(string(raw), `"available":false`) ||
		!strings.Contains(string(raw), "confidential") {
		t.Fatalf("confidential availability for a user: %s", raw)
	}
	// A tenant admin may, confidential included.
	if st, raw := doJSON(t, admin, "POST", tr(secret), ""); st != 202 {
		t.Fatalf("confidential, as an admin: %d %s", st, raw)
	}
	if st, _ := doJSON(t, admin, "POST", tr(other), ""); st != 202 {
		t.Fatalf("admin, any recording: %d", st)
	}

	// The transcript, as the page reads it.
	trow := models.Transcription{TenantID: 1, CallRecordingID: mine.ID, Status: models.AIJobDone, FullText: "Caller: Hi\nDana: Hello",
		Language: "en", Provider: "deepgram"}
	db.Create(&trow)
	db.Create(&models.TranscriptionSegment{TranscriptionID: trow.ID, StartMs: 500, EndMs: 1200, Speaker: "Caller", Text: "Hi"})
	db.Create(&models.TranscriptionSegment{TranscriptionID: trow.ID, StartMs: 65000, EndMs: 66000, Speaker: "Dana", Text: "Hello"})
	db.Model(&models.CallRecording{}).Where("id = ?", mine.ID).Update("transcription_status", models.AIJobDone)
	st, raw := doJSON(t, user, "GET", "/rec/"+idText(mine.ID)+"/transcription", "")
	if st != 200 || !strings.Contains(string(raw), `"status":"done"`) ||
		!strings.Contains(string(raw), `{"speaker":"Dana","time":"1:05","start":65,"end":66,"text":"Hello"}`) {
		t.Fatalf("transcript: %d %s", st, raw)
	}

	// Deleting a recording deletes what was said in it.
	del := as(&middleware.Claims{UserID: 1, Role: models.RoleTenantAdmin})
	del.Delete("/rec/:id", h.DeleteRecording)
	spare := mk("1009", false)
	strow := models.Transcription{TenantID: 1, CallRecordingID: spare.ID, FullText: "secret"}
	db.Create(&strow)
	db.Create(&models.TranscriptionSegment{TranscriptionID: strow.ID, Text: "secret"})
	if st, _ := doJSON(t, del, "DELETE", "/rec/"+idText(spare.ID)+"?kind=call", ""); st != 200 {
		t.Fatalf("delete: %d", st)
	}
	var left int64
	db.Unscoped().Model(&models.Transcription{}).Where("call_recording_id = ?", spare.ID).Count(&left)
	var segLeft int64
	db.Unscoped().Model(&models.TranscriptionSegment{}).Where("transcription_id = ?", strow.ID).Count(&segLeft)
	if left != 0 || segLeft != 0 {
		t.Fatalf("transcript left behind: %d rows, %d segments", left, segLeft)
	}

	// Public API: keys can't see confidential recordings at all.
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
	readTok, writeTok := token(`"recordings:read"`), token(`"transcripts:write"`)
	v1 := fiber.New()
	v1.Use(middleware.RequireAPIKey(db, middleware.NewRateLimiter(1000, 1000)))
	v1.Get("/recordings/:id/transcript", middleware.RequireScope("recordings:read"), h.V1RecordingTranscript)
	v1.Get("/recordings/:id/audio", middleware.RequireScope("recordings:read"), h.V1RecordingAudio)
	v1.Post("/recordings/:id/transcribe", middleware.RequireScope("transcripts:write"), h.V1TranscribeRecording)

	st, raw, _ = keyRequest(t, v1, "GET", "/recordings/"+mine.UUID.String()+"/transcript", readTok, "")
	if st != 200 || !strings.Contains(string(raw), `"text":"Caller: Hi\nDana: Hello"`) || !strings.Contains(string(raw), `"recording_id":"`+mine.UUID.String()) {
		t.Fatalf("v1 transcript: %d %s", st, raw)
	}
	if st, _, _ := keyRequest(t, v1, "GET", "/recordings/"+secret.UUID.String()+"/transcript", readTok, ""); st != 404 {
		t.Fatalf("v1 confidential: %d", st)
	}
	if st, _, _ := keyRequest(t, v1, "GET", "/recordings/"+mine.UUID.String()+"/audio", writeTok, ""); st != 403 {
		t.Fatalf("v1 audio without recordings:read: %d", st)
	}
	db.Where("1 = 1").Delete(&models.AIJob{})
	if st, raw, _ := keyRequest(t, v1, "POST", "/recordings/"+other.UUID.String()+"/transcribe", writeTok, ""); st != 202 ||
		!strings.Contains(string(raw), `"status":"queued"`) {
		t.Fatalf("v1 transcribe: %d %s", st, raw)
	}
	raw0, _ := json.Marshal(models.TranscribeOff)
	models.SetSettingValue(db, models.SettingScopeTenant, 1, models.ModuleTranscription, models.SetTRRecordingMode, models.SettingSet{Value: raw0})
	if st, raw, _ := keyRequest(t, v1, "POST", "/recordings/"+mine.UUID.String()+"/transcribe", writeTok, ""); st != 403 ||
		!strings.Contains(string(raw), "transcription_off") {
		t.Fatalf("v1 transcribe, mode off: %d %s", st, raw)
	}
}
