package handlers

import (
	"cmp"
	"encoding/csv"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// =====================
// Reports & Analytics
// =====================

const reportDay = "2006-01-02"

// reportRange is the days a report covers, in the tenant's time zone.
type reportRange struct {
	tenant     uint
	loc        *time.Location
	start, end string    // the first and last day
	from, to   time.Time // [from, to), in UTC
}

// reportRange reads ?start= and ?end= (YYYY-MM-DD, end inclusive), or
// ?last=<days> for the days up to today. Without either, or for a date that
// can't be read, it's the last 30 days.
func (h *Handler) reportRange(c *fiber.Ctx) reportRange {
	r := reportRange{tenant: middleware.GetTenantID(c)}
	r.loc = models.TenantLocation(h.DB, r.tenant)
	last := min(max(c.QueryInt("last", 30), 1), 3660)
	day := func(name string, ago int) time.Time {
		if c.Query("last") == "" {
			if t, err := time.ParseInLocation(reportDay, c.Query(name), r.loc); err == nil {
				return t
			}
		}
		y, m, d := time.Now().In(r.loc).Date()
		return time.Date(y, m, d-ago, 0, 0, 0, 0, r.loc)
	}
	from, until := day("start", last-1), day("end", 0)
	r.start, r.end = from.Format(reportDay), until.Format(reportDay)
	r.from, r.to = from.UTC(), until.AddDate(0, 0, 1).UTC()
	return r
}

// calls is the tenant's calls that started in the range.
func (r reportRange) calls(db *gorm.DB) *gorm.DB {
	return db.Model(&models.CallRecord{}).Where("tenant_id = ? AND start_time >= ? AND start_time < ?", r.tenant, r.from, r.to)
}

// periods are what times can be grouped by: a day, the hour of the day over
// all days, or each hour or week (its Monday). As Postgres writes them, and as
// Go does.
var periods = map[string]struct{ sql, layout string }{
	"day":     {"YYYY-MM-DD", reportDay},
	"hour":    {"HH24", "15"},
	"by_hour": {`YYYY-MM-DD"T"HH24:00`, "2006-01-02T15:00"},
	"week":    {"YYYY-MM-DD", reportDay},
}

// key is the SQL naming the period a time falls in, in the tenant's time
// zone. SQLite, used by the tests, only knows UTC.
func (r reportRange) key(db *gorm.DB, col, period string) (string, []interface{}) {
	if db.Dialector.Name() == "sqlite" {
		layout := map[string]string{"hour": "%H", "by_hour": "%Y-%m-%dT%H:00"}[period]
		if period == "week" {
			return "strftime('%Y-%m-%d', " + col + ", 'weekday 0', '-6 days')", nil
		}
		return "strftime('" + cmp.Or(layout, "%Y-%m-%d") + "', " + col + ")", nil
	}
	local := col + " AT TIME ZONE ?"
	if period == "week" {
		local = "date_trunc('week', " + local + ")"
	}
	return "to_char(" + local + ", '" + periods[period].sql + "')", []interface{}{r.loc.String()}
}

// maxPeriods is how many bars a report fills in; longer ranges list only the
// periods with calls.
const maxPeriods = 800

// all lists the range's periods up to now, so those without calls show.
func (r reportRange) all(period string) []string {
	var out []string
	add := func(k string) {
		if len(out) == 0 || out[len(out)-1] != k { // an hour the clocks repeat
			out = append(out, k)
		}
	}
	until := r.to
	if now := time.Now(); now.Before(until) {
		until = now
	}
	layout := periods[period].layout
	if period == "by_hour" {
		for t := r.from; t.Before(until) && len(out) <= maxPeriods; t = t.Add(time.Hour) {
			add(t.In(r.loc).Format(layout))
		}
		return out
	}
	y, m, d := r.from.In(r.loc).Date()
	step := 1
	if period == "week" {
		step = 7
		d -= (int(r.from.In(r.loc).Weekday()) + 6) % 7
	}
	for i := 0; len(out) <= maxPeriods; i += step {
		t := time.Date(y, m, d+i, 0, 0, 0, 0, r.loc)
		if !t.Before(until) {
			break
		}
		add(t.Format(layout))
	}
	return out
}

// VolumeRow is a period's calls.
type VolumeRow struct {
	Period     string  `json:"period"` // the tenant's clock: 2026-12-30, or 2026-12-30T14:00 by the hour
	TotalCalls int64   `json:"total_calls"`
	Answered   int64   `json:"answered"`
	Missed     int64   `json:"missed"`
	AvgDur     float64 `json:"avg_duration_seconds"`
}

func (r reportRange) volume(db *gorm.DB, period, direction string) ([]VolumeRow, error) {
	q := r.calls(db)
	if direction != "" {
		q = q.Where("direction = ?", direction)
	}
	key, args := r.key(db, "start_time", period)
	rows := []VolumeRow{}
	err := q.Select(key+" AS period, COUNT(*) AS total_calls, COUNT(answer_time) AS answered, "+
		"COUNT(*) - COUNT(answer_time) AS missed, COALESCE(AVG(duration), 0) AS avg_dur", args...).
		Group("period").Order("period").Scan(&rows).Error
	all := r.all(period)
	if err != nil || len(all) > maxPeriods {
		return rows, err
	}
	// Kept even if the database's time zone table names a period Go's doesn't.
	had := map[string]bool{}
	for _, row := range rows {
		had[row.Period] = true
	}
	for _, p := range all {
		if !had[p] {
			rows = append(rows, VolumeRow{Period: p})
		}
	}
	slices.SortFunc(rows, func(a, b VolumeRow) int { return cmp.Compare(a.Period, b.Period) })
	return rows, nil
}

// reportFailed answers a report that couldn't be read.
func (h *Handler) reportFailed(c *fiber.Ctx, err error) error {
	h.logError("REPORTS", "Report: "+err.Error(), h.reqFields(c, nil))
	return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't build the report"})
}

// GetCallVolumeReport is calls by hour, day or week.
func (h *Handler) GetCallVolumeReport(c *fiber.Ctx) error {
	interval := c.Query("interval", "hour")
	period := interval
	switch interval {
	case "day", "week":
	default:
		interval, period = "hour", "by_hour"
	}
	r := h.reportRange(c)
	rows, err := r.volume(h.DB, period, c.Query("direction"))
	if err != nil {
		return h.reportFailed(c, err)
	}
	return c.JSON(fiber.Map{"data": rows, "interval": interval, "start": r.start, "end": r.end, "time_zone": r.loc.String()})
}

// GetAgentPerformanceReport returns agent-level performance metrics
func (h *Handler) GetAgentPerformanceReport(c *fiber.Ctx) error {
	r := h.reportRange(c)

	type AgentMetrics struct {
		AgentName     string  `json:"agent_name"`
		ExtensionID   uint    `json:"extension_id"`
		TotalCalls    int64   `json:"total_calls"`
		Answered      int64   `json:"answered"`
		Missed        int64   `json:"missed"`
		AvgTalkTime   float64 `json:"avg_talk_time_seconds"`
		TotalTalkTime float64 `json:"total_talk_time_seconds"`
	}

	var metrics []AgentMetrics
	h.DB.Table("call_records").
		Select("call_records.extension as agent_name, COALESCE(MAX(extensions.id), 0) as extension_id, "+
			"COUNT(*) as total_calls, "+
			"COALESCE(SUM(CASE WHEN answer_time IS NOT NULL THEN 1 ELSE 0 END), 0) as answered, "+
			"COALESCE(SUM(CASE WHEN answer_time IS NULL THEN 1 ELSE 0 END), 0) as missed, "+
			"COALESCE(AVG(CASE WHEN billable_sec > 0 THEN billable_sec ELSE NULL END), 0) as avg_talk_time, "+
			"COALESCE(SUM(billable_sec), 0) as total_talk_time").
		Joins("LEFT JOIN extensions ON extensions.tenant_id = call_records.tenant_id AND extensions.extension = call_records.extension AND extensions.deleted_at IS NULL").
		Where("call_records.tenant_id = ? AND call_records.extension <> '' AND call_records.start_time >= ? AND call_records.start_time < ?",
			r.tenant, r.from, r.to).
		Group("call_records.extension").
		Order("total_calls DESC").
		Find(&metrics)

	return c.JSON(fiber.Map{"data": metrics, "start": r.start, "end": r.end})
}

// talkTime is the SQL for how long a call was talked on: from when someone
// picked up, or for a call nobody was put through on (a menu, voicemail, a
// conference) since it was answered.
func talkTime(db *gorm.DB) string {
	secs := "EXTRACT(EPOCH FROM (end_time - bridge_time))"
	if db.Dialector.Name() == "sqlite" {
		secs = "(julianday(end_time) - julianday(bridge_time)) * 86400"
	}
	return "COALESCE(SUM(CASE WHEN bridge_time IS NOT NULL AND end_time IS NOT NULL THEN " + secs + " ELSE billable_sec END), 0)"
}

// ExtensionUsageRow is an extension's calls. Calls to a ring group or queue
// count for whoever answered, not as missed by the others.
type ExtensionUsageRow struct {
	Extension string `json:"extension"`
	Name      string `json:"name"` // "Alice (1001)"
	Deleted   bool   `json:"deleted"`
	Outside   int64  `json:"made_outside"` // calls made to outside numbers
	Inside    int64  `json:"made_inside"`  // and within the company
	Answered  int64  `json:"answered"`
	Missed    int64  `json:"missed"` // calls to the extension nobody picked up
	Talk      int64  `json:"talk_sec"`
}

func (r *ExtensionUsageRow) total() int64 { return r.Outside + r.Inside + r.Answered + r.Missed }

func (r reportRange) extensions(db *gorm.DB) ([]ExtensionUsageRow, error) {
	type sum struct {
		Ext            string
		Outside, Calls int64
		Talk           float64
	}
	var made, answered, missed []sum
	if err := r.calls(db).Where("extension <> ''").Select("extension AS ext, COUNT(*) AS calls, "+
		"COALESCE(SUM(CASE WHEN direction = ? THEN 1 ELSE 0 END), 0) AS outside, "+talkTime(db)+" AS talk", models.CallDirectionOutbound).
		Group("ext").Scan(&made).Error; err != nil {
		return nil, err
	}
	if err := r.calls(db).Where("answered_by <> ''").Select("answered_by AS ext, COUNT(*) AS calls, " + talkTime(db) + " AS talk").
		Group("ext").Scan(&answered).Error; err != nil {
		return nil, err
	}
	// A call that went to several extensions in turn, and nobody answered, is
	// missed by each.
	if err := db.Table("call_events AS e").
		Joins("JOIN call_records AS r ON r.aleg_uuid = e.call_uuid AND r.tenant_id = e.tenant_id").
		Where("e.tenant_id = ? AND e.kind = ? AND e.number <> '' AND r.start_time >= ? AND r.start_time < ? AND r.bridge_time IS NULL",
			r.tenant, models.StepExtension, r.from, r.to).
		Select("e.number AS ext, COUNT(DISTINCT e.call_uuid) AS calls").Group("e.number").Scan(&missed).Error; err != nil {
		return nil, err
	}

	var live []models.Extension
	if err := db.Select("extension", "effective_caller_id_name").Where("tenant_id = ?", r.tenant).Find(&live).Error; err != nil {
		return nil, err
	}
	rows := map[string]*ExtensionUsageRow{}
	for _, e := range live {
		name := e.Extension
		if n := e.EffectiveCallerIDName; n != "" && n != e.Extension {
			name = n + " (" + e.Extension + ")"
		}
		rows[e.Extension] = &ExtensionUsageRow{Extension: e.Extension, Name: name}
	}
	row := func(ext string) *ExtensionUsageRow {
		if rows[ext] == nil {
			rows[ext] = &ExtensionUsageRow{Extension: ext, Name: ext, Deleted: true}
		}
		return rows[ext]
	}
	for _, s := range made {
		e := row(s.Ext)
		e.Outside, e.Inside, e.Talk = s.Outside, s.Calls-s.Outside, int64(s.Talk+0.5)
	}
	for _, s := range answered {
		e := row(s.Ext)
		e.Answered, e.Talk = s.Calls, e.Talk+int64(s.Talk+0.5)
	}
	for _, s := range missed {
		row(s.Ext).Missed = s.Calls
	}
	out := make([]ExtensionUsageRow, 0, len(rows))
	for _, e := range rows {
		// Old records can hold a phone's sign-in name or an outside number.
		if e.Deleted && strings.Trim(e.Extension, "0123456789") != "" {
			continue
		}
		out = append(out, *e)
	}
	slices.SortFunc(out, func(a, b ExtensionUsageRow) int {
		return cmp.Or(cmp.Compare(b.total(), a.total()), cmp.Compare(a.Extension, b.Extension))
	})
	return out, nil
}

// GetExtensionUsageReport is each extension's calls, busiest first, with the
// extensions that had none.
func (h *Handler) GetExtensionUsageReport(c *fiber.Ctx) error {
	r := h.reportRange(c)
	rows, err := r.extensions(h.DB)
	if err != nil {
		return h.reportFailed(c, err)
	}
	return c.JSON(fiber.Map{"data": rows, "start": r.start, "end": r.end, "time_zone": r.loc.String()})
}

// GetKPIReport is the totals of the tenant's calls.
func (h *Handler) GetKPIReport(c *fiber.Ctx) error {
	r := h.reportRange(c)
	var k struct {
		TotalCalls     int64   `json:"total_calls"`
		AnsweredCalls  int64   `json:"answered_calls"`
		MissedCalls    int64   `json:"missed_calls"`
		ASR            float64 `json:"asr_percent"`
		ACD            float64 `json:"acd_seconds"`
		TotalMinutes   float64 `json:"total_minutes"`
		AvgCallsPerDay float64 `json:"avg_calls_per_day"`
	}
	if err := r.calls(h.DB).Select("COUNT(*) AS total_calls, COUNT(answer_time) AS answered_calls, " +
		"COUNT(*) - COUNT(answer_time) AS missed_calls, " +
		"COALESCE(AVG(CASE WHEN billable_sec > 0 THEN billable_sec END), 0) AS acd, " +
		"COALESCE(SUM(billable_sec) / 60.0, 0) AS total_minutes").Scan(&k).Error; err != nil {
		return h.reportFailed(c, err)
	}
	if k.TotalCalls > 0 {
		k.ASR = float64(k.AnsweredCalls) * 100 / float64(k.TotalCalls)
	}
	if days := r.to.Sub(r.from).Hours() / 24; days > 0 {
		k.AvgCallsPerDay = float64(k.TotalCalls) / days
	}
	return c.JSON(fiber.Map{"data": k, "start": r.start, "end": r.end, "time_zone": r.loc.String()})
}

// NumberUsageRow is the calls that came in to a phone number.
type NumberUsageRow struct {
	Number      string     `json:"number"`
	Description string     `json:"description"`
	Own         bool       `json:"own"` // one of the tenant's numbers now
	Calls       int64      `json:"calls"`
	Answered    int64      `json:"answered"` // by someone, a menu or voicemail
	Spoke       int64      `json:"spoke"`    // put through to someone
	Talk        int64      `json:"talk_sec"`
	LastCall    *time.Time `json:"last_call"`
}

func (r reportRange) numbers(db *gorm.DB) ([]NumberUsageRow, error) {
	var sums []struct {
		Number                 string
		Calls, Answered, Spoke int64
		Talk                   float64
		LastID                 uint
	}
	if err := r.calls(db).Where("direction = ? AND destination_number <> ''", models.CallDirectionInbound).
		Select("destination_number AS number, COUNT(*) AS calls, COUNT(answer_time) AS answered, COUNT(bridge_time) AS spoke, " +
			talkTime(db) + " AS talk, MAX(id) AS last_id").Group("destination_number").Scan(&sums).Error; err != nil {
		return nil, err
	}
	var own []models.Destination
	if err := db.Select("destination_number", "description").Where("tenant_id = ?", r.tenant).Find(&own).Error; err != nil {
		return nil, err
	}

	// Carriers send a number with or without its + or country code.
	country := models.TenantCountry(db, r.tenant)
	key := func(n string) string { return cmp.Or(country.Number(n), n) }
	rows, lastID := map[string]*NumberUsageRow{}, map[string]uint{}
	for _, d := range own {
		rows[key(d.DestinationNumber)] = &NumberUsageRow{Number: d.DestinationNumber, Description: d.Description, Own: true}
	}
	ids := []uint{}
	for _, s := range sums {
		k := key(s.Number)
		n := rows[k]
		if n == nil {
			n = &NumberUsageRow{Number: s.Number}
			rows[k] = n
		}
		n.Calls, n.Answered, n.Spoke, n.Talk = n.Calls+s.Calls, n.Answered+s.Answered, n.Spoke+s.Spoke, n.Talk+int64(s.Talk+0.5)
		lastID[k] = max(lastID[k], s.LastID)
		ids = append(ids, s.LastID)
	}
	var lasts []models.CallRecord
	if err := db.Select("id", "start_time").Where("id IN ?", ids).Find(&lasts).Error; err != nil {
		return nil, err
	}
	at := map[uint]time.Time{}
	for _, l := range lasts {
		at[l.ID] = l.StartTime
	}
	out := make([]NumberUsageRow, 0, len(rows))
	for k, n := range rows {
		if t, ok := at[lastID[k]]; ok {
			n.LastCall = &t
		}
		out = append(out, *n)
	}
	slices.SortFunc(out, func(a, b NumberUsageRow) int {
		return cmp.Or(cmp.Compare(b.Calls, a.Calls), cmp.Compare(a.Number, b.Number))
	})
	return out, nil
}

// GetNumberUsageReport is the calls in to each of the tenant's numbers,
// busiest first, with the numbers nobody called.
func (h *Handler) GetNumberUsageReport(c *fiber.Ctx) error {
	r := h.reportRange(c)
	rows, err := r.numbers(h.DB)
	if err != nil {
		return h.reportFailed(c, err)
	}
	return c.JSON(fiber.Map{"data": rows, "start": r.start, "end": r.end, "time_zone": r.loc.String()})
}

// ExportReport is a report as CSV: ?type=call-volume (by day), extensions,
// numbers, queues, call-quality or call-results.
func (h *Handler) ExportReport(c *fiber.Ctx) error {
	kind := c.Query("type", "call-volume")
	write := map[string]func(*fiber.Ctx) error{
		"call-volume": h.writeVolumeCSV, "extensions": h.writeExtensionsCSV, "numbers": h.writeNumbersCSV,
		"queues": h.writeQueueCSV, "call-quality": h.writeQualityCSV, "call-results": h.writeResultsCSV,
	}[kind]
	if write == nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Unknown report type"})
	}
	r := h.reportRange(c)
	c.Set("Content-Type", "text/csv; charset=utf-8")
	c.Set("Content-Disposition", fmt.Sprintf("attachment; filename=%s-%s-to-%s.csv", kind, r.start, r.end))
	return write(c)
}

