package voicemail

import (
	"strings"
	"time"

	"callsign/models"
	"callsign/services/esl"
	"callsign/services/events"

	"gorm.io/gorm"
)

// messageEvent is the data of a voicemail.received event.
type messageEvent struct {
	MessageID     string    `json:"message_id"`
	CallID        string    `json:"call_id,omitempty"`
	Mailbox       string    `json:"mailbox"`
	MailboxName   string    `json:"mailbox_name,omitempty"`
	From          string    `json:"from"`
	FromName      string    `json:"from_name,omitempty"`
	Duration      int       `json:"duration"`
	RecordedAt    time.Time `json:"recorded_at"`
	ForwardedFrom string    `json:"forwarded_from,omitempty"`
	// AudioURL is the recording through the public API: it needs an API
	// key with the voicemail:read scope.
	AudioURL string `json:"audio_url"`
}

// publishMessage raises voicemail.received for a new message in a box.
// publicURL makes the audio address absolute when it's set.
func publishMessage(db *gorm.DB, publicURL string, box *models.VoicemailBox, boxName string, m *models.VoicemailMessage, forwardedFrom string) {
	if m.ID == 0 {
		return
	}
	events.Publish(db, box.TenantID, events.VoicemailReceived, messageEvent{
		MessageID: m.UUID.String(), CallID: m.ChannelUUID, Mailbox: box.Extension, MailboxName: boxName,
		From: m.CallerIDNumber, FromName: m.CallerIDName, Duration: m.Duration, RecordedAt: m.RecordedAt.UTC(),
		ForwardedFrom: forwardedFrom,
		AudioURL:      strings.TrimRight(publicURL, "/") + "/api/v1/voicemails/" + m.UUID.String() + "/audio",
	}, events.Options{})
}

// publicURL is the PBX's public address, if it's configured.
func publicURL(m *esl.Manager) string {
	if m == nil || m.Config == nil {
		return ""
	}
	return m.Config.PublicURL
}
