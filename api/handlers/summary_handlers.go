package handlers

import (
	"errors"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/transcription"

	"github.com/gofiber/fiber/v2"
)

// summaryOut is an AI summary in the portal and the public API.
type summaryOut struct {
	// Status is "" (never summarized), queued, running, done, failed or
	// skipped.
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
	// Fields are the template's fields: for voicemail summary,
	// caller_name, callback_number, action_items and urgency; for a call
	// summary, action_items, sentiment and topics.
	Fields          map[string]interface{} `json:"fields,omitempty"`
	Template        string                 `json:"template,omitempty"`
	TemplateVersion int                    `json:"template_version,omitempty"`
	Provider        string                 `json:"provider,omitempty"`
	Model           string                 `json:"model,omitempty"`
	FromParts       bool                   `json:"from_parts,omitempty"`
	SummarizedAt    *time.Time             `json:"summarized_at,omitempty"`
	// CustomVersion is the tenant's or system's template version used, and
	// CustomFields its fields, so their values can be labelled.
	CustomVersion int                   `json:"custom_version,omitempty"`
	CustomFields  []models.SummaryField `json:"custom_fields,omitempty"`
}

// fill copies a stored summary into the response.
func (o *summaryOut) fill(h *Handler, s *models.TranscriptSummary, labels map[uint][]models.SummaryField) {
	at := s.CreatedAt
	o.Fields, o.Template, o.TemplateVersion = transcription.SummaryFields(s), s.Template, s.TemplateVersion
	o.Provider, o.Model, o.FromParts, o.SummarizedAt = s.ProfileName, s.Model, s.FromParts, &at
	o.CustomVersion = s.CustomVersion
	if s.CustomTemplateID == nil {
		return
	}
	f, ok := labels[*s.CustomTemplateID]
	if !ok {
		if t := models.SummaryTemplateByID(h.DB, s.CustomTemplateID); t != nil {
			f = t.Fields
		}
		labels[*s.CustomTemplateID] = f
	}
	if len(f) > 0 {
		o.CustomFields = f
	}
}

// summaryFor is a source's summary: the latest one stored, with the
// source's current status (a failed re-run keeps the summary it had).
func (h *Handler) summaryFor(sourceType string, sourceID uint, status, errMsg string) *summaryOut {
	out := &summaryOut{Status: status, Error: errMsg}
	if s := models.LatestSummary(h.DB, sourceType, sourceID); s != nil {
		out.fill(h, s, map[uint][]models.SummaryField{})
	}
	if out.Status == "" && out.Fields == nil {
		return nil
	}
	return out
}

// voicemailSummaries are the full summaries of a list of messages, by
// message id.
func (h *Handler) voicemailSummaries(messages []models.VoicemailMessage) map[uint]*summaryOut {
	out := map[uint]*summaryOut{}
	var ids []uint
	status := map[uint]*models.VoicemailMessage{}
	for i := range messages {
		if messages[i].SummaryStatus != "" {
			ids = append(ids, messages[i].ID)
			status[messages[i].ID] = &messages[i]
		}
	}
	if len(ids) == 0 {
		return out
	}
	var rows []models.TranscriptSummary
	h.DB.Where("source_type = ? AND source_id IN ?", models.AISourceVoicemail, ids).Order("id").Find(&rows)
	labels := map[uint][]models.SummaryField{}
	for i := range rows {
		s, m := &rows[i], status[rows[i].SourceID]
		o := &summaryOut{Status: m.SummaryStatus, Error: m.SummaryError}
		o.fill(h, s, labels)
		out[s.SourceID] = o
	}
	for id, m := range status {
		if out[id] == nil {
			out[id] = &summaryOut{Status: m.SummaryStatus, Error: m.SummaryError}
		}
	}
	return out
}

// summarizeStatus maps a refusal to its HTTP status.
func summarizeStatus(err error) int {
	switch {
	case errors.Is(err, transcription.ErrSummaryModeOff):
		return fiber.StatusForbidden
	case errors.Is(err, transcription.ErrNoModel), errors.Is(err, transcription.ErrNoOnPremModel):
		return fiber.StatusServiceUnavailable
	case errors.Is(err, transcription.ErrSummaryQuota):
		return fiber.StatusTooManyRequests
	}
	// Asking for the transcript first can be refused too.
	return transcribeStatus(err)
}

