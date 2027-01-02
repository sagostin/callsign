package handlers

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/queuecallback"

	"github.com/gofiber/fiber/v2"
)

func TestQueueWallboard(t *testing.T) {
	f := newRGQFixture(t)
	if err := f.db.AutoMigrate(&models.QueueCallback{}, &models.QueueVisit{}, &models.CallRecord{}); err != nil {
		t.Fatal(err)
	}
	const a1, a2 = "1001@one.test", "1002@one.test"
	sw := &fakeCallcenter{queues: map[string]bool{"Sales Main@one.test": true},
		tiers:  map[string]string{"Sales Main@one.test|" + a1: "0|1", "Sales Main@one.test|" + a2: "0|2"},
		agents: map[string]string{a1: "Available", a2: "On Break"}}
	h := &Handler{DB: f.db, ESLManager: sw.connect(t)}
	f.app.Use(func(c *fiber.Ctx) error {
		c.Locals("claims", &middleware.Claims{Username: "pat"})
		return c.Next()
	})
	f.app.Get("/wallboard", h.GetQueueWallboard)
	f.app.Post("/q/:id/callbacks/:callbackId/cancel", h.CancelQueueCallback)

	now := time.Now()
	long, lately := now.Add(-25*time.Hour), now.Add(-time.Hour)
	for _, v := range []interface{}{
		&models.Queue{TenantID: 1, Name: "Sales Main", Extension: "7001", Enabled: true, AnswerWithin: 30, AlertShare: 80},
		&models.Queue{TenantID: 2, Name: "Theirs", Extension: "7001", Enabled: true},
		// Today: two in time, one late, one still waiting. Yesterday's and a callback don't count.
		&models.QueueVisit{TenantID: 1, QueueID: 1, JoinedAt: now, Outcome: models.VisitAnswered, WaitSec: 30},
		&models.QueueVisit{TenantID: 1, QueueID: 1, JoinedAt: now, Outcome: models.VisitAnswered, WaitSec: 5},
		&models.QueueVisit{TenantID: 1, QueueID: 1, JoinedAt: now, Outcome: models.VisitAnswered, WaitSec: 31},
		&models.QueueVisit{TenantID: 1, QueueID: 1, JoinedAt: now},
		&models.QueueVisit{TenantID: 1, QueueID: 1, JoinedAt: long, Outcome: models.VisitAnswered},
		&models.QueueVisit{TenantID: 1, QueueID: 1, JoinedAt: now, Outcome: models.VisitAnswered, Callback: true},
		&models.QueueAgent{TenantID: 1, QueueID: 1, AgentName: a1, Status: models.AgentStatusAvailable, TierLevel: 1, TierPosition: 1},
		// Saved as available: FreeSWITCH put them on break for missed calls.
		&models.QueueAgent{TenantID: 1, QueueID: 1, AgentName: a2, Status: models.AgentStatusAvailable, TierLevel: 1, TierPosition: 2},
		&models.QueueCallback{TenantID: 1, QueueID: 1, CallerNumber: "1", CallbackNumber: "+15125550191", RequestedAt: now},
		&models.QueueCallback{TenantID: 1, QueueID: 1, CallerNumber: "2", CallbackNumber: "+15125550192", RequestedAt: lately},
		&models.QueueCallback{TenantID: 1, QueueID: 1, CallerNumber: "3", CallbackNumber: "+15125550193", RequestedAt: long, Status: models.CallbackFailed, CompletedAt: &lately},
		&models.QueueCallback{TenantID: 1, QueueID: 1, CallerNumber: "4", CallbackNumber: "+15125550194", RequestedAt: long, Status: models.CallbackFailed, CompletedAt: &long},
		&models.QueueCallback{TenantID: 2, QueueID: 2, CallerNumber: "5", CallbackNumber: "+15125550195", RequestedAt: now},
	} {
		if err := f.db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	type board struct {
		Live      bool
		Queues    []wallboardQueue
		Callbacks []struct {
			ID        uint
			QueueName string `json:"queue_name"`
			Status    string
		}
	}
	get := func() (b board) {
		t.Helper()
		st, raw := doJSON(t, f.app, "GET", "/wallboard", "")
		if st != 200 || json.Unmarshal(raw, &b) != nil || len(b.Queues) != 1 || len(b.Queues[0].Agents) != 2 {
			t.Fatalf("%d %s", st, raw)
		}
		return b
	}

	b := get()
	q := b.Queues[0]
	if !b.Live || q.Name != "Sales Main" || len(q.Waiting) != 1 || q.Waiting[0].Number != "1" {
		t.Errorf("%+v", b)
	}
	if q.Today.Calls != 3 || q.Today.Within != 2 || q.AnswerWithin != 30 || q.AlertShare != 80 {
		t.Errorf("today: %+v", q)
	}
	if a := q.Agents; a[0].State != queuecallback.AgentReady || a[0].Paused || !a[0].SignedIn || a[0].Extension != "1001" ||
		a[1].State != queuecallback.AgentOnBreak || !a[1].Paused {
		t.Errorf("agents: %+v", a)
	}
	// Open ones by turn, then the one that ended today.
	if c := b.Callbacks; len(c) != 3 || c[0].ID != 2 || c[1].ID != 1 || c[2].ID != 3 || c[0].QueueName != "Sales Main" {
		t.Errorf("callbacks: %+v", c)
	}

	for _, c := range []struct{ queue, id, code int }{{1, 5, 404}, {2, 5, 404}, {1, 3, 409}, {1, 2, 200}, {1, 2, 409}} {
		if st, raw := doJSON(t, f.app, "POST", fmt.Sprintf("/q/%d/callbacks/%d/cancel", c.queue, c.id), ""); st != c.code {
			t.Errorf("cancel %+v: %d %s", c, st, raw)
		}
	}

	// A queue FreeSWITCH can't describe isn't shown as an empty one.
	sw.mu.Lock()
	sw.broken = "list members"
	sw.mu.Unlock()
	if b := get(); b.Live || b.Queues[0].Agents[0].State != queuecallback.AgentUnknown {
		t.Errorf("unreadable queue: %+v", b)
	}
	h.ESLManager.Client.Close()
	if b := get(); b.Live || len(b.Callbacks) != 3 {
		t.Errorf("no FreeSWITCH: %+v", b)
	}
}
