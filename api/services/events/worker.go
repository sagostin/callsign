package events

import (
	"context"
	"math/rand"
	"time"

	"callsign/models"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

const (
	// giveUpAfter is how long a delivery is retried before it's dead.
	giveUpAfter = 24 * time.Hour
	// lease is how long a worker holds a delivery it's posting.
	lease = time.Minute
	// retention is how long delivered and dead deliveries are kept.
	retention = 14 * 24 * time.Hour
	// MaxConsecutiveDead dead deliveries in a row turn a subscription off.
	MaxConsecutiveDead = 10
)

// backoff is the wait before each retry (with ±20% jitter).
var backoff = []time.Duration{10 * time.Second, time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 6 * time.Hour}

// Worker fans events out and delivers them.
type Worker struct {
	DB        *gorm.DB
	Now       func() time.Time
	lastPurge time.Time
	// Active is whether this server is the one that delivers. Nil: it is.
	Active func() bool
}

// NewWorker makes a worker.
func NewWorker(db *gorm.DB) *Worker { return &Worker{DB: db, Now: time.Now} }

// Start runs the worker until ctx ends.
func (w *Worker) Start(ctx context.Context) {
	go func() {
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if w.Active == nil || w.Active() {
					w.Tick(ctx)
				}
			}
		}
	}()
	log.Info("Event delivery worker started")
}

// Tick does one round: fan out, deliver, tidy.
func (w *Worker) Tick(ctx context.Context) {
	now := w.Now()
	w.fanOut(now)
	// A delivery can unblock the next event of the same message, so go
	// round again while posts go through (a few times at most).
	for i := 0; i < 5 && w.deliver(ctx, now) > 0; i++ {
	}
	if now.Sub(w.lastPurge) > time.Hour {
		w.lastPurge = now
		w.purge(now)
	}
}