// v1SummarizeProblem is a refused summarize request in the public API.
func v1SummarizeProblem(c *fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, transcription.ErrSummaryModeOff):
		return middleware.Problem(c, 403, "summaries_off", err.Error())
	case errors.Is(err, transcription.ErrNoModel), errors.Is(err, transcription.ErrNoOnPremModel):
		return middleware.Problem(c, 503, "no_model", err.Error())
	case errors.Is(err, transcription.ErrSummaryQuota):
		return middleware.Problem(c, 429, "quota_used", err.Error())
	}
	return v1TranscribeProblem(c, err)
}

func requestedBy(c *fiber.Ctx) *uint {
	if claims := middleware.GetClaims(c); claims != nil && claims.UserID != 0 {
		id := claims.UserID
		return &id
	}
	return nil
}

// SummarizeVoicemail asks for a message's AI summary (the portal's
// Summarize button), transcribing it first when needed.
// POST /api/voicemail/messages/:id/summarize
func (h *Handler) SummarizeVoicemail(c *fiber.Ctx) error {
	m, ok := h.portalMessage(c)
	if !ok {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Message not found"})
	}
	job, err := transcription.EnqueueSummary(h.DB, transcription.Request{TenantID: m.TenantID, SourceType: models.AISourceVoicemail,
		SourceID: m.ID, Trigger: models.AITriggerOnDemand, RequestedBy: requestedBy(c)})
	if err != nil {
		return c.Status(summarizeStatus(err)).JSON(fiber.Map{"error": err.Error()})
	}
	h.logInfo("API", "Voicemail summary requested", h.reqFields(c, map[string]interface{}{"message_id": m.ID, "job_id": job.ID}))
	h.DB.First(m, m.ID)
	return c.Status(fiber.StatusAccepted).JSON(fiber.Map{"data": m, "summary": h.summaryFor(models.AISourceVoicemail, m.ID,
		m.SummaryStatus, m.SummaryError), "job": job.UUID})
}

// SummarizeRecording asks for a call recording's AI summary (the
// Summarize button), transcribing it first when needed.
// POST /api/recordings/:id/summarize
func (h *Handler) SummarizeRecording(c *fiber.Ctx) error {
	if resp, blocked := h.callRecordingsBlocked(c); blocked {
		return resp
	}
	rec, err := h.findCallRecording(c)
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Recording not found"})
	}
	if !canTranscribeRecording(c, rec) {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "Only a tenant admin can summarize a confidential recording"})
	}
	job, err := transcription.EnqueueSummary(h.DB, transcription.Request{TenantID: rec.TenantID, SourceType: models.AISourceRecording,
		SourceID: rec.ID, Trigger: models.AITriggerOnDemand, RequestedBy: requestedBy(c)})
	if err != nil {
		return c.Status(summarizeStatus(err)).JSON(fiber.Map{"error": err.Error()})
	}
	h.logInfo("API", "Recording summary requested", h.reqFields(c, map[string]interface{}{
		"recording_id": rec.ID, "job_id": job.ID, "confidential": rec.IsConfidential}))
	h.DB.First(rec, rec.ID)
	return c.Status(fiber.StatusAccepted).JSON(fiber.Map{"data": h.recordingTranscript(rec), "job": job.UUID})
}

// V1SummarizeVoicemail asks for a message's AI summary; it comes in a
// voicemail.summarized event, or from GET …/transcript. Needs
// transcripts:write.
// POST /api/v1/voicemails/:id/summarize
func (h *Handler) V1SummarizeVoicemail(c *fiber.Ctx) error {
	m, resp := h.v1Voicemail(c)
	if m == nil {
		return resp
	}
	if _, err := transcription.EnqueueSummary(h.DB, transcription.Request{TenantID: m.TenantID, SourceType: models.AISourceVoicemail,
		SourceID: m.ID, Trigger: models.AITriggerOnDemand}); err != nil {
		return v1SummarizeProblem(c, err)
	}
	h.DB.First(m, m.ID)
	return c.Status(fiber.StatusAccepted).JSON(h.voicemailTranscript(m))
}

// V1SummarizeRecording asks for a call recording's AI summary; it comes
// in a recording.summarized event, or from GET …/transcript. Needs
// transcripts:write.
// POST /api/v1/recordings/:id/summarize
func (h *Handler) V1SummarizeRecording(c *fiber.Ctx) error {
	rec, resp := h.v1Recording(c)
	if rec == nil {
		return resp
	}
	if _, err := transcription.EnqueueSummary(h.DB, transcription.Request{TenantID: rec.TenantID, SourceType: models.AISourceRecording,
		SourceID: rec.ID, Trigger: models.AITriggerOnDemand}); err != nil {
		return v1SummarizeProblem(c, err)
	}
	h.DB.First(rec, rec.ID)
	return c.Status(fiber.StatusAccepted).JSON(h.recordingTranscript(rec))
}
