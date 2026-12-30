package models

import (
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestQueueVisits(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:queue_visits?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&QueueVisit{}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	var before QueueVisitEnd
	start := func(call string, at time.Time) uint {
		return StartQueueVisit(db, QueueVisit{TenantID: 1, QueueID: 5, CallUUID: call, CallerNumber: "+15125550100", JoinedAt: at}, before)
	}
	check := func(name string, id uint, outcome string, wait, talk int, agent string) {
		t.Helper()
		var v QueueVisit
		db.First(&v, id)
		got := -1
		if v.TalkSec != nil {
			got = *v.TalkSec
		}
		if v.Outcome != outcome || v.WaitSec != wait || got != talk || v.Agent != agent {
			t.Errorf("%s: %q waited %d, talked %d with %q", name, v.Outcome, v.WaitSec, got, v.Agent)
		}
	}

	// Answered: the module says who, the call record says how long.
	id := start("a", now)
	FinishQueueVisit(db, id, QueueVisitEnd{Joined: 100, Answered: 112, Agent: "1001"})
	check("answered", id, VisitAnswered, 12, -1, "1001")
	CloseQueueVisit(db, 1, "a", QueueVisitEnd{Joined: 100, Answered: 112, Terminated: 142, Ended: 300, Agent: "1002"})
	check("closed", id, VisitAnswered, 12, 30, "1001")
	CloseQueueVisit(db, 2, "a", QueueVisitEnd{Joined: 100, Answered: 112, Ended: 900})
	check("another tenant's record", id, VisitAnswered, 12, 30, "1001")

	// Hung up, and the module didn't hear.
	id = start("b", now)
	FinishQueueVisit(db, id, QueueVisitEnd{})
	check("still open", id, "", 0, -1, "")
	CloseQueueVisit(db, 1, "b", QueueVisitEnd{Joined: 100, Ended: 109, Reason: "BREAK_OUT"})
	check("gave up", id, VisitAbandoned, 9, -1, "")

	// Waited too long, then sent on: the record's end is long after.
	id = start("c", now)
	FinishQueueVisit(db, id, QueueVisitEnd{Joined: 100, Ended: 160, Reason: "TIMEOUT"})
	CloseQueueVisit(db, 1, "c", QueueVisitEnd{Joined: 100, Ended: 400, Reason: "TIMEOUT"})
	check("timeout", id, VisitTimeout, 60, -1, "")

	// Answered in one queue and sent on to a second, where they gave up.
	// The first answer is still on the call.
	first := start("d", now)
	before = QueueVisitEnd{Joined: 100, Answered: 110, Agent: "1001"}
	second := start("d", now.Add(70*time.Second))
	check("first queue", first, VisitAnswered, 10, 60, "1001")
	CloseQueueVisit(db, 1, "d", QueueVisitEnd{Joined: 170, Answered: 110, Terminated: 165, Ended: 175, Agent: "1001"})
	check("second queue", second, VisitAbandoned, 5, -1, "")

	if err := ForgetQueueCallers(db, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	var known, all int64
	db.Model(&QueueVisit{}).Where("caller_number <> ''").Count(&known)
	db.Model(&QueueVisit{}).Count(&all)
	if known != 1 || all != 5 {
		t.Errorf("after forgetting: %d of %d still have a number", known, all)
	}
}
