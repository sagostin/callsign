package handlers

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

func TestQueueReport(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.Queue{}, &models.QueueVisit{}, &models.QueueCallback{}, &models.Extension{}, &models.CallSurvey{})
	h := &Handler{DB: db}
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error { c.Locals("tenant_id", uint(1)); return c.Next() })
	app.Get("/reports/queues", h.GetQueueReport)
	app.Get("/reports/export", h.ExportReport)

	sales, old, idle := models.Queue{TenantID: 1, Name: "Sales", Extension: "600"}, models.Queue{TenantID: 1, Name: "Old", Extension: "601"},
		models.Queue{TenantID: 1, Name: "Idle", Extension: "602"}
	gone, theirs := models.Queue{TenantID: 1, Name: "Gone", Extension: "603"}, models.Queue{TenantID: 2, Name: "Theirs", Extension: "600"}
	for _, q := range []*models.Queue{&sales, &old, &idle, &gone, &theirs} {
		if err := db.Create(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	db.Delete(&old)
	db.Delete(&gone)
	db.Create(&models.Extension{TenantID: 1, Extension: "1001", EffectiveCallerIDName: "Ann"})

	at := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -1).Add(9 * time.Hour)
	add := func(tenant uint, q models.Queue, when time.Time, outcome string, wait, talk int, callback bool) {
		v := models.QueueVisit{TenantID: tenant, QueueID: q.ID, JoinedAt: when, Outcome: outcome, WaitSec: wait, Callback: callback, CallerNumber: "+15125550100"}
		if outcome == models.VisitAnswered {
			v.Agent, v.TalkSec = "1001", &talk
		}
		if err := db.Create(&v).Error; err != nil {
			t.Fatal(err)
		}
	}
	add(1, sales, at, models.VisitAnswered, 10, 60, false)
	add(1, sales, at.Add(time.Hour), models.VisitAnswered, 40, 120, false)
	add(1, sales, at, models.VisitAbandoned, 25, 0, false)
	add(1, sales, at, models.VisitTimeout, 90, 0, false)
	add(1, sales, at, models.VisitAnswered, 1, 30, true)   // rung back
	add(1, sales, at, "", 0, 0, false)                     // still waiting
	add(1, old, at, models.VisitAnswered, 5, 10, false)    // deleted since
	add(2, theirs, at, models.VisitAbandoned, 5, 0, false) // another tenant
	add(1, sales, at.AddDate(0, 0, -40), models.VisitAbandoned, 5, 0, false)
	db.Create(&models.QueueCallback{TenantID: 1, QueueID: sales.ID, CallerNumber: "x", CallbackNumber: "y", RequestedAt: at, Status: models.CallbackCompleted})
	db.Create(&models.QueueCallback{TenantID: 1, QueueID: sales.ID, CallerNumber: "x", CallbackNumber: "y", RequestedAt: at, Status: models.CallbackPending})

	db.Create(&models.CallSurvey{TenantID: 1, QueueID: sales.ID, Agent: "1001", AskedAt: at, Answers: []models.SurveyAnswer{{Question: "Help", Score: 4}, {Question: "Speed", Score: 5}}})
	db.Create(&models.CallSurvey{TenantID: 2, QueueID: theirs.ID, Agent: "1001", AskedAt: at, Answers: []models.SurveyAnswer{{Question: "Help", Score: 1}}})

	type report struct {
		Surveys   models.SurveyReport
		Summary   QueueReportRow
		Rows      []QueueReportRow
		Agents    []QueueAgentRow
		Queues    []reportQueue
		Callbacks struct{ Asked, Spoken int }
		Abandoned []models.QueueVisit
	}
	get := func(q string) report {
		t.Helper()
		res, err := app.Test(httptest.NewRequest("GET", "/reports/queues?"+q, nil), -1)
		if err != nil || res.StatusCode != 200 {
			t.Fatalf("%s: %v %v", q, res, err)
		}
		var out struct{ Data report }
		json.NewDecoder(res.Body).Decode(&out)
		return out.Data
	}

	d := get("")
	if s := d.Summary; s.Calls != 5 || s.Answered != 3 || s.Abandoned != 1 || s.SentOn != 1 || s.Within != 2 ||
		s.WithinPct != 40 || s.AvgWait != 18.3 || s.MaxWait != 90 || s.AvgGaveUp != 25 {
		t.Errorf("summary: %+v", s)
	}
	if s := d.Surveys; s.Asked != 1 || len(s.Questions) != 2 || d.Rows[0].Survey != 4.5 || d.Agents[0].SurveyAnswers != 2 {
		t.Errorf("surveys: %+v", s)
	}
	if len(d.Rows) != 2 || d.Rows[0].Name != "Sales" || d.Rows[0].Calls != 4 || d.Rows[1].Name != "Old (deleted)" {
		t.Errorf("by queue: %+v", d.Rows)
	}
	if len(d.Agents) != 1 || d.Agents[0].Calls != 4 || d.Agents[0].Callbacks != 1 || d.Agents[0].TotalTalk != 220 ||
		d.Agents[0].AvgTalk != 55 || d.Agents[0].Name != "Ann (1001)" {
		t.Errorf("agents: %+v", d.Agents)
	}
	if len(d.Queues) != 3 || !d.Queues[2].Deleted {
		t.Errorf("queues: %+v", d.Queues)
	}
	if d.Callbacks.Asked != 2 || d.Callbacks.Spoken != 1 || len(d.Abandoned) != 1 || d.Abandoned[0].WaitSec != 25 {
		t.Errorf("callbacks %+v, abandoned %+v", d.Callbacks, d.Abandoned)
	}
	if d = get("by=hour&within=60&queue=1"); len(d.Rows) != 2 || d.Rows[0].Key != "09" || d.Rows[1].Within != 1 || d.Summary.Calls != 4 {
		t.Errorf("by hour: %+v", d)
	}
	if d = get("by=day"); len(d.Rows) != 1 || d.Rows[0].Key != at.Format("2006-01-02") {
		t.Errorf("by day: %+v", d.Rows)
	}
	if d = get("queue=999"); d.Summary.Calls != 0 || len(d.Rows) != 0 {
		t.Errorf("unknown queue: %+v", d)
	}
	if res, _ := app.Test(httptest.NewRequest("GET", "/reports/queues?by=caller", nil), -1); res.StatusCode != 400 {
		t.Errorf("grouped by caller: %d", res.StatusCode)
	}
	for by, want := range map[string]string{"queue": "Sales,4,2,1,1,1,25.0", "agent": "Ann (1001),4,1,55.0,220,4.5,2"} {
		res, _ := app.Test(httptest.NewRequest("GET", "/reports/export?type=queues&by="+by, nil), -1)
		if b, _ := io.ReadAll(res.Body); !strings.Contains(string(b), want) {
			t.Errorf("CSV by %s: %s", by, b)
		}
	}
}
