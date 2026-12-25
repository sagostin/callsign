package handlers

import (
	"fmt"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/transcription"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

// transcriptLine is one turn of a call transcript.
type transcriptLine struct {
	Speaker string  `json:"speaker,omitempty"`
	Time    string  `json:"time"` // "1:05", from the start of the recording
	Start   float64 `json:"start"`
	End     float64 `json:"end"`
	Text    string  `json:"text"`
}

// recordingTranscriptOut is a call recording's transcript, in the portal and
// the public API alike.
type recordingTranscriptOut struct {
	RecordingID string `json:"recording_id"`
	// Status is "" (never transcribed), queued, running, done, failed or
	// skipped.
	Status        string           `json:"status"`
	Error         string           `json:"error,omitempty"`
	Text          string           `json:"text,omitempty"`
	Language      string           `json:"language,omitempty"`
	Lines         []transcriptLine `json:"lines,omitempty"`
	Provider      string           `json:"provider,omitempty"`
	TranscribedAt *time.Time       `json:"transcribed_at,omitempty"`
	// Source is "live" for a transcript made during the call.
	Source string `json:"source,omitempty"`
	// Summary is the AI summary, once one was asked for.
	Summary *summaryOut `json:"summary,omitempty"`
}

func clock(sec float64) string {
	s := int(sec)
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

func (h *Handler) recordingTranscript(rec *models.CallRecording) recordingTranscriptOut {
	out := recordingTranscriptOut{RecordingID: rec.UUID.String(), Status: string(rec.TranscriptionStatus),
		Error: rec.TranscriptionError, Summary: h.summaryFor(models.AISourceRecording, rec.ID, rec.SummaryStatus, rec.SummaryError)}
	var t models.Transcription
	if h.DB.Where("call_recording_id = ?", rec.ID).Preload("Segments").Order("id DESC").First(&t).Error != nil {
		return out
	}
	// A re-run that failed keeps the transcript it had.
	out.Text, out.Language, out.Provider, out.Source = t.FullText, t.Language, string(t.Provider), t.Source
	at := t.CreatedAt
	out.TranscribedAt = &at
	for _, s := range t.Segments {
		start, end := float64(s.StartMs)/1000, float64(s.EndMs)/1000
		out.Lines = append(out.Lines, transcriptLine{Speaker: s.Speaker, Time: clock(start), Start: start, End: end, Text: s.Text})
	}
	if len(out.Lines) == 0 && t.FullText != "" {
		out.Lines = []transcriptLine{{Time: "0:00", Text: t.FullText}}
	}
	return out
}

// canTranscribeRecording: confidential recordings only for tenant admins.
func canTranscribeRecording(c *fiber.Ctx, rec *models.CallRecording) bool {
	if !rec.IsConfidential {
		return true
	}
	role := middleware.GetRole(c)
	return role == models.RoleTenantAdmin || role == models.RoleSystemAdmin
}

// GetRecordingTranscription returns a call recording's transcript and
// whether the tenant can ask for one.
// GET /api/recordings/:id/transcription
func (h *Handler) GetRecordingTranscription(c *fiber.Ctx) error {
	if resp, blocked := h.callRecordingsBlocked(c); blocked {
		return resp
	}
	rec, err := h.findCallRecording(c)
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Recording not found"})
	}
	avail := transcription.RecordingAvailability(h.DB, rec.TenantID)
	if avail.Available && !canTranscribeRecording(c, rec) {
		avail.Available, avail.Reason = false, "Only a tenant admin can transcribe a confidential recording"
	}
	sum := transcription.SummaryAvailability(h.DB, rec.TenantID, models.AISourceRecording)
	if sum.Available && !canTranscribeRecording(c, rec) {
		sum.Available, sum.Reason = false, "Only a tenant admin can summarize a confidential recording"
	}
	return c.JSON(fiber.Map{"data": h.recordingTranscript(rec), "transcription": avail, "summary": sum})
}

// TranscribeRecording asks for a call recording's transcript (the
// Transcribe button). A job already waiting is joined, not repeated.
// POST /api/recordings/:id/transcribe
func (h *Handler) TranscribeRecording(c *fiber.Ctx) error {
	if resp, blocked := h.callRecordingsBlocked(c); blocked {
		return resp
	}
	rec, err := h.findCallRecording(c)
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Recording not found"})
	}
	if !canTranscribeRecording(c, rec) {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "Only a tenant admin can transcribe a confidential recording"})
	}
	var by *uint
	if claims := middleware.GetClaims(c); claims != nil && claims.UserID != 0 {
		id := claims.UserID
		by = &id
	}
	job, err := transcription.Enqueue(h.DB, transcription.Request{TenantID: rec.TenantID, SourceType: models.AISourceRecording,
		SourceID: rec.ID, Trigger: models.AITriggerOnDemand, RequestedBy: by})
	if err != nil {
		return c.Status(transcribeStatus(err)).JSON(fiber.Map{"error": err.Error()})
	}
	h.logInfo("API", "Recording transcript requested", h.reqFields(c, map[string]interface{}{
		"recording_id": rec.ID, "job_id": job.ID, "confidential": rec.IsConfidential}))
	h.DB.First(rec, rec.ID)
	return c.Status(fiber.StatusAccepted).JSON(fiber.Map{"data": h.recordingTranscript(rec), "job": job.UUID})
}