func (h *Handler) writeVolumeCSV(c *fiber.Ctx) error {
	rows, err := h.reportRange(c).volume(h.DB, "day", "")
	if err != nil {
		return err
	}
	w := csv.NewWriter(c)
	w.Write([]string{"Date", "Total Calls", "Answered", "Missed", "Avg Duration"})
	for _, r := range rows {
		w.Write([]string{r.Period, fmt.Sprint(r.TotalCalls), fmt.Sprint(r.Answered), fmt.Sprint(r.Missed), fmt.Sprintf("%.1f", r.AvgDur)})
	}
	w.Flush()
	return w.Error()
}

func (h *Handler) writeExtensionsCSV(c *fiber.Ctx) error {
	rows, err := h.reportRange(c).extensions(h.DB)
	if err != nil {
		return err
	}
	w := csv.NewWriter(c)
	w.Write([]string{"Extension", "Name", "Calls made outside", "Calls made inside", "Calls answered", "Calls missed", "Talk time (s)"})
	for _, r := range rows {
		w.Write([]string{csvCell(r.Extension), csvCell(r.Name), fmt.Sprint(r.Outside), fmt.Sprint(r.Inside),
			fmt.Sprint(r.Answered), fmt.Sprint(r.Missed), fmt.Sprint(r.Talk)})
	}
	w.Flush()
	return w.Error()
}

func (h *Handler) writeNumbersCSV(c *fiber.Ctx) error {
	r := h.reportRange(c)
	rows, err := r.numbers(h.DB)
	if err != nil {
		return err
	}
	w := csv.NewWriter(c)
	w.Write([]string{"Number", "Description", "Calls", "Answered", "Put through to someone", "Talk time (s)", "Last call"})
	for _, n := range rows {
		last := ""
		if n.LastCall != nil {
			last = n.LastCall.In(r.loc).Format("2006-01-02 15:04:05")
		}
		w.Write([]string{csvNumber(n.Number), csvCell(n.Description), fmt.Sprint(n.Calls), fmt.Sprint(n.Answered),
			fmt.Sprint(n.Spoke), fmt.Sprint(n.Talk), last})
	}
	w.Flush()
	return w.Error()
}
