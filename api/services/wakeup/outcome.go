package wakeup

import (
	"time"

	"callsign/models"
	"callsign/services/events"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// retryable outcomes are tried again while tries are left.
func retryable(w *models.WakeupCall, outcome string) bool {
	switch outcome {
	case models.OutcomeNoAnswer, models.OutcomeBusy, models.OutcomeFailed:
		return true
	case models.OutcomeAnswered:
		return w.Confirm // answered, but nobody pressed 1
	}
	return false
}

// Finish records how an attempt ended: try again, snooze, or end the
// occurrence (and move a repeating call on to its next day). It only acts
// on an attempt still under way, so the worker and the call can't both
// finish it, and a cancelled call stays cancelled.
func Finish(db *gorm.DB, w *models.WakeupCall, outcome, why string, now time.Time) {
	loc := models.ZoneOfNumber(db, w.TenantID, w.Extension)
	upd := map[string]interface{}{}
	var event string
	data := Payload(w)
	switch {
	case outcome == models.OutcomeSnoozed:
		next := now.Add(time.Duration(w.SnoozeMin) * time.Minute)
		upd = map[string]interface{}{"status": models.WakeupPending, "next_run_at": next,
			"attempts": 0, "snoozes": w.Snoozes + 1, "last_result": "snoozed until " + next.In(loc).Format("15:04")}
		event = events.ScheduleCompleted
		data["next_attempt_at"] = next
	case retryable(w, outcome) && w.Attempts <= w.Retries:
		next := now.Add(time.Duration(w.RetryMin) * time.Minute)
		upd = map[string]interface{}{"status": models.WakeupPending, "next_run_at": next,
			"last_result": why + "; trying again at " + next.In(loc).Format("15:04")}
	default:
		// The occurrence is over.
		final := models.WakeupCompleted
		event = events.ScheduleCompleted
		if outcome != models.OutcomeConfirmed && (outcome != models.OutcomeAnswered || w.Confirm) {
			final, event = models.WakeupFailed, events.ScheduleFailed
		}
		result := why
		if outcome == models.OutcomeConfirmed || outcome == models.OutcomeAnswered {
			result = outcome + " at " + now.In(loc).Format("2006-01-02 15:04")
		}
		upd = map[string]interface{}{"status": final, "next_run_at": nil, "outcome": outcome,
			"last_result": result, "occurrence_at": nil, "attempts": 0, "snoozes": 0}
		if w.Recurrence != models.WakeupOnce {
			after := now
			if w.OccurrenceAt != nil && w.OccurrenceAt.After(after) {
				after = *w.OccurrenceAt
			}
			if n := w.NextRun(after, loc); n != nil {
				upd["status"], upd["next_run_at"] = models.WakeupPending, *n
			}
		}
	}
	res := db.Model(&models.WakeupCall{}).Where("id = ? AND status = ?", w.ID, models.WakeupRinging).Updates(upd)
	if res.Error != nil {
		log.WithError(res.Error).WithField("wakeup_id", w.ID).Warn("wakeup: saving the outcome failed")
		return
	}
	if res.RowsAffected != 1 {
		return // cancelled meanwhile, or already finished
	}
	log.WithFields(log.Fields{"wakeup_id": w.ID, "extension": w.Extension, "tenant_id": w.TenantID,
		"outcome": outcome, "attempt": w.Attempts}).Info("wakeup: " + upd["last_result"].(string))
	if event != "" {
		data["outcome"] = outcome
		data["detail"] = why
		events.Publish(db, w.TenantID, event, data, events.Options{OrderKey: "schedule:" + w.UUID.String()})
	}
}

// Payload is a scheduled call as events describe it.
func Payload(w *models.WakeupCall) map[string]interface{} {
	d := map[string]interface{}{
		"schedule_id": w.UUID.String(), "extension": w.Extension, "purpose": w.Purpose,
		"time": w.Time, "recurrence": w.Recurrence, "source": w.Source, "attempts": w.Attempts,
	}
	if w.ExternalRef != "" {
		d["external_ref"] = w.ExternalRef
	}
	if w.OccurrenceAt != nil {
		d["scheduled_for"] = *w.OccurrenceAt
	} else if w.NextRunAt != nil {
		d["scheduled_for"] = *w.NextRunAt
	}
	return d
}

// Announce raises schedule.created or schedule.cancelled.
func Announce(db *gorm.DB, w *models.WakeupCall, typ string) {
	events.Publish(db, w.TenantID, typ, Payload(w), events.Options{OrderKey: "schedule:" + w.UUID.String()})
}

// Cancel stops a call from ringing again (one already ringing finishes
// its attempt, then stays cancelled) and raises schedule.cancelled.
func Cancel(db *gorm.DB, w *models.WakeupCall) error {
	was := w.Waiting()
	w.Status = models.WakeupCancelled
	w.NextRunAt = nil
	if err := db.Model(w).Select("status", "next_run_at").Updates(w).Error; err != nil {
		return err
	}
	if was {
		Announce(db, w, events.ScheduleCancelled)
	}
	return nil
}
