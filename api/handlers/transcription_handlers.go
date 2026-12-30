package handlers

import (
	"encoding/json"
	"errors"
	"math"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/speech"
	"callsign/services/transcription"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

// transcribeStatus maps a refusal to its HTTP status.
func transcribeStatus(err error) int {
	switch {
	case errors.Is(err, transcription.ErrModuleOff), errors.Is(err, transcription.ErrModeOff),
		errors.Is(err, transcription.ErrRecordingModeOff):
		return fiber.StatusForbidden
	case errors.Is(err, transcription.ErrNoProvider), errors.Is(err, transcription.ErrNoOnPremProvider):
		return fiber.StatusServiceUnavailable
	case errors.Is(err, transcription.ErrQuota):
		return fiber.StatusTooManyRequests
	}
	return fiber.StatusUnprocessableEntity
}

// TranscribeVoicemail asks for a message's transcript (the portal's
// Transcribe button). A job already waiting is joined, not repeated.
// POST /api/voicemail/messages/:id/transcribe
func (h *Handler) TranscribeVoicemail(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	m, ok := h.portalMessage(c)
	if !ok {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Message not found"})
	}
	var by *uint
	if claims := middleware.GetClaims(c); claims != nil && claims.UserID != 0 {
		id := claims.UserID
		by = &id
	}
	job, err := transcription.Enqueue(h.DB, transcription.Request{TenantID: tenantID, SourceType: models.AISourceVoicemail,
		SourceID: m.ID, Trigger: models.AITriggerOnDemand, RequestedBy: by})
	if err != nil {
		return c.Status(transcribeStatus(err)).JSON(fiber.Map{"error": err.Error()})
	}
	h.logInfo("API", "Voicemail transcript requested", h.reqFields(c, map[string]interface{}{
		"message_id": m.ID, "job_id": job.ID}))
	h.DB.First(m, m.ID)
	return c.Status(fiber.StatusAccepted).JSON(fiber.Map{"data": m, "job": job.UUID})
}

// transcriptOut is a transcript in the public API.
type transcriptOut struct {
	MessageID string `json:"message_id"`
	// Status is "" (never transcribed), queued, running, done, failed or
	// skipped.
	Status        string           `json:"status"`
	Error         string           `json:"error,omitempty"`
	Text          string           `json:"text,omitempty"`
	Language      string           `json:"language,omitempty"`
	Segments      []speech.Segment `json:"segments,omitempty"`
	TranscribedAt *time.Time       `json:"transcribed_at,omitempty"`
	// Summary is the AI summary, once one was asked for.
	Summary *summaryOut `json:"summary,omitempty"`
}

func (h *Handler) voicemailTranscript(m *models.VoicemailMessage) transcriptOut {
	out := transcriptOut{MessageID: m.UUID.String(), Status: m.TranscriptionStatus, Error: m.TranscriptionError,
		TranscribedAt: m.TranscribedAt, Summary: h.summaryFor(models.AISourceVoicemail, m.ID, m.SummaryStatus, m.SummaryError)}
	if m.TranscriptionStatus == models.AIJobDone {
		out.Text, out.Language = m.Transcription, m.TranscriptionLanguage
		if m.TranscriptionSegments != "" {
			_ = json.Unmarshal([]byte(m.TranscriptionSegments), &out.Segments)
		}
	}
	return out
}

func (h *Handler) v1Voicemail(c *fiber.Ctx) (*models.VoicemailMessage, error) {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return nil, middleware.Problem(c, 404, "not_found", "No such voicemail message")
	}
	var m models.VoicemailMessage
	if h.DB.Where("tenant_id = ? AND uuid = ?", middleware.GetTenantID(c), id).First(&m).Error != nil {
		return nil, middleware.Problem(c, 404, "not_found", "No such voicemail message")
	}
	return &m, nil
}

// V1VoicemailTranscript returns a message's transcript. Needs voicemail:read.
// GET /api/v1/voicemails/:id/transcript
func (h *Handler) V1VoicemailTranscript(c *fiber.Ctx) error {
	m, resp := h.v1Voicemail(c)
	if m == nil {
		return resp
	}
	return c.JSON(h.voicemailTranscript(m))
}

// V1TranscribeVoicemail asks for a message's transcript; the result comes
// in a voicemail.transcribed event, or from GET …/transcript. Needs
// transcripts:write.
// POST /api/v1/voicemails/:id/transcribe
func (h *Handler) V1TranscribeVoicemail(c *fiber.Ctx) error {
	m, resp := h.v1Voicemail(c)
	if m == nil {
		return resp
	}
	_, err := transcription.Enqueue(h.DB, transcription.Request{TenantID: m.TenantID, SourceType: models.AISourceVoicemail,
		SourceID: m.ID, Trigger: models.AITriggerOnDemand})
	if err != nil {
		return v1TranscribeProblem(c, err)
	}
	h.DB.First(m, m.ID)
	return c.Status(fiber.StatusAccepted).JSON(h.voicemailTranscript(m))
}

// transcriptionUsage is the tenant's transcription minutes this month, for
// Usage & Limits; nil when the module is off.
func (h *Handler) transcriptionUsage(tenantID uint) *models.LimitUsage {
	if !models.ModuleEnabled(h.DB, tenantID, models.ModuleTranscription) {
		return nil
	}
	limit := models.TranscriptionSettingsFor(h.DB, tenantID).MinutesPerMonth
	if limit <= 0 {
		limit = -1
	}
	used := int(math.Ceil(transcription.MinutesUsed(h.DB, tenantID, time.Now())))
	return &models.LimitUsage{Resource: "transcription_minutes", Label: "transcription minutes this month",
		Used: used, Limit: limit}
}

// summaryUsage is the tenant's AI summaries this month, for Usage &
// Limits; nil when the module is off.
func (h *Handler) summaryUsage(tenantID uint) *models.LimitUsage {
	if !models.ModuleEnabled(h.DB, tenantID, models.ModuleTranscription) {
		return nil
	}
	limit := models.TranscriptionSettingsFor(h.DB, tenantID).SummariesPerMonth
	if limit <= 0 {
		limit = -1
	}
	return &models.LimitUsage{Resource: "ai_summaries", Label: "AI summaries this month",
		Used: transcription.SummariesUsed(h.DB, tenantID, time.Now()), Limit: limit}
}

// mailboxTranscription is what a mailbox's message list says about
// transcripts, for the Transcribe button.
func (h *Handler) mailboxTranscription(tenantID, boxID uint) transcription.Availability {
	return transcription.VoicemailAvailability(h.DB, tenantID, boxID)
}
