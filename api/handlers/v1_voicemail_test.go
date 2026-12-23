package handlers

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

func TestV1VoicemailAudio(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.APIKey{}, &models.APIIdempotency{}, &models.VoicemailMessage{},
		&models.EventSubscription{}, &models.Connector{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	db.Create(&models.Tenant{ID: 2, Name: "U", Domain: "u.test", Enabled: true})
	dir := t.TempDir()
	wav := filepath.Join(dir, "msg.wav")
	os.WriteFile(wav, []byte("RIFF....WAVEfmt "), 0o600)
	mine := models.VoicemailMessage{TenantID: 1, BoxID: 1, FilePath: wav, Duration: 4}
	gone := models.VoicemailMessage{TenantID: 1, BoxID: 1, FilePath: filepath.Join(dir, "deleted.wav")}
	theirs := models.VoicemailMessage{TenantID: 2, BoxID: 2, FilePath: wav}
	for _, m := range []*models.VoicemailMessage{&mine, &gone, &theirs} {
		db.Create(m)
	}

	h := &Handler{DB: db}
	admin := tenantApp(1)
	admin.Post("/keys", h.CreateAPIKey)
	token := func(scopes string) string {
		st, raw := doJSON(t, admin, "POST", "/keys", `{"name":"k","scopes":[`+scopes+`]}`)
		if st != 201 {
			t.Fatalf("key: %d %s", st, raw)
		}
		i := strings.Index(string(raw), `"token":"`)
		return strings.SplitN(string(raw)[i+9:], `"`, 2)[0]
	}
	vmTok, faxTok := token(`"voicemail:read"`), token(`"faxes:read"`)

	v1 := fiber.New()
	v1.Use(middleware.RequireAPIKey(db, middleware.NewRateLimiter(1000, 1000)))
	v1.Get("/voicemails/:id/audio", middleware.RequireScope("voicemail:read"), h.V1VoicemailAudio)

	st, raw, hdr := keyRequest(t, v1, "GET", "/voicemails/"+mine.UUID.String()+"/audio", vmTok, "")
	if st != 200 || hdr["Content-Type"] != "audio/wav" || !strings.HasPrefix(string(raw), "RIFF") ||
		!strings.Contains(hdr["Content-Disposition"], mine.UUID.String()) {
		t.Fatalf("audio: %d %v", st, hdr)
	}
	for _, c := range []struct {
		id, tok string
		st      int
		code    string
	}{
		{mine.UUID.String(), faxTok, 403, "insufficient_scope"},
		{theirs.UUID.String(), vmTok, 404, "not_found"},
		{uuid.NewString(), vmTok, 404, "not_found"},
		{"nope", vmTok, 404, "not_found"},
		{gone.UUID.String(), vmTok, 410, "audio_gone"},
	} {
		if st, raw, _ := keyRequest(t, v1, "GET", "/voicemails/"+c.id+"/audio", c.tok, ""); st != c.st || problemCode(raw) != c.code {
			t.Errorf("%s: %d %s", c.id, st, raw)
		}
	}
}
