package transcription

import (
	"fmt"
	"strings"
	"time"

	"callsign/models"
	"callsign/services/events"

	"gorm.io/gorm"
)

// ---- Voicemail ----

func (v *voicemailSource) summaryMode(db *gorm.DB) string {
	return models.TranscriptionSettingsFor(db, v.m.TenantID).SummaryVoicemailMode
}
func (v *voicemailSource) template() summaryTemplate { return voicemailTemplate }

func (v *voicemailSource) transcriptState(db *gorm.DB) (string, string, string, *uint) {
	var m models.VoicemailMessage
	if db.Select("id", "transcription_status", "transcription_error", "transcription").First(&m, v.m.ID).Error != nil {
		return "", "", "", nil
	}
	return m.TranscriptionStatus, m.TranscriptionError, strings.TrimSpace(m.Transcription), nil
}

func (v *voicemailSource) summaryContext(db *gorm.DB) string {
	var box models.VoicemailBox
	db.Select("id", "tenant_id", "extension").First(&box, v.m.BoxID)
	mailbox := box.Extension
	if name := models.ExtensionDisplayName(db, box.TenantID, box.Extension); name != "" && name != box.Extension {
		mailbox += " (" + name + ")"
	}
	from := strings.TrimSpace(v.m.CallerIDName + " " + v.m.CallerIDNumber)
	if from == "" {
		from = "an unknown number"
	}
	return fmt.Sprintf("Left in mailbox %s by %s on %s, %s long. The caller ID name may be the phone line's, not the caller's.",
		mailbox, from, v.m.RecordedAt.In(models.ZoneOfNumber(db, v.m.TenantID, box.Extension)).Format("Mon 2 Jan 2006 15:04"),
		models.FormatDuration(v.m.Duration))
}

func (v *voicemailSource) setSummaryStatus(db *gorm.DB, state, errMsg string) {
	db.Model(&models.VoicemailMessage{}).Where("id = ?", v.m.ID).
		Updates(map[string]interface{}{"summary_status": state, "summary_error": errMsg})
}

func (v *voicemailSource) saveSummary(tx *gorm.DB, s *models.TranscriptSummary, f map[string]interface{}) error {
	urgency, _ := f["urgency"].(string)
	now := time.Now()
	return tx.Model(&models.VoicemailMessage{}).Where("id = ?", v.m.ID).Updates(map[string]interface{}{
		"summary_status": models.AIJobDone, "summary_error": "", "summary": s.Summary, "summary_urgency": urgency,
		"summarized_at": &now}).Error
}

// summarized is the data of a *.summarized event.
type summarized struct {
	Summary map[string]interface{} `json:"summary"`
	// Template and TemplateVersion say what shape Summary has.
	Template        string `json:"template"`
	TemplateVersion int    `json:"template_version"`
	// CustomVersion is the tenant's or system's template version, and
	// CustomFields its fields, when one added to the built-in template.
	CustomVersion int                   `json:"custom_version,omitempty"`
	CustomFields  []models.SummaryField `json:"custom_fields,omitempty"`
	Model         string                `json:"model"`
	Provider      string                `json:"provider"`
	FromParts     bool                  `json:"from_parts,omitempty"`
	Trigger       string                `json:"trigger"`
}

func summarizedData(db *gorm.DB, job *models.AIJob, s *models.TranscriptSummary, f map[string]interface{}) summarized {
	out := summarized{Summary: f, Template: s.Template, TemplateVersion: s.TemplateVersion, Model: s.Model,
		Provider: s.ProfileName, FromParts: s.FromParts, Trigger: job.Trigger, CustomVersion: s.CustomVersion}
	if t := models.SummaryTemplateByID(db, s.CustomTemplateID); t != nil && len(t.Fields) > 0 {
		out.CustomFields = t.Fields
	}
	return out
}

func (v *voicemailSource) summaryPublished(db *gorm.DB, job *models.AIJob, s *models.TranscriptSummary, f map[string]interface{}) {
	var box models.VoicemailBox
	if db.First(&box, v.m.BoxID).Error != nil {
		return
	}
	events.Publish(db, v.m.TenantID, events.VoicemailSummarized, struct {
		MessageID   string    `json:"message_id"`
		CallID      string    `json:"call_id,omitempty"`
		Mailbox     string    `json:"mailbox"`
		MailboxName string    `json:"mailbox_name,omitempty"`
		From        string    `json:"from"`
		FromName    string    `json:"from_name,omitempty"`
		Duration    int       `json:"duration"`
		RecordedAt  time.Time `json:"recorded_at"`
		summarized
	}{v.m.UUID.String(), v.m.ChannelUUID, box.Extension, models.ExtensionDisplayName(db, box.TenantID, box.Extension),
		v.m.CallerIDNumber, v.m.CallerIDName, v.m.Duration, v.m.RecordedAt.UTC(), summarizedData(db, job, s, f)}, events.Options{})
}

