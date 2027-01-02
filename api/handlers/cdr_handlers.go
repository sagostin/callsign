package handlers

import (
	"bytes"
	"callsign/middleware"
	"callsign/models"
	"callsign/services/messaging"
	"encoding/csv"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// =====================
// CDR / Call Records
// =====================

// likeEscaper makes typed text literal in LIKE … ESCAPE '!'.
var likeEscaper = strings.NewReplacer(`!`, `!!`, `%`, `!%`, `_`, `!_`)

// cdrFilters applies the list/export query filters. A date-only end_date
// (YYYY-MM-DD) includes that whole day, and days are the tenant's (loc).
func cdrFilters(query *gorm.DB, c *fiber.Ctx, loc *time.Location) *gorm.DB {
	if ext := c.Query("extension"); ext != "" {
		query = query.Where("(caller_id_number = ? OR destination_number = ? OR extension = ? OR answered_by = ?)", ext, ext, ext, ext)
	}
	if startDate := c.Query("start_date"); startDate != "" {
		if t, err := time.ParseInLocation("2006-01-02", startDate, loc); err == nil {
			query = query.Where("start_time >= ?", t)
		} else {
			query = query.Where("start_time >= ?", startDate)
		}
	}
	if endDate := c.Query("end_date"); endDate != "" {
		if t, err := time.ParseInLocation("2006-01-02", endDate, loc); err == nil {
			query = query.Where("start_time < ?", t.AddDate(0, 0, 1))
		} else {
			query = query.Where("start_time <= ?", endDate)
		}
	}
	if direction := c.Query("direction"); direction != "" {
		query = query.Where("direction = ?", direction)
	}
	// One of the tenant's numbers, called or calling, however it was sent.
	if number := strings.TrimSpace(c.Query("number")); number != "" {
		forms := messaging.NumberCandidates(number)
		query = query.Where("(destination_number IN ? OR dialed_number IN ? OR caller_id_number IN ?)", forms, forms, forms)
	}
	if status := c.Query("status"); status != "" {
		query = query.Where(callStatus+" = ?", status)
	}
	if q := strings.ToLower(strings.TrimSpace(c.Query("search"))); q != "" {
		like := "%" + likeEscaper.Replace(q) + "%"
		query = query.Where("(LOWER(caller_id_name) LIKE ? ESCAPE '!' OR caller_id_number LIKE ? ESCAPE '!' OR destination_number LIKE ? ESCAPE '!' OR extension LIKE ? ESCAPE '!' OR uuid IN (SELECT call_uuid FROM call_notes WHERE call_notes.tenant_id = call_records.tenant_id AND LOWER(call_notes.note) LIKE ? ESCAPE '!'))",
			like, like, like, like, like)
	}
	if result := c.Query("result"); result != "" {
		query = query.Where("uuid IN (SELECT call_uuid FROM call_notes WHERE call_notes.tenant_id = call_records.tenant_id AND call_notes.result = ?)", result)
	}
	return query
}

// callStatus is how a call went, in a word, worked out in one place so the
// list, its totals and its filter agree.
const callStatus = `CASE
	WHEN voicemail THEN 'Voicemail'
	WHEN answer_time IS NOT NULL THEN 'Answered'
	WHEN hangup_cause = 'NO_ANSWER' THEN 'No Answer'
	WHEN hangup_cause = 'USER_BUSY' THEN 'Busy'
	WHEN hangup_cause IN ('ORIGINATOR_CANCEL', 'MANAGER_REQUEST') THEN 'Cancelled'
	WHEN hangup_cause IN ('NORMAL_CLEARING', 'NO_USER_RESPONSE', 'LOSE_RACE', 'ALLOTTED_TIMEOUT', '') THEN 'Missed'
	ELSE 'Failed' END`

// cdrSorts are the columns the list can be sorted by.
var cdrSorts = map[string]string{
	"time": "start_time", "direction": "direction", "extension": "extension", "caller_name": "caller_id_name",
	"caller_number": "caller_id_number", "duration": "billable_sec", "status": callStatus,
}

type cdrRow struct {
	models.CallRecord
	Status string `json:"status"`
	// RecordingID is the call's recording, if it's still there.
	RecordingID uint `json:"recording_id,omitempty" gorm:"-"`
	// ContactName is the shared contact outside the company it was with.
	ContactName string `json:"contact_name,omitempty" gorm:"-"`
	// Note is what people wrote about it.
	Note *models.CallNote `json:"note,omitempty" gorm:"-"`
	// Survey is what the caller answered after a queue's call.
	Survey []models.SurveyAnswer `json:"survey,omitempty" gorm:"-"`
}

func (h *Handler) ListCDR(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	// Pagination
	page, limit := c.QueryInt("page", 1), c.QueryInt("limit", 50)
	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > 500 {
		limit = 50
	}

	query := cdrFilters(h.DB.Model(&models.CallRecord{}).Where("tenant_id = ?", tenantID), c, models.TenantLocation(h.DB, tenantID)).Session(&gorm.Session{})
	failed := func(err error) error {
		h.logError("CDR", "ListCDR: failed", h.reqFields(c, map[string]interface{}{"error": err.Error()}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to read the call records"})
	}

	var counts []struct {
		Status string
		N      int64
	}
	if err := query.Select(callStatus + " AS status, COUNT(*) AS n").Group("status").Scan(&counts).Error; err != nil {
		return failed(err)
	}
	var total int64
	statuses := map[string]int64{}
	for _, x := range counts {
		statuses[x.Status] = x.N
		total += x.N
	}

	order := "start_time DESC"
	if col := cdrSorts[c.Query("sort")]; col != "" {
		dir := "ASC"
		if c.Query("order") == "desc" {
			dir = "DESC"
		}
		order = col + " " + dir + ", start_time DESC"
	}
	rows := []cdrRow{}
	if err := query.Select("*, " + callStatus + " AS status").Order(order + ", id DESC").Offset((page - 1) * limit).Limit(limit).Scan(&rows).Error; err != nil {
		return failed(err)
	}
	h.addRecordings(tenantID, rows)
	calls := make([]models.CallRecord, len(rows))
	for i := range rows {
		calls[i] = rows[i].CallRecord
	}
	notes, err := models.CallNotesOf(h.DB, tenantID, calls)
	if err != nil {
		return failed(err)
	}
	for i := range rows {
		if n, ok := notes[rows[i].UUID]; ok {
			rows[i].Note = &n
		}
	}
	ids := make([]string, len(rows))
	for i := range rows {
		ids[i] = rows[i].UUID.String()
	}
	surveys, err := models.SurveysOf(h.DB, tenantID, ids)
	if err != nil {
		return failed(err)
	}
	for i := range rows {
		rows[i].Survey = surveys[ids[i]]
	}
	if nameOf, err := models.ContactNames(h.DB, tenantID, nil); err != nil {
		h.logError("CDR", "ListCDR: contacts: "+err.Error(), h.reqFields(c, nil))
	} else {
		for i := range rows {
			rows[i].ContactName = nameOf(rows[i].OutsideNumber())
		}
	}

	return c.JSON(fiber.Map{
		"data":     rows,
		"total":    total,
		"statuses": statuses,
		"page":     page,
		"limit":    limit,
	})
}

// addRecordings finds the recordings of the calls listed.
func (h *Handler) addRecordings(tenantID uint, rows []cdrRow) {
	at := map[string]int{}
	var uuids []string
	for i, r := range rows {
		if r.Recorded || r.RecordingPath != "" {
			at[r.UUID.String()] = i
			uuids = append(uuids, r.UUID.String())
		}
	}
	if len(uuids) == 0 {
		return
	}
	var recs []models.CallRecording
	h.DB.Select("id", "call_uuid").Where("tenant_id = ? AND call_uuid IN ? AND in_progress = ?", tenantID, uuids, false).Order("id DESC").Find(&recs)
	for _, r := range recs {
		if i, ok := at[r.CallUUID]; ok {
			rows[i].RecordingID = r.ID
		}
	}
}

func (h *Handler) GetCDR(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, err := strconv.ParseUint(c.Params("id"), 10, 64)
	if err != nil {
		h.logWarn("CDR", "GetCDR: Invalid ID", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid ID"})
	}

	var record models.CallRecord
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&record).Error; err != nil {
		h.logWarn("CDR", "GetCDR: Call record not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Call record not found"})
	}

	return c.JSON(record)
}

// GetCDRJourney lists a call's steps: where it went and what happened
// there (models.CallEvent), for the call records page's journey view.
func (h *Handler) GetCDRJourney(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, err := strconv.ParseUint(c.Params("id"), 10, 64)
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid ID"})
	}
	var record models.CallRecord
	if err := h.DB.Select("id", "uuid", "aleg_uuid", "start_time").Where("id = ? AND tenant_id = ?", id, tenantID).First(&record).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Call record not found"})
	}
	return c.JSON(fiber.Map{
		"start":      record.StartTime,
		"steps":      models.CallJourney(h.DB, tenantID, record.UUID.String()),
		"transcript": h.liveTranscriptOf(tenantID, record.AlegUUID, record.UUID.String()),
	})
}

