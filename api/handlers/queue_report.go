package handlers

import (
	"encoding/csv"
	"fmt"
	"strconv"
	"time"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// Queue reports, from the visits the queue module records (models.QueueVisit).
// Days and hours are the tenant's. Callers rung back at their request count
// for the agent who spoke to them, but not towards the queue's calls and
// waits.

const (
	defaultAnswerWithin = 20 // seconds
	maxAnswerWithin     = 3600
)

// queueGroups are the ways the report can be grouped, and the label in a CSV.
var queueGroups = map[string]string{"queue": "Queue", "day": "Date", "hour": "Hour", "agent": "Agent"}

// QueueReportRow is a group's callers.
type QueueReportRow struct {
	Key       string  `json:"key"`
	Name      string  `json:"name"`
	Calls     int64   `json:"calls"`
	Answered  int64   `json:"answered"`
	Abandoned int64   `json:"abandoned"` // hung up while waiting
	SentOn    int64   `json:"sent_on"`   // waited too long, no agents, or pressed a key to leave
	Within    int64   `json:"within"`    // answered within the target
	AvgWait   float64 `json:"avg_wait_sec"`
	MaxWait   int64   `json:"max_wait_sec"`
	AvgGaveUp float64 `json:"avg_abandoned_wait_sec"`

	AnsweredPct  float64 `json:"answered_pct"`
	AbandonedPct float64 `json:"abandoned_pct"`
	WithinPct    float64 `json:"within_pct"` // of all calls
}

func (r *QueueReportRow) finish() {
	pct := func(n int64) float64 {
		if r.Calls == 0 {
			return 0
		}
		return round(float64(n)*100/float64(r.Calls), 1)
	}
	r.AnsweredPct, r.AbandonedPct, r.WithinPct = pct(r.Answered), pct(r.Abandoned), pct(r.Within)
	r.AvgWait, r.AvgGaveUp = round(r.AvgWait, 1), round(r.AvgGaveUp, 1)
}

// QueueAgentRow is what an agent answered.
type QueueAgentRow struct {
	Agent     string  `json:"agent"`
	Name      string  `json:"name"` // "Alice (1001)"
	Calls     int64   `json:"calls"`
	Callbacks int64   `json:"callbacks"` // of those, callers rung back
	AvgTalk   float64 `json:"avg_talk_sec"`
	TotalTalk int64   `json:"total_talk_sec"`
}

// queueReport is one request's range and filters.
type queueReport struct {
	h          *Handler
	tenant     uint
	loc        *time.Location
	start, end string
	from, to   time.Time
	queue      uint
	within     int
}

func (h *Handler) queueReport(c *fiber.Ctx) queueReport {
	r := queueReport{h: h, tenant: middleware.GetTenantID(c), queue: uint(max(c.QueryInt("queue"), 0)),
		within: min(max(c.QueryInt("within", defaultAnswerWithin), 1), maxAnswerWithin)}
	r.loc = models.TenantLocation(h.DB, r.tenant)
	const layout = "2006-01-02"
	day := func(name string, ago int) time.Time {
		if t, err := time.ParseInLocation(layout, c.Query(name), r.loc); err == nil {
			return t
		}
		y, m, d := time.Now().In(r.loc).Date()
		return time.Date(y, m, d-ago, 0, 0, 0, 0, r.loc)
	}
	from, last := day("start", 29), day("end", 0)
	r.start, r.end = from.Format(layout), last.Format(layout)
	r.from, r.to = from.UTC(), last.AddDate(0, 0, 1).UTC()
	return r
}

// ended is the visits that ended in the range.
func (r queueReport) ended() *gorm.DB {
	q := r.h.DB.Model(&models.QueueVisit{}).
		Where("tenant_id = ? AND joined_at >= ? AND joined_at < ? AND outcome <> ''", r.tenant, r.from, r.to)
	if r.queue > 0 {
		q = q.Where("queue_id = ?", r.queue)
	}
	return q
}

func (r queueReport) rows(by string) ([]QueueReportRow, error) {
	key, args := "''", []interface{}{}
	sqlite := r.h.DB.Dialector.Name() == "sqlite"
	switch {
	case by == "queue":
		key = "CAST(queue_id AS TEXT)"
	case by == "day" && sqlite:
		key = "strftime('%Y-%m-%d', joined_at)"
	case by == "hour" && sqlite:
		key = "strftime('%H', joined_at)"
	case by == "day":
		key, args = "to_char(joined_at AT TIME ZONE ?, 'YYYY-MM-DD')", append(args, r.loc.String())
	case by == "hour":
		key, args = "to_char(joined_at AT TIME ZONE ?, 'HH24')", append(args, r.loc.String())
	}
	args = append(args, models.VisitAnswered, models.VisitAbandoned, models.VisitAnswered, models.VisitAbandoned,
		models.VisitAnswered, r.within, models.VisitAnswered, models.VisitAbandoned)
	var rows []QueueReportRow
	err := r.ended().Where("callback = ?", false).Select(key+" AS key, COUNT(*) AS calls, "+
		"COALESCE(SUM(CASE WHEN outcome = ? THEN 1 ELSE 0 END), 0) AS answered, "+
		"COALESCE(SUM(CASE WHEN outcome = ? THEN 1 ELSE 0 END), 0) AS abandoned, "+
		"COALESCE(SUM(CASE WHEN outcome NOT IN (?, ?) THEN 1 ELSE 0 END), 0) AS sent_on, "+
		"COALESCE(SUM(CASE WHEN outcome = ? AND wait_sec <= ? THEN 1 ELSE 0 END), 0) AS within, "+
		"COALESCE(AVG(CASE WHEN outcome = ? THEN wait_sec END), 0) AS avg_wait, "+
		"COALESCE(MAX(wait_sec), 0) AS max_wait, "+
		"COALESCE(AVG(CASE WHEN outcome = ? THEN wait_sec END), 0) AS avg_gave_up", args...).
		Group("key").Order("key").Scan(&rows).Error
	for i := range rows {
		rows[i].finish()
		rows[i].Name = rows[i].Key
	}
	return rows, err
}

func (r queueReport) agents() ([]QueueAgentRow, error) {
	rows := []QueueAgentRow{}
	if err := r.ended().Where("outcome = ?", models.VisitAnswered).Select("agent, COUNT(*) AS calls, " +
		"COALESCE(SUM(CASE WHEN callback THEN 1 ELSE 0 END), 0) AS callbacks, " +
		"COALESCE(AVG(talk_sec), 0) AS avg_talk, COALESCE(SUM(talk_sec), 0) AS total_talk").
		Group("agent").Order("calls DESC, agent").Scan(&rows).Error; err != nil {
		return nil, err
	}
	for i := range rows {
		rows[i].AvgTalk = round(rows[i].AvgTalk, 1)
		if rows[i].Name = models.ExtensionDisplayName(r.h.DB, r.tenant, rows[i].Agent); rows[i].Name == "" {
			rows[i].Name = rows[i].Agent // the extension is gone
		}
	}
	return rows, nil
}

type reportQueue struct {
	ID      uint   `json:"id"`
	Name    string `json:"name"`
	Deleted bool   `json:"deleted"`
}

// queues are the tenant's queues, and the deleted ones with calls in the
// range.
func (r queueReport) queues() []reportQueue {
	var all []models.Queue
	seen := r.h.DB.Model(&models.QueueVisit{}).Select("queue_id").
		Where("tenant_id = ? AND joined_at >= ? AND joined_at < ?", r.tenant, r.from, r.to)
	r.h.DB.Unscoped().Select("id", "name", "deleted_at").
		Where("tenant_id = ? AND (deleted_at IS NULL OR id IN (?))", r.tenant, seen).
		Order("deleted_at IS NOT NULL, name, id").Find(&all)
	out := make([]reportQueue, 0, len(all))
	for _, q := range all {
		out = append(out, reportQueue{q.ID, q.Name, q.DeletedAt.Valid})
	}
	return out
}

// named is rows("queue") with the queues' names, in the order of queues.
func (r queueReport) named(rows []QueueReportRow, queues []reportQueue) []QueueReportRow {
	at := map[string]QueueReportRow{}
	for _, row := range rows {
		at[row.Key] = row
	}
	out := []QueueReportRow{}
	for _, q := range queues {
		key := strconv.FormatUint(uint64(q.ID), 10)
		if row, ok := at[key]; ok {
			if row.Name = q.Name; q.Deleted {
				row.Name += " (deleted)"
			}
			out = append(out, row)
		}
	}
	return out
}

// GetQueueReport is what became of a queue's callers over a range: totals,
// the groups, each agent's calls, and the last callers who gave up.
func (h *Handler) GetQueueReport(c *fiber.Ctx) error {
	by := c.Query("by", "queue")
	if by == "agent" || queueGroups[by] == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Group by queue, day or hour"})
	}
	r := h.queueReport(c)
	queues := r.queues()
	totals, err := r.rows("")
	rows, err2 := r.rows(by)
	agents, err3 := r.agents()
	for _, e := range []error{err, err2, err3} {
		if e != nil {
			h.logError("REPORTS", "Queue report: "+e.Error(), h.reqFields(c, nil))
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't build the report"})
		}
	}
	var total QueueReportRow
	if len(totals) > 0 {
		total = totals[0]
	}
	if by == "queue" {
		rows = r.named(rows, queues)
	}

	// Callers who asked to be rung back never joined the queue.
	var callbacks struct {
		Asked  int64 `json:"asked"`
		Spoken int64 `json:"spoken"` // spoke to an agent since
	}
	cb := h.DB.Model(&models.QueueCallback{}).Where("tenant_id = ? AND requested_at >= ? AND requested_at < ?", r.tenant, r.from, r.to)
	if r.queue > 0 {
		cb = cb.Where("queue_id = ?", r.queue)
	}
	cb.Select("COUNT(*) AS asked, COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS spoken", models.CallbackCompleted).Scan(&callbacks)

	gaveUp := []models.QueueVisit{}
	r.ended().Where("outcome = ? AND callback = ?", models.VisitAbandoned, false).
		Order("joined_at DESC").Limit(20).Find(&gaveUp)

	if rows == nil {
		rows = []QueueReportRow{}
	}
	return c.JSON(fiber.Map{"data": fiber.Map{
		"summary": total, "by": by, "rows": rows, "agents": agents, "queues": queues,
		"callbacks": callbacks, "abandoned": gaveUp, "within": r.within, "time_zone": r.loc.String(),
	}, "start": r.start, "end": r.end})
}

