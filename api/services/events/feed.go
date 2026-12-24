package events

import (
	"encoding/json"
	"time"

	"callsign/models"

	"gorm.io/gorm"
)

// Pull feeds: a subscription with Pull set gets no deliveries. An API key
// reads its events straight from the outbox, in order, from a cursor (the
// outbox row id). Rows stay readable for Retention.
const (
	// Retention is how long events stay in the outbox, and so in feeds.
	Retention = retention
	// Settle holds back the newest rows for a moment: ids are taken
	// before commit, so a row with a lower id can still appear just
	// after a higher one. A reader that waits Settle misses neither.
	Settle = 2 * time.Second
	// MaxFeedPage is the most events one read returns.
	MaxFeedPage = 500
	// feedScan bounds how many outbox rows one read looks through.
	feedScan = 5000
)

// FeedEvent is one event of a feed.
type FeedEvent struct {
	Cursor   uint            // read after this to continue
	Type     string          //
	Envelope json.RawMessage // what a push subscription would be sent
}

// ReadFeed returns up to limit of the subscription's events after the
// cursor, and the cursor to read after next time. That cursor moves past
// rows the feed doesn't take too, so a quiet feed in a busy tenant still
// moves on. more says there may be more to read now.
func ReadFeed(db *gorm.DB, sub models.EventSubscription, after uint, limit int, now time.Time) (out []FeedEvent, next uint, more bool) {
	if limit <= 0 || limit > MaxFeedPage {
		limit = MaxFeedPage
	}
	next = after
	// UTC bounds: SQLite compares stored times as text.
	cut, since := now.Add(-Settle).UTC(), sub.CreatedAt.UTC()
	for scanned := 0; scanned < feedScan; {
		var rows []models.EventOutbox
		db.Select("id", "type", "numbers", "internal", "envelope").
			Where("tenant_id = ? AND id > ? AND created_at >= ? AND created_at <= ? AND direct = ?",
				sub.TenantID, next, since, cut, false).
			Order("id").Limit(500).Find(&rows)
		for _, r := range rows {
			scanned++
			next = r.ID
			if Takes(sub, r.Type, r.Numbers, r.Internal) {
				out = append(out, FeedEvent{Cursor: r.ID, Type: r.Type, Envelope: json.RawMessage(r.Envelope)})
				if len(out) == limit {
					return out, next, true
				}
			}
		}
		if len(rows) < 500 {
			return out, next, false
		}
	}
	return out, next, true
}

// Latest is the cursor of the tenant's newest settled event, to start a
// feed from now on.
func Latest(db *gorm.DB, tenantID uint, now time.Time) uint {
	var r models.EventOutbox
	if db.Select("id").Where("tenant_id = ? AND created_at <= ?", tenantID, now.Add(-Settle).UTC()).Order("id DESC").First(&r).Error != nil {
		return 0
	}
	return r.ID
}