// liveTranscriptOut is a call's live transcript, for the call records page.
type liveTranscriptOut struct {
	Status string           `json:"status"`
	Lines  []transcriptLine `json:"lines"`
}

// liveTranscriptOf is the live transcript of a call (by either of its leg
// uuids), or nil.
func (h *Handler) liveTranscriptOf(tenantID uint, uuids ...string) *liveTranscriptOut {
	for _, u := range uuids {
		t, ok := models.LiveTranscriptFor(h.DB, tenantID, u)
		if !ok {
			continue
		}
		out := &liveTranscriptOut{Status: string(t.Status), Lines: []transcriptLine{}}
		var segs []models.TranscriptionSegment
		h.DB.Where("transcription_id = ?", t.ID).Order("start_ms, id").Find(&segs)
		for _, s := range segs {
			start, end := float64(s.StartMs)/1000, float64(s.EndMs)/1000
			out.Lines = append(out.Lines, transcriptLine{Speaker: s.Speaker, Time: clock(start), Start: start, End: end, Text: s.Text})
		}
		return out
	}
	return nil
}

func (h *Handler) ExportCDR(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	loc := models.TenantLocation(h.DB, tenantID)
	query := cdrFilters(h.DB.Where("tenant_id = ?", tenantID), c, loc)

	var records []models.CallRecord
	query.Order("start_time DESC").Limit(10000).Find(&records)

	notes, surveys := map[uuid.UUID]models.CallNote{}, map[string][]models.SurveyAnswer{}
	for part := range slices.Chunk(records, 1000) {
		some, err := models.CallNotesOf(h.DB, tenantID, part)
		if err != nil {
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to read the calls' notes"})
		}
		maps.Copy(notes, some)
		ids := make([]string, len(part))
		for i := range part {
			ids[i] = part[i].UUID.String()
		}
		answers, err := models.SurveysOf(h.DB, tenantID, ids)
		if err != nil {
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to read the calls' surveys"})
		}
		maps.Copy(surveys, answers)
	}

	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"Date", "Direction", "Caller ID", "Destination", "Duration (s)", "Billable (s)", "Hangup Cause", "Recording", "Result", "Note", "Survey"})
	for _, r := range records {
		var survey []string
		for _, a := range surveys[r.UUID.String()] {
			survey = append(survey, fmt.Sprintf("%s: %d", a.Question, a.Score))
		}
		_ = w.Write([]string{
			r.StartTime.In(loc).Format("2006-01-02 15:04:05"), string(r.Direction), csvNumber(r.CallerIDNumber), csvNumber(r.DestinationNumber),
			strconv.Itoa(r.Duration), strconv.Itoa(r.BillableSec), r.HangupCause, csvCell(r.RecordingPath),
			csvCell(notes[r.UUID].Result), csvCell(notes[r.UUID].Note), csvCell(strings.Join(survey, ", ")),
		})
	}
	w.Flush()

	c.Set("Content-Type", "text/csv; charset=utf-8")
	c.Set("Content-Disposition", "attachment; filename=call-records.csv")
	return c.Send(buf.Bytes())
}

