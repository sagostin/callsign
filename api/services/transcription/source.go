package transcription

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"callsign/models"
	"callsign/services/events"
	"callsign/services/speech"

	"gorm.io/gorm"
)

// errGone is a source deleted before its job ran.
var errGone = errors.New("The message was deleted before it was transcribed")

// source is something with audio to transcribe: a voicemail message now,
// a call recording next.
type source interface {
	mode(db *gorm.DB) string
	audioSecs() int
	audioPath() string
	// setStatus records the job's progress on the source; res is the
	// transcript when state is done.
	setStatus(db *gorm.DB, state, errMsg string, res *speech.Result)
	// published raises the source's "transcribed" event.
	published(db *gorm.DB, publicURL string, job *models.AIJob, res *speech.Result)
}

func sourceFor(db *gorm.DB, typ string, id, tenantID uint) (source, error) {
	switch typ {
	case models.AISourceVoicemail:
		var m models.VoicemailMessage
		if err := db.Where("id = ? AND tenant_id = ?", id, tenantID).First(&m).Error; err != nil {
			return nil, errGone
		}
		return &voicemailSource{m: &m}, nil
	}
	return nil, errors.New("unknown source type " + typ)
}

type voicemailSource struct{ m *models.VoicemailMessage }

func (v *voicemailSource) mode(db *gorm.DB) string {
	return models.TranscriptionSettingsFor(db, v.m.TenantID).VoicemailMode
}

func (v *voicemailSource) audioSecs() int    { return v.m.Duration }
func (v *voicemailSource) audioPath() string { return v.m.FilePath }

func (v *voicemailSource) setStatus(db *gorm.DB, state, errMsg string, res *speech.Result) {
	u := map[string]interface{}{"transcription_status": state, "transcription_error": errMsg}
	if res != nil {
		now := time.Now()
		segs := ""
		if len(res.Segments) > 0 {
			b, _ := json.Marshal(res.Segments)
			segs = string(b)
		}
		u["transcription"] = strings.TrimSpace(res.Text)
		u["transcription_language"] = res.Language
		u["transcription_segments"] = segs
		u["transcribed_at"] = &now
		u["transcription_error"] = ""
	}
	db.Model(&models.VoicemailMessage{}).Where("id = ?", v.m.ID).Updates(u)
}

// voicemailTranscribed is the data of a voicemail.transcribed event.
type voicemailTranscribed struct {
	MessageID   string           `json:"message_id"`
	CallID      string           `json:"call_id,omitempty"`
	Mailbox     string           `json:"mailbox"`
	MailboxName string           `json:"mailbox_name,omitempty"`
	From        string           `json:"from"`
	FromName    string           `json:"from_name,omitempty"`
	Duration    int              `json:"duration"`
	RecordedAt  time.Time        `json:"recorded_at"`
	Text        string           `json:"text"`
	Language    string           `json:"language,omitempty"`
	Segments    []speech.Segment `json:"segments,omitempty"`
	// Trigger is "automatic" or "on_demand".
	Trigger  string `json:"trigger"`
	Provider string `json:"provider,omitempty"`
	AudioURL string `json:"audio_url"`
}

func (v *voicemailSource) published(db *gorm.DB, publicURL string, job *models.AIJob, res *speech.Result) {
	var box models.VoicemailBox
	if db.First(&box, v.m.BoxID).Error != nil {
		return
	}
	name := models.ExtensionDisplayName(db, box.TenantID, box.Extension)
	provider := ""
	if job.ProfileID != nil {
		var p models.SpeechProfile
		if db.Select("id", "name").First(&p, *job.ProfileID).Error == nil {
			provider = p.Name
		}
	}
	events.Publish(db, v.m.TenantID, events.VoicemailTranscribed, voicemailTranscribed{
		MessageID: v.m.UUID.String(), CallID: v.m.ChannelUUID, Mailbox: box.Extension, MailboxName: name,
		From: v.m.CallerIDNumber, FromName: v.m.CallerIDName, Duration: v.m.Duration, RecordedAt: v.m.RecordedAt.UTC(),
		Text: strings.TrimSpace(res.Text), Language: res.Language, Segments: res.Segments,
		Trigger: job.Trigger, Provider: provider,
		AudioURL: strings.TrimRight(publicURL, "/") + "/api/v1/voicemails/" + v.m.UUID.String() + "/audio",
	}, events.Options{})
}
