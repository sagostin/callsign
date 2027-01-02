// Package queuecallback rings back callers who asked their queue to. The
// requests and how each ended live in the database, so a restart carries on
// where it stopped, and with several API servers only one places each call.
package queuecallback

import (
	"errors"
	"strings"
	"time"

	"callsign/models"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Why a caller can't be rung back.
var (
	errNoNumber   = errors.New("the caller's number can't be rung")
	errOwnNumber  = errors.New("the caller's number is one of the tenant's own")
	errEmergency  = errors.New("emergency numbers are never rung")
	errNoCallerID = errors.New("there is no number for the callback to come from")
)

// open are the states of a callback that hasn't ended.
var open = []string{models.CallbackPending, models.CallbackCalling, models.CallbackConnected}

// underWay are the states with a call up.
var underWay = []string{models.CallbackCalling, models.CallbackConnected}

// Caller is who is in the queue.
type Caller struct {
	Number, Name string
	Extension    string // the tenant's extension calling, "" for an outside caller
	Inbound      string // the tenant's number they rang, if any
	Priority     string // models.PriorityHigh, …
	Skill        *uint  // the one they need
}

// Target is the number to ring c back on: their extension, or their number
// in E.164. "" when there is none (a withheld number, say).
func Target(db *gorm.DB, tenantID uint, c Caller) string {
	if c.Extension != "" {
		return c.Extension
	}
	if n := models.TenantCountry(db, tenantID).ToE164(strings.TrimSpace(c.Number)); models.IsE164(n) {
		return n
	}
	return ""
}

// Allowed says why number can't be rung back for q, or nil. Callers are only
// offered what can be done.
func Allowed(db *gorm.DB, q *models.Queue, number, inbound string) error {
	if number == "" {
		return errNoNumber
	}
	if !strings.HasPrefix(number, "+") {
		return nil // an extension
	}
	if models.OwnsNumber(db, q.TenantID, number) {
		return errOwnNumber // it would ring a queue or a menu, not a person
	}
	if callerID(db, q, inbound) == "" {
		return errNoCallerID
	}
	_, err := route(db, q, number)
	return err
}

// route picks how to call an outside number for q.
func route(db *gorm.DB, q *models.Queue, number string) (models.OutboundPick, error) {
	pick, err := models.PickOutboundRoute(db, q.TenantID, number, classes(q))
	if err == nil && (pick.Emergency || pick.Country.IsEmergency(pick.Sent)) {
		err = errEmergency
	}
	return pick, err
}

// classes are the call classes a queue's callbacks may use. The number comes
// from whoever called, who can send any caller ID: other countries have to
// be switched on, and premium numbers are never rung.
func classes(q *models.Queue) string {
	if q.CallbackInternational {
		return models.TollNoInternational + "," + models.TollInternational
	}
	return models.TollNoInternational
}

// callerID is the number an outside callback comes from.
func callerID(db *gorm.DB, q *models.Queue, inbound string) string {
	for _, n := range []string{q.CallbackCallerID, inbound} {
		if n != "" && models.OwnsNumber(db, q.TenantID, n) {
			return n
		}
	}
	return models.TenantFallbackCallerID(db, q.TenantID)
}

// Request saves c's wish to be rung back. Someone who already asked keeps
// their first request, and their place.
func Request(db *gorm.DB, q *models.Queue, c Caller, now time.Time) error {
	number := Target(db, q.TenantID, c)
	if err := Allowed(db, q, number, c.Inbound); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := lockTenant(tx, q.TenantID); err != nil {
			return err
		}
		var n int64
		if err := tx.Model(&models.QueueCallback{}).Where("tenant_id = ? AND queue_id = ? AND callback_number = ? AND status = ?",
			q.TenantID, q.ID, number, models.CallbackPending).Count(&n).Error; err != nil || n > 0 {
			return err
		}
		return tx.Create(&models.QueueCallback{QueueID: q.ID, TenantID: q.TenantID, CallerNumber: c.Number, CallerName: c.Name,
			CallbackNumber: number, InboundNumber: c.Inbound, Priority: c.Priority, SkillID: c.Skill, Status: models.CallbackPending, RequestedAt: now,
			MaxAttempts: max(q.CallbackMaxAttempts, 1)}).Error
	})
}