// csvNumber is csvCell, leaving +1… as it is: a spreadsheet can only read
// that as a number.
func csvNumber(v string) string {
	if len(v) > 1 && v[0] == '+' && strings.Trim(v[1:], "0123456789") == "" {
		return v
	}
	return csvCell(v)
}

// =====================
// Audit Logs
// =====================

// auditSeverityFilter turns a severity filter ("critical", "warning",
// "info", or a comma-separated list such as "warning,critical") into one
// WHERE clause matching any of them. Audit rows carry no severity column:
// a failed action is critical, a successful delete or config change is a
// warning, anything else that succeeded is info. Unknown names are ignored.
func auditSeverityFilter(severity string) (string, []interface{}) {
	var conds []string
	var args []interface{}
	seen := map[string]bool{}
	for _, s := range strings.Split(severity, ",") {
		s = strings.ToLower(strings.TrimSpace(s))
		if seen[s] {
			continue
		}
		seen[s] = true
		switch s {
		case "critical":
			conds = append(conds, "success = false")
		case "warning":
			conds = append(conds, "(success = true AND action IN ?)")
			args = append(args, []string{"delete", "config"})
		case "info":
			conds = append(conds, "(success = true AND action NOT IN ?)")
			args = append(args, []string{"delete", "config"})
		}
	}
	if len(conds) == 0 {
		return "", nil
	}
	return "(" + strings.Join(conds, " OR ") + ")", args
}