// writeQueueCSV is the queue report's CSV export.
func (h *Handler) writeQueueCSV(c *fiber.Ctx) error {
	by := c.Query("by", "queue")
	if queueGroups[by] == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Group by queue, day, hour or agent"})
	}
	r := h.queueReport(c)
	w := csv.NewWriter(c)
	if by == "agent" {
		rows, err := r.agents()
		if err != nil {
			return err
		}
		w.Write([]string{"Agent", "Calls answered", "Of those, callbacks", "Average talk (s)", "Total talk (s)"})
		for _, a := range rows {
			w.Write([]string{csvCell(a.Name), fmt.Sprint(a.Calls), fmt.Sprint(a.Callbacks),
				fmt.Sprintf("%.1f", a.AvgTalk), fmt.Sprint(a.TotalTalk)})
		}
		w.Flush()
		return w.Error()
	}
	rows, err := r.rows(by)
	if err != nil {
		return err
	}
	if by == "queue" {
		rows = r.named(rows, r.queues())
	}
	w.Write([]string{queueGroups[by], "Calls", "Answered", "Hung up waiting", "Sent on", fmt.Sprintf("Answered within %d s", r.within),
		fmt.Sprintf("Within %d s %%", r.within), "Average wait (s)", "Longest wait (s)", "Average wait before hanging up (s)"})
	for _, q := range rows {
		w.Write([]string{csvCell(q.Name), fmt.Sprint(q.Calls), fmt.Sprint(q.Answered), fmt.Sprint(q.Abandoned), fmt.Sprint(q.SentOn),
			fmt.Sprint(q.Within), fmt.Sprintf("%.1f", q.WithinPct), fmt.Sprintf("%.1f", q.AvgWait), fmt.Sprint(q.MaxWait), fmt.Sprintf("%.1f", q.AvgGaveUp)})
	}
	w.Flush()
	return w.Error()
}
