package messaging

import (
	"time"

	"callsign/models"
	"callsign/services/events"

	"gorm.io/gorm"
)

// MessageData is a message in the CallSign Messaging format v1, the
// data of message.* events.
type MessageData struct {
	ID         string                 `json:"id"`
	ExternalID string                 `json:"external_id,omitempty"`
	Direction  string                 `json:"direction"`
	From       string                 `json:"from"`
	To         []string               `json:"to"`
	Text       string                 `json:"text"`
	MediaCount int                    `json:"media_count"`
	Segments   int                    `json:"segments"`
	Encoding   string                 `json:"encoding"`
	Status     string                 `json:"status,omitempty"`
	Error      string                 `json:"error,omitempty"`
	Context    map[string]interface{} `json:"context,omitempty"`
	CreatedAt  time.Time              `json:"created_at"`
}

// gsm7 holds the GSM 03.38 basic characters (plus the extension table,
// which takes two septets each).
const gsm7 = "@£$¥èéùìòÇ\nØø\rÅåΔ_ΦΓΛΩΠΨΣΘΞÆæßÉ !\"#¤%&'()*+,-./0123456789:;<=>?¡ABCDEFGHIJKLMNOPQRSTUVWXYZÄÖÑÜ§¿abcdefghijklmnopqrstuvwxyzäöñüà"
const gsm7ext = "^{}\\[~]|€\f"

// Segments estimates how a text is split: GSM-7 at 160 (153 when split),
// otherwise UCS-2 at 70 (67).
func Segments(text string) (int, string) {
	septets, ucs := 0, false
	for _, r := range text {
		switch {
		case containsRune(gsm7, r):
			septets++
		case containsRune(gsm7ext, r):
			septets += 2
		default:
			ucs = true
		}
	}
	if ucs {
		units := utf16Len(text)
		if units <= 70 {
			return 1, "UCS-2"
		}
		return (units + 66) / 67, "UCS-2"
	}
	if septets <= 160 {
		return 1, "GSM-7"
	}
	return (septets + 152) / 153, "GSM-7"
}

func containsRune(s string, r rune) bool {
	for _, c := range s {
		if c == r {
			return true
		}
	}
	return false
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}

func newMessageData(id, externalID, direction, from, to, text string, at time.Time) MessageData {
	seg, enc := Segments(text)
	return MessageData{ID: "msg_" + id, ExternalID: externalID, Direction: direction, From: from, To: []string{to},
		Text: text, Segments: seg, Encoding: enc, CreatedAt: at.UTC()}
}

// publishInbound raises message.received.
func publishInbound(db *gorm.DB, tenantID uint, id, externalID, from, to, text string, media int, ctx map[string]interface{}, at time.Time) {
	to = E164(db, tenantID, to)
	d := newMessageData(id, externalID, "inbound", from, to, text, at)
	d.MediaCount, d.Context, d.Status = media, ctx, "received"
	events.Publish(db, tenantID, events.MessageReceived, d, events.Options{OrderKey: "message:" + id, Numbers: []string{to}})
}

// publishOutbound raises message.sent or message.status for a queued
// message.
func publishOutbound(db *gorm.DB, item *models.MessageQueueItem, typ, status, errMsg string) {
	id, ctx, at := "", map[string]interface{}{}, item.CreatedAt
	switch {
	case item.MessageID != nil:
		var m models.Message
		if db.Select("id", "uuid", "extension_id", "conversation_id", "created_at").First(&m, *item.MessageID).Error == nil {
			id, at = m.UUID.String(), m.CreatedAt
			if m.ExtensionID != 0 {
				ctx["extension_id"] = m.ExtensionID
			}
			if m.ConversationID != nil {
				ctx["conversation_id"] = *m.ConversationID
			}
		}
	case item.ChatMessageID != nil:
		var m models.ChatMessage
		if db.Select("id", "uuid", "thread_id", "created_at").First(&m, *item.ChatMessageID).Error == nil {
			id, at = m.UUID.String(), m.CreatedAt
			ctx["thread_id"] = m.ThreadID
		}
	}
	if id == "" {
		id = item.UUID.String() // a send with no stored message (the IVR)
	}
	if len(ctx) == 0 {
		ctx = nil
	}
	d := newMessageData(id, item.ProviderMessageID, "outbound", item.FromNumber, item.ToNumber, item.Body, at)
	d.Status, d.Error, d.Context = status, errMsg, ctx
	events.Publish(db, item.TenantID, typ, d, events.Options{OrderKey: "message:" + id, Numbers: []string{E164(db, item.TenantID, item.FromNumber)}})
}