// auditResources are the resources, with or without "system/" in front, that
// put an entry in a category. A sign-in is "security" whatever it is about, and
// everything else is "configuration".
var auditResources = map[string][]string{
	"user": {"user", "extension"},
	"telephony": {"account-code", "bridge", "call", "conference", "dial", "emergency-route", "feature-code", "gateway",
		"inbound-route", "ivr", "number", "outbound-route", "paging", "queue", "ring-group", "rout", "speed-dial", "time-condition", "trunk"},
}

var auditSignIns = []string{"login", "logout"}

// auditCategory is the category an entry is listed under.
func auditCategory(l *models.AuditLog) string {
	if slices.Contains(auditSignIns, string(l.Action)) {
		return "security"
	}
	resource := strings.TrimPrefix(l.Resource, "system/")
	for _, category := range []string{"user", "telephony"} {
		for _, prefix := range auditResources[category] {
			if strings.HasPrefix(resource, prefix) {
				return category
			}
		}
	}
	return "configuration"
}

// auditCategoryFilter is auditCategory as a WHERE clause. An unknown category
// is ignored.
func auditCategoryFilter(category string) (string, []interface{}) {
	about := func(category string) (string, []interface{}) {
		var conds []string
		var args []interface{}
		for _, prefix := range auditResources[category] {
			conds = append(conds, "COALESCE(resource, '') LIKE ?", "COALESCE(resource, '') LIKE ?")
			args = append(args, prefix+"%", "system/"+prefix+"%")
		}
		return "(" + strings.Join(conds, " OR ") + ")", args
	}
	switch category {
	case "security":
		return "action IN ?", []interface{}{auditSignIns}
	case "user", "telephony":
		cond, args := about(category)
		return "action NOT IN ? AND " + cond, append([]interface{}{auditSignIns}, args...)
	case "configuration":
		user, args := about("user")
		telephony, more := about("telephony")
		return "action NOT IN ? AND NOT " + user + " AND NOT " + telephony, append(append([]interface{}{auditSignIns}, args...), more...)
	}
	return "", nil
}

// auditSearch finds one lower-case word of a search. The page says "Deleted"
// and "trunks" for what is stored as "delete" and "gateways".
func auditSearch(word string) (string, []interface{}) {
	words := []string{word}
	if strings.Contains(word, "trunk") {
		words = append(words, strings.ReplaceAll(word, "trunk", "gateway"))
	}
	if stored, ok := map[string]string{"created": "create", "updated": "update", "deleted": "delete", "imported": "import", "exported": "export", "logged": "log"}[word]; ok {
		words = append(words, stored)
	}
	var conds []string
	var args []interface{}
	for _, w := range words {
		like := "%" + likeEscaper.Replace(w) + "%"
		for _, column := range []string{"username", "action", "resource", "resource_id", "ip_address"} {
			conds = append(conds, "LOWER(COALESCE("+column+", '')) LIKE ? ESCAPE '!'")
			args = append(args, like)
		}
	}
	return "(" + strings.Join(conds, " OR ") + ")", args
}