// lockTenant makes API servers take turns with a tenant's callbacks until
// the transaction ends.
func lockTenant(tx *gorm.DB, tenantID uint) error {
	var t models.Tenant
	return tx.Clauses(clause.Locking{Strength: "NO KEY UPDATE"}).Select("id").First(&t, tenantID).Error
}

// Served ends a caller's pending callback: they rang again and spoke to an
// agent.
func Served(db *gorm.DB, q *models.Queue, c Caller) {
	number := Target(db, q.TenantID, c)
	if number == "" {
		return
	}
	db.Model(&models.QueueCallback{}).Where("tenant_id = ? AND queue_id = ? AND callback_number = ? AND status = ?",
		q.TenantID, q.ID, number, models.CallbackPending).
		Updates(final(models.CallbackCompleted, "They rang again and spoke to an agent", time.Now()))
}

// final are the fields of a callback that ended.
func final(status, result string, now time.Time) map[string]interface{} {
	return map[string]interface{}{"status": status, "result": result, "next_at": nil, "completed_at": now}
}

// maxConnected is how long someone who answered may wait for the agent
// before the callback is written off; its call record normally ends it.
const maxConnected = 30 * time.Minute

func connect(db *gorm.DB, callUUID string, now time.Time) error {
	return db.Model(&models.QueueCallback{}).Where("call_uuid = ? AND status = ?", callUUID, models.CallbackCalling).
		Updates(map[string]interface{}{"status": models.CallbackConnected, "result": "Answered, waiting for the agent",
			"next_at": now.Add(maxConnected)}).Error
}

// Answered finds the callback an answered call belongs to, with its queue,
// and marks it.
func Answered(db *gorm.DB, tenantID uint, callUUID string) (*models.QueueCallback, *models.Queue, bool) {
	var cb models.QueueCallback
	var q models.Queue
	if callUUID == "" || db.Where("tenant_id = ? AND call_uuid = ?", tenantID, callUUID).First(&cb).Error != nil ||
		db.Where("tenant_id = ? AND enabled = ?", tenantID, true).First(&q, cb.QueueID).Error != nil {
		return nil, nil, false
	}
	connect(db, callUUID, time.Now())
	return &cb, &q, true
}

// Finish ends an answered callback: spoke to an agent, or not. Hearing that
// they did corrects an earlier "not".
func Finish(db *gorm.DB, callUUID string, agent bool, result string) {
	status, from := models.CallbackFailed, underWay
	if agent {
		status, from = models.CallbackCompleted, append([]string{models.CallbackFailed}, underWay...)
	}
	if callUUID == "" {
		return
	}
	db.Model(&models.QueueCallback{}).Where("call_uuid = ? AND status IN ?", callUUID, from).
		Updates(final(status, result, time.Now()))
}

// settle is how long a try's worker has to act on what the switch told it
// before its call record decides.
const settle = 30 * time.Second

// Ended reads a callback call's record: whether anyone answered, and
// whether an agent did. It closes calls whose worker is gone.
func Ended(db *gorm.DB, tenantID uint, callUUID, cause string, billsec int, agent bool, now time.Time) {
	switch {
	case agent:
		Finish(db, callUUID, true, "They spoke to an agent")
	case billsec > 0:
		Finish(db, callUUID, false, "They answered, but the call ended before an agent did")
	default:
		// The worker may be about to try a second gateway, so it isn't
		// ended here; the next tick does if the worker doesn't.
		db.Model(&models.QueueCallback{}).Where("tenant_id = ? AND call_uuid = ? AND status = ?", tenantID, callUUID, models.CallbackCalling).
			Updates(map[string]interface{}{"unanswered": cause, "next_at": now.Add(settle)})
	}
}