// fanOut turns new outbox rows into deliveries, once per row even with
// several replicas (a conditional update claims the row).
func (w *Worker) fanOut(now time.Time) {
	var rows []models.EventOutbox
	w.DB.Where("fanned_out = ?", false).Order("id").Limit(100).Find(&rows)
	for _, row := range rows {
		err := w.DB.Transaction(func(tx *gorm.DB) error {
			res := tx.Model(&models.EventOutbox{}).Where("id = ? AND fanned_out = ?", row.ID, false).Update("fanned_out", true)
			if res.Error != nil || res.RowsAffected != 1 {
				return res.Error
			}
			var subs []models.EventSubscription
			tx.Where("tenant_id = ? AND enabled = ?", row.TenantID, true).Find(&subs)
			for _, s := range subs {
				if s.Pull || !Takes(s, row.Type, row.Numbers, row.Internal) { // pull feeds read the outbox
					continue
				}
				d := models.EventDelivery{TenantID: row.TenantID, OutboxID: row.ID, SubscriptionID: s.ID, EventID: row.EventID,
					EventType: row.Type, OrderKey: row.OrderKey, Status: models.DeliveryPending, NextAttemptAt: &now,
					GiveUpAt: row.CreatedAt.Add(giveUpAfter)}
				if err := tx.Create(&d).Error; err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			log.WithError(err).WithField("event_id", row.EventID).Warn("Could not fan out an event")
		}
	}
}

// dueDeliveries: waiting or due a retry, not held by a worker (or held
// past its lease), and not behind an earlier unfinished delivery of the
// same ordered events to the same subscription.
const dueDeliveries = `status IN (?, ?) AND (next_attempt_at IS NULL OR next_attempt_at <= ?)
	AND (claimed_until IS NULL OR claimed_until < ?)
	AND NOT EXISTS (SELECT 1 FROM event_deliveries e WHERE e.subscription_id = event_deliveries.subscription_id
		AND e.order_key <> '' AND e.order_key = event_deliveries.order_key AND e.id < event_deliveries.id
		AND e.status IN (?, ?, ?))`

// deliver posts due deliveries; it returns how many went through.
func (w *Worker) deliver(ctx context.Context, now time.Time) int {
	delivered := 0
	var due []models.EventDelivery
	w.DB.Where(dueDeliveries, models.DeliveryPending, models.DeliveryRetry, now, now,
		models.DeliveryPending, models.DeliveryRetry, models.DeliveryDelivering).
		Order("id").Limit(50).Find(&due)
	// A worker that died mid-post leaves "delivering" past its lease:
	// take those back.
	w.DB.Model(&models.EventDelivery{}).Where("status = ? AND claimed_until < ?", models.DeliveryDelivering, now).
		Updates(map[string]interface{}{"status": models.DeliveryRetry, "claimed_until": nil})
	for i := range due {
		if ctx.Err() != nil {
			return delivered
		}
		d := &due[i]
		until := now.Add(lease)
		res := w.DB.Model(&models.EventDelivery{}).Where("id = ? AND status = ? AND attempts = ?", d.ID, d.Status, d.Attempts).
			Updates(map[string]interface{}{"status": models.DeliveryDelivering, "claimed_until": until, "attempts": d.Attempts + 1})
		if res.RowsAffected != 1 {
			continue
		}
		d.Attempts++
		if w.attempt(d, now) {
			delivered++
		}
	}
	return delivered
}

// attempt posts one delivery and records the outcome; true when the
// receiver took it.
func (w *Worker) attempt(d *models.EventDelivery, now time.Time) bool {
	var sub models.EventSubscription
	var conn models.Connector
	var row models.EventOutbox
	if d.SubscriptionID == 0 {
		return w.attemptDirect(d, now)
	}
	switch {
	case w.DB.First(&sub, d.SubscriptionID).Error != nil:
		w.finish(d, nil, Result{Error: "The subscription was deleted"}, now, true)
		return false
	case w.DB.First(&conn, sub.ConnectorID).Error != nil:
		w.finish(d, &sub, Result{Error: "The connector was deleted"}, now, true)
		return false
	case w.DB.First(&row, d.OutboxID).Error != nil:
		w.finish(d, &sub, Result{Error: "The event is no longer kept"}, now, true)
		return false
	}
	if !conn.Enabled || !sub.Enabled {
		// Held, not lost: it goes once they're on again (or dies at its
		// give-up time).
		next := now.Add(5 * time.Minute)
		if !next.Before(d.GiveUpAt) {
			w.finish(d, &sub, Result{Error: "The subscription or connector was off until the event expired"}, now, true)
			return false
		}
		w.DB.Model(d).Updates(map[string]interface{}{"status": models.DeliveryRetry, "claimed_until": nil,
			"next_attempt_at": next, "attempts": d.Attempts - 1, "last_error": "Waiting: the subscription or connector is off"})
		return false
	}
	r := Post(&conn, Request{Path: sub.Path, Body: []byte(row.Envelope), EventID: d.EventID, EventType: d.EventType, Attempt: d.Attempts}, now)
	w.finish(d, &sub, r, now, false)
	return r.OK()
}

// attemptDirect posts a request sent straight to a connector.
func (w *Worker) attemptDirect(d *models.EventDelivery, now time.Time) bool {
	var conn models.Connector
	var row models.EventOutbox
	switch {
	case w.DB.Where("id = ? AND tenant_id = ?", d.ConnectorID, d.TenantID).First(&conn).Error != nil:
		w.finish(d, nil, Result{Error: "The connector was deleted"}, now, true)
		return false
	case w.DB.First(&row, d.OutboxID).Error != nil:
		w.finish(d, nil, Result{Error: "The event is no longer kept"}, now, true)
		return false
	}
	if !conn.Enabled {
		next := now.Add(5 * time.Minute)
		if !next.Before(d.GiveUpAt) {
			w.finish(d, nil, Result{Error: "The connector was off until the request expired"}, now, true)
			return false
		}
		w.DB.Model(d).Updates(map[string]interface{}{"status": models.DeliveryRetry, "claimed_until": nil,
			"next_attempt_at": next, "attempts": d.Attempts - 1, "last_error": "Waiting: the connector is off"})
		return false
	}
	r := Post(&conn, Request{Path: d.Path, Body: []byte(row.Envelope), EventID: d.EventID, EventType: d.EventType, Attempt: d.Attempts}, now)
	w.finish(d, nil, r, now, false)
	return r.OK()
}

// finish records an attempt: delivered, dead, or a retry.
func (w *Worker) finish(d *models.EventDelivery, sub *models.EventSubscription, r Result, now time.Time, final bool) {
	updates := map[string]interface{}{
		"claimed_until": nil, "last_attempt_at": now, "last_http": r.Status, "last_error": r.Error,
		"last_response": r.Response, "last_ms": r.MS,
	}
	switch {
	case r.OK():
		updates["status"] = models.DeliveryDelivered
		updates["delivered_at"] = now
		updates["last_error"] = ""
		if sub != nil && sub.ConsecutiveDead > 0 {
			w.DB.Model(sub).Update("consecutive_dead", 0)
		}
	case !final && r.Retry && d.Attempts <= len(backoff):
		wait := backoff[d.Attempts-1]
		wait += time.Duration((rand.Float64()*0.4 - 0.2) * float64(wait))
		next := now.Add(wait)
		if next.After(d.GiveUpAt) {
			final = true
			break
		}
		updates["status"] = models.DeliveryRetry
		updates["next_attempt_at"] = next
	default:
		final = true
	}
	if final && !r.OK() {
		updates["status"] = models.DeliveryDead
		if sub != nil {
			w.noteDead(sub, r, now)
		}
	}
	w.DB.Model(&models.EventDelivery{}).Where("id = ?", d.ID).Updates(updates)
}

// noteDead counts dead deliveries and turns the subscription off after
// a 410 or too many in a row.
func (w *Worker) noteDead(sub *models.EventSubscription, r Result, now time.Time) {
	n := sub.ConsecutiveDead + 1
	updates := map[string]interface{}{"consecutive_dead": n}
	switch {
	case r.Gone:
		updates["enabled"], updates["disabled_reason"], updates["disabled_at"] = false, "The receiver answered 410 Gone", now
	case n >= MaxConsecutiveDead:
		updates["enabled"], updates["disabled_reason"], updates["disabled_at"] = false,
			"Turned off after 10 deliveries in a row failed for good", now
	}
	w.DB.Model(sub).Updates(updates)
	if _, off := updates["enabled"]; off {
		log.WithFields(log.Fields{"subscription_id": sub.ID, "tenant_id": sub.TenantID}).Warn("Event subscription turned off: " + updates["disabled_reason"].(string))
	}
}

// purge drops finished deliveries and fanned-out events past retention.
func (w *Worker) purge(now time.Time) {
	cut := now.Add(-retention)
	w.DB.Where("status IN ? AND updated_at < ?", []string{models.DeliveryDelivered, models.DeliveryDead}, cut).Delete(&models.EventDelivery{})
	w.DB.Where("fanned_out = ? AND created_at < ? AND NOT EXISTS (SELECT 1 FROM event_deliveries d WHERE d.outbox_id = event_outboxes.id)", true, cut).
		Delete(&models.EventOutbox{})
}

// Redeliver queues a delivery again, with the same event ID so
// receivers can dedupe. Returns how many were queued. A question about an
// account code isn't: the caller is gone, and the code wasn't kept.
func Redeliver(db *gorm.DB, tenantID uint, ids []uint) int64 {
	now := time.Now()
	res := db.Model(&models.EventDelivery{}).
		Where("tenant_id = ? AND id IN ? AND status IN ? AND event_type <> ?", tenantID, ids,
			[]string{models.DeliveryDead, models.DeliveryDelivered}, TypeCodeCheck).
		Updates(map[string]interface{}{"status": models.DeliveryPending, "attempts": 0, "next_attempt_at": now,
			"give_up_at": now.Add(giveUpAfter), "claimed_until": nil})
	return res.RowsAffected
}