// auditQuery is the audit log query with the page's filters applied.
// System admins with no tenant see every tenant's entries.
func (h *Handler) auditQuery(c *fiber.Ctx) *gorm.DB {
	tenantID := middleware.GetTenantID(c)
	query := h.DB.Model(&models.AuditLog{})
	if tenantID > 0 {
		query = query.Where("tenant_id = ?", tenantID)
	}
	if action := c.Query("action"); action != "" {
		query = query.Where("action = ?", action)
	}
	if userID := c.Query("user_id"); userID != "" {
		query = query.Where("user_id = ?", userID)
	}
	if category := c.Query("category"); category != "" {
		if cond, args := auditCategoryFilter(category); cond != "" {
			query = query.Where(cond, args...)
		}
	}
	if since, err := time.Parse(time.RFC3339, c.Query("since")); err == nil {
		query = query.Where("created_at >= ?", since)
	}
	for _, word := range strings.Fields(strings.ToLower(c.Query("q"))) {
		cond, args := auditSearch(word)
		query = query.Where(cond, args...)
	}
	if severity := c.Query("severity"); severity != "" {
		if cond, args := auditSeverityFilter(severity); cond != "" {
			query = query.Where(cond, args...)
		}
	}
	return query
}

func (h *Handler) ListAuditLogs(c *fiber.Ctx) error {
	page, _ := strconv.Atoi(c.Query("page", "1"))
	limit, _ := strconv.Atoi(c.Query("limit", "50"))
	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > 500 {
		limit = 50
	}
	offset := (page - 1) * limit

	query := h.auditQuery(c)
	var total int64
	query.Count(&total)

	var logs []models.AuditLog
	query.Order("created_at DESC, id DESC").Offset(offset).Limit(limit).Find(&logs)

	type entry struct {
		models.AuditLog
		Category string `json:"category"`
	}
	entries := make([]entry, len(logs))
	for i := range logs {
		entries[i] = entry{logs[i], auditCategory(&logs[i])}
	}

	return c.JSON(fiber.Map{
		"data":  entries,
		"total": total,
		"page":  page,
		"limit": limit,
	})
}

// auditExportLimit caps one export; narrow the filters for more.
const auditExportLimit = 50000

// ExportAuditLogs downloads the filtered audit log as CSV, newest first.
func (h *Handler) ExportAuditLogs(c *fiber.Ctx) error {
	var logs []models.AuditLog
	if err := h.auditQuery(c).Order("created_at DESC").Limit(auditExportLimit).Find(&logs).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to read the audit log"})
	}

	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"Time (UTC)", "Tenant", "User", "Role", "IP address", "Action", "Resource", "Resource ID", "Result", "Error", "Old value", "New value"})
	for _, l := range logs {
		result := "ok"
		if !l.Success {
			result = "failed"
		}
		_ = w.Write([]string{
			l.CreatedAt.UTC().Format("2006-01-02 15:04:05"),
			strconv.FormatUint(uint64(l.TenantID), 10),
			csvCell(l.Username), csvCell(l.UserRole), csvCell(l.IPAddress),
			csvCell(string(l.Action)), csvCell(l.Resource), csvCell(l.ResourceID),
			result, csvCell(l.Error),
			csvCell(string(l.OldValue)), csvCell(string(l.NewValue)),
		})
	}
	w.Flush()

	c.Set("Content-Type", "text/csv; charset=utf-8")
	c.Set("Content-Disposition", "attachment; filename=audit-log.csv")
	return c.Send(buf.Bytes())
}

// csvCell keeps a spreadsheet from running a value as a formula.
func csvCell(v string) string {
	if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) {
		return "'" + v
	}
	return v
}
