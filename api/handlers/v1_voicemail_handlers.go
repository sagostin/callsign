package handlers

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

// V1VoicemailAudio returns a voicemail message's recording, the
// audio_url of a voicemail.received event. Needs voicemail:read.
// GET /api/v1/voicemails/:id/audio
func (h *Handler) V1VoicemailAudio(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return middleware.Problem(c, 404, "not_found", "No such voicemail message")
	}
	var m models.VoicemailMessage
	if h.DB.Where("tenant_id = ? AND uuid = ?", middleware.GetTenantID(c), id).First(&m).Error != nil {
		return middleware.Problem(c, 404, "not_found", "No such voicemail message")
	}
	if _, err := os.Stat(m.FilePath); m.FilePath == "" || err != nil {
		return middleware.Problem(c, 410, "audio_gone", "The recording isn't stored any more")
	}
	ext := strings.ToLower(filepath.Ext(m.FilePath))
	ctype := map[string]string{".wav": "audio/wav", ".mp3": "audio/mpeg", ".ogg": "audio/ogg"}[ext]
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	c.Set("Content-Type", ctype)
	c.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="voicemail-%s%s"`, m.UUID, ext))
	return c.SendFile(m.FilePath)
}
