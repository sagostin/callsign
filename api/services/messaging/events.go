package messaging

import (
	"time"

	"callsign/models"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// eventRetention is how long message events are kept.
const eventRetention = 90 * 24 * time.Hour

// recordEvent adds a step to a message's history. A failure is logged,
// never passed on: the history mustn't stop a message.
func recordEvent(db *gorm.DB, e models.MessageEvent) {
	if len(e.Detail) > 1000 {
		e.Detail = e.Detail[:1000]
	}
	if err := db.Create(&e).Error; err != nil {
		log.WithError(err).Warn("Could not record a message event")
	}
}

// itemEvent is an event for a queued outbound message.
func itemEvent(item *models.MessageQueueItem, kind, status, detail string, applied bool) models.MessageEvent {
	id := item.ID
	return models.MessageEvent{
		TenantID: item.TenantID, QueueItemID: &id, MessageID: item.MessageID, ChatMessageID: item.ChatMessageID,
		ConnectorID: item.ProviderID, Kind: kind, Status: status, Detail: detail, Applied: applied,
	}
}

func receivedDetail(from, externalID string) string {
	d := "from " + from
	if externalID != "" {
		d += " · carrier ID " + externalID
	}
	return d
}

func connID(c *models.MessagingProvider) uint {
	if c == nil {
		return 0
	}
	return c.ID
}

// purgeEvents drops events past their retention, once an hour.
func (w *QueueWorker) purgeEvents(now time.Time) {
	if now.Sub(w.lastPurge) < time.Hour {
		return
	}
	w.lastPurge = now
	w.db.Where("created_at < ?", now.Add(-eventRetention)).Delete(&models.MessageEvent{})
}