// v1Recording finds a call recording by UUID for an API key. Confidential
// recordings aren't served to keys.
func (h *Handler) v1Recording(c *fiber.Ctx) (*models.CallRecording, error) {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return nil, middleware.Problem(c, 404, "not_found", "No such recording")
	}
	var rec models.CallRecording
	if h.DB.Where("tenant_id = ? AND uuid = ? AND is_confidential = ?", middleware.GetTenantID(c), id, false).
		First(&rec).Error != nil {
		return nil, middleware.Problem(c, 404, "not_found", "No such recording")
	}
	return &rec, nil
}

// V1RecordingTranscript returns a call recording's transcript. Needs
// recordings:read.
// GET /api/v1/recordings/:id/transcript
func (h *Handler) V1RecordingTranscript(c *fiber.Ctx) error {
	rec, resp := h.v1Recording(c)
	if rec == nil {
		return resp
	}
	return c.JSON(h.recordingTranscript(rec))
}

// V1RecordingAudio sends a call recording's audio. Needs recordings:read.
// GET /api/v1/recordings/:id/audio
func (h *Handler) V1RecordingAudio(c *fiber.Ctx) error {
	rec, resp := h.v1Recording(c)
	if rec == nil {
		return resp
	}
	return h.sendCallRecording(c, rec, false)
}

// V1TranscribeRecording asks for a call recording's transcript; the result
// comes in a recording.transcribed event, or from GET …/transcript. Needs
// transcripts:write.
// POST /api/v1/recordings/:id/transcribe
func (h *Handler) V1TranscribeRecording(c *fiber.Ctx) error {
	rec, resp := h.v1Recording(c)
	if rec == nil {
		return resp
	}
	if _, err := transcription.Enqueue(h.DB, transcription.Request{TenantID: rec.TenantID, SourceType: models.AISourceRecording,
		SourceID: rec.ID, Trigger: models.AITriggerOnDemand}); err != nil {
		return v1TranscribeProblem(c, err)
	}
	h.DB.First(rec, rec.ID)
	return c.Status(fiber.StatusAccepted).JSON(h.recordingTranscript(rec))
}

// v1TranscribeProblem is a refused transcribe request in the public API.
func v1TranscribeProblem(c *fiber.Ctx, err error) error {
	st := transcribeStatus(err)
	code := map[int]string{403: "transcription_off", 503: "no_provider", 429: "quota_used"}[st]
	if code == "" {
		code = "cannot_transcribe"
	}
	return middleware.Problem(c, st, code, err.Error())
}