// ---- Call recordings ----

func (s *recordingSource) summaryMode(db *gorm.DB) string {
	return models.TranscriptionSettingsFor(db, s.r.TenantID).SummaryRecordingMode
}
func (s *recordingSource) template() summaryTemplate { return recordingTemplate }

// transcriptState: a recording keeps its last transcript through a
// failed re-run, so that one can still be summarized.
func (s *recordingSource) transcriptState(db *gorm.DB) (string, string, string, *uint) {
	var r models.CallRecording
	if db.Select("id", "transcription_status", "transcription_error").First(&r, s.r.ID).Error != nil {
		return "", "", "", nil
	}
	var t models.Transcription
	if db.Where("call_recording_id = ?", s.r.ID).Order("id DESC").First(&t).Error != nil {
		return string(r.TranscriptionStatus), r.TranscriptionError, "", nil
	}
	return string(r.TranscriptionStatus), r.TranscriptionError, strings.TrimSpace(t.FullText), &t.ID
}

func (s *recordingSource) summaryContext(db *gorm.DB) string {
	party := func(name, num string) string {
		if p := strings.TrimSpace(name + " " + num); p != "" {
			return p
		}
		return "an unknown number"
	}
	dir := map[string]string{"inbound": "an incoming call", "outbound": "an outgoing call", "local": "an internal call"}[s.r.Direction]
	if dir == "" {
		dir = "a call"
	}
	out := fmt.Sprintf("This is %s from %s to %s on %s, %s long.",
		dir, party(s.r.CallerName, s.r.CallerNumber), party(s.r.CalleeName, s.r.CalleeNumber),
		s.r.StartTime.In(models.TenantLocation(db, s.r.TenantID)).Format("Mon 2 Jan 2006 15:04"), models.FormatDuration(s.r.Duration))
	var t models.Transcription
	if db.Select("id", "speaker_count").Where("call_recording_id = ?", s.r.ID).Order("id DESC").First(&t).Error == nil && t.SpeakerCount > 0 {
		out += " Each line of the transcript starts with who was speaking."
	} else {
		out += " Both sides of the call are in one transcript, without names."
	}
	return out
}

func (s *recordingSource) setSummaryStatus(db *gorm.DB, state, errMsg string) {
	db.Model(&models.CallRecording{}).Where("id = ?", s.r.ID).
		Updates(map[string]interface{}{"summary_status": state, "summary_error": errMsg})
}

// saveSummary also copies the gist, sentiment and topics onto the
// transcript, for lists.
func (s *recordingSource) saveSummary(tx *gorm.DB, sum *models.TranscriptSummary, f map[string]interface{}) error {
	if sum.TranscriptionID != nil {
		sentiment, _ := f["sentiment"].(string)
		var topics []string
		if list, ok := f["topics"].([]interface{}); ok {
			for _, t := range list {
				if s, ok := t.(string); ok && strings.TrimSpace(s) != "" {
					topics = append(topics, strings.TrimSpace(s))
				}
			}
		}
		tx.Model(&models.Transcription{}).Where("id = ?", *sum.TranscriptionID).Updates(map[string]interface{}{
			"summary": sum.Summary, "sentiment_label": sentiment, "topics": strings.Join(topics, ", ")})
	}
	return tx.Model(&models.CallRecording{}).Where("id = ?", s.r.ID).
		Updates(map[string]interface{}{"summary_status": models.AIJobDone, "summary_error": ""}).Error
}

func (s *recordingSource) summaryPublished(db *gorm.DB, job *models.AIJob, sum *models.TranscriptSummary, f map[string]interface{}) {
	ext := ""
	if s.r.ExtensionID != nil {
		var e models.Extension
		if db.Select("id", "extension").First(&e, *s.r.ExtensionID).Error == nil {
			ext = e.Extension
		}
	}
	events.Publish(db, s.r.TenantID, events.RecordingSummarized, struct {
		RecordingID string    `json:"recording_id"`
		CallID      string    `json:"call_id"`
		Direction   string    `json:"direction"`
		From        string    `json:"from"`
		FromName    string    `json:"from_name,omitempty"`
		To          string    `json:"to"`
		ToName      string    `json:"to_name,omitempty"`
		Extension   string    `json:"extension,omitempty"`
		Duration    int       `json:"duration"`
		StartedAt   time.Time `json:"started_at"`
		summarized
	}{s.r.UUID.String(), s.r.CallUUID, s.r.Direction, s.r.CallerNumber, s.r.CallerName, s.r.CalleeNumber, s.r.CalleeName,
		ext, s.r.Duration, s.r.StartTime.UTC(), summarizedData(db, job, sum, f)},
		events.Options{Numbers: []string{s.r.CallerNumber, s.r.CalleeNumber}, Internal: s.r.Direction == "local"})
}
