package models

import (
	"time"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// QueueVisit is one caller's time in one queue, for the queue reports. A
// call sent on from one queue to another has two. The call record can't
// serve: it keeps only the last queue, and agents' own legs carry the
// queue's name too.
type QueueVisit struct {
	ID       uint   `json:"id" gorm:"primaryKey"`
	TenantID uint   `json:"tenant_id" gorm:"not null;index:idx_queue_visits_tenant_joined,priority:1"`
	QueueID  uint   `json:"queue_id" gorm:"not null;index"`
	CallUUID string `json:"call_uuid" gorm:"size:64;index"`

	CallerNumber string `json:"caller_number"`
	CallerName   string `json:"caller_name"`
	// Callback is a caller rung back at their request. They waited on
	// hold for hardly any time, which says nothing of the queue.
	Callback bool `json:"callback"`

	JoinedAt time.Time `json:"joined_at" gorm:"index:idx_queue_visits_tenant_joined,priority:2"`
	Outcome  string    `json:"outcome" gorm:"size:16"` // "" while they are in the queue
	WaitSec  int       `json:"wait_sec"`               // until answered, or until they left
	Agent    string    `json:"agent" gorm:"size:64"`   // the extension that answered
	TalkSec  *int      `json:"talk_sec,omitempty"`     // with the agent; known when the call ends
}

// How a visit ended.
const (
	VisitAnswered  = "answered"
	VisitAbandoned = "abandoned" // hung up while waiting
	VisitTimeout   = "timeout"   // waited the queue's maximum time
	VisitNoAgents  = "no_agents" // nobody was signed in
	VisitLeft      = "left"      // pressed a key to leave
	VisitMoved     = "moved"     // sent on or parked from the operator panel
)

// QueueVisitEnd is what FreeSWITCH says of a caller's time in a queue
// (its cc_… variables). Times are its own, in seconds since 1970: its clock
// can differ from ours.
type QueueVisitEnd struct {
	Reason                              string // cc_cancel_reason
	Agent                               string // extension
	Joined, Answered, Terminated, Ended int
}

// result is the outcome and the wait. A caller sent on to a second queue
// still has the first one's answer, from before they joined. ok is false
// when FreeSWITCH gave no time for it.
func (e QueueVisitEnd) result() (outcome string, wait int, ok bool) {
	if e.Joined <= 0 {
		return "", 0, false
	}
	if e.Answered >= e.Joined {
		return VisitAnswered, e.Answered - e.Joined, true
	}
	outcome = VisitAbandoned
	switch e.Reason {
	case "TIMEOUT":
		outcome = VisitTimeout
	case "NO_AGENT_TIMEOUT":
		outcome = VisitNoAgents
	case "EXIT_WITH_KEY":
		outcome = VisitLeft
	}
	return outcome, e.Ended - e.Joined, e.Ended >= e.Joined
}

// StartQueueVisit records a caller joining a queue. before is what the call
// says of the queue it was in before, if any.
func StartQueueVisit(db *gorm.DB, v QueueVisit, before QueueVisitEnd) uint {
	var last QueueVisit
	if v.CallUUID != "" && db.Where("tenant_id = ? AND call_uuid = ?", v.TenantID, v.CallUUID).
		Order("id DESC").Limit(1).Find(&last).RowsAffected == 1 {
		FinishQueueVisit(db, last.ID, before)
		// An agent sent them on: their time with that agent ends here.
		if db.First(&last, last.ID); last.Outcome == VisitAnswered && last.TalkSec == nil {
			talk := int(v.JoinedAt.Sub(last.JoinedAt).Seconds()) - last.WaitSec
			if before.Joined > 0 && before.Answered >= before.Joined && before.Terminated >= before.Answered {
				talk = before.Terminated - before.Answered
			}
			db.Model(&last).Update("talk_sec", max(talk, 0))
		}
	}
	if err := db.Create(&v).Error; err != nil {
		log.WithError(err).WithField("uuid", v.CallUUID).Warn("Queue visit not saved")
	}
	return v.ID
}

// FinishQueueVisit records how a visit ended, unless that is known.
func FinishQueueVisit(db *gorm.DB, id uint, e QueueVisitEnd) {
	outcome, wait, ok := e.result()
	if id == 0 || !ok {
		return // the call record will say (CloseQueueVisit)
	}
	set := map[string]interface{}{"outcome": outcome, "wait_sec": wait}
	if outcome == VisitAnswered {
		set["agent"] = e.Agent
	}
	if err := db.Model(&QueueVisit{}).Where("id = ? AND outcome = ''", id).Updates(set).Error; err != nil {
		log.WithError(err).WithField("visit", id).Warn("Queue visit's end not saved")
	}
}

// MoveQueueCaller records that a caller waiting in a queue is being sent on
// from the operator panel, before the queue module sees them leave and takes
// it that they hung up. undo is for when they couldn't be moved.
func MoveQueueCaller(db *gorm.DB, tenantID uint, callUUID string) (undo func()) {
	var v QueueVisit
	if db.Where("tenant_id = ? AND call_uuid = ? AND outcome = ''", tenantID, callUUID).
		Order("id DESC").Limit(1).Find(&v).RowsAffected == 0 {
		return func() {}
	}
	db.Model(&QueueVisit{}).Where("id = ? AND outcome = ''", v.ID).
		Updates(map[string]interface{}{"outcome": VisitMoved, "wait_sec": max(int(time.Since(v.JoinedAt).Seconds()), 0)})
	return func() {
		db.Model(&QueueVisit{}).Where("id = ? AND outcome = ?", v.ID, VisitMoved).Updates(map[string]interface{}{"outcome": "", "wait_sec": 0})
	}
}

// CloseQueueVisit fills in what is missing of a call's last visit from its
// call record: how it ended, when the queue module didn't hear, and the
// time spent with the agent.
func CloseQueueVisit(db *gorm.DB, tenantID uint, callUUID string, e QueueVisitEnd) {
	var v QueueVisit
	if e.Joined <= 0 || db.Where("tenant_id = ? AND call_uuid = ?", tenantID, callUUID).
		Order("id DESC").Limit(1).Find(&v).RowsAffected == 0 {
		return
	}
	FinishQueueVisit(db, v.ID, e)
	if outcome, _, _ := e.result(); outcome != VisitAnswered {
		return
	}
	end := e.Ended
	if e.Terminated >= e.Answered {
		end = e.Terminated
	}
	db.Model(&QueueVisit{}).Where("id = ? AND outcome = ? AND talk_sec IS NULL", v.ID, VisitAnswered).
		Update("talk_sec", max(end-e.Answered, 0))
	if e.Agent != "" {
		db.Model(&QueueVisit{}).Where("id = ? AND outcome = ? AND agent = ''", v.ID, VisitAnswered).Update("agent", e.Agent)
	}
}

// ForgetQueueCallers blanks who called in visits from before cutoff. The
// visits stay, for the reports.
func ForgetQueueCallers(db *gorm.DB, cutoff time.Time) error {
	return db.Model(&QueueVisit{}).Where("joined_at < ? AND (caller_number <> '' OR caller_name <> '')", cutoff).
		Updates(map[string]interface{}{"caller_number": "", "caller_name": ""}).Error
}
