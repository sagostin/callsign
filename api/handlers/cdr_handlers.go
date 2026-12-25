package handlers

import (
	"bytes"
	"callsign/middleware"
	"callsign/models"
	"encoding/csv"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// =====================
// CDR / Call Records
// =====================

// cdrFilters applies the list/export query filters. A date-only end_date
// (YYYY-MM-DD) includes that whole day.
func cdrFilters(query *gorm.DB, c *fiber.Ctx) *gorm.DB {
	if ext := c.Query("extension"); ext != "" {
		query = query.Where("(caller_id_number = ? OR destination_number = ? OR extension = ?)", ext, ext, ext)
	}
	if startDate := c.Query("start_date"); startDate != "" {
		if t, err := time.ParseInLocation("2006-01-02", startDate, time.Local); err == nil {
			query = query.Where("start_time >= ?", t)
		} else {
			query = query.Where("start_time >= ?", startDate)
		}
	}
	if endDate := c.Query("end_date"); endDate != "" {
		if t, err := time.ParseInLocation("2006-01-02", endDate, time.Local); err == nil {
			query = query.Where("start_time < ?", t.AddDate(0, 0, 1))
		} else {
			query = query.Where("start_time <= ?", endDate)
		}
	}
	if direction := c.Query("direction"); direction != "" {
		query = query.Where("direction = ?", direction)
	}
	return query
}

func (h *Handler) ListCDR(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	// Pagination
	page, _ := strconv.Atoi(c.Query("page", "1"))
	limit, _ := strconv.Atoi(c.Query("limit", "50"))
	offset := (page - 1) * limit

	query := cdrFilters(h.DB.Where("tenant_id = ?", tenantID), c)

	var total int64
	query.Session(&gorm.Session{}).Model(&models.CallRecord{}).Count(&total)

	var records []models.CallRecord
	query.Order("start_time DESC").Offset(offset).Limit(limit).Find(&records)

	return c.JSON(fiber.Map{
		"data":  records,
		"total": total,
		"page":  page,
		"limit": limit,
	})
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
	if err := h.DB.Select("id", "uuid", "a_leg_uuid", "start_time").Where("id = ? AND tenant_id = ?", id, tenantID).First(&record).Error; err != nil {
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

	query := cdrFilters(h.DB.Where("tenant_id = ?", tenantID), c)

	var records []models.CallRecord
	query.Order("start_time DESC").Limit(10000).Find(&records)

	c.Set("Content-Type", "text/csv")
	c.Set("Content-Disposition", "attachment; filename=call-records.csv")

	// Write CSV header
	c.WriteString("Date,Direction,Caller ID,Destination,Duration (s),Billable (s),Hangup Cause,Recording\n")

	for _, r := range records {
		line := r.StartTime.Format("2006-01-02 15:04:05") + "," +
			string(r.Direction) + "," +
			r.CallerIDNumber + "," +
			r.DestinationNumber + "," +
			strconv.Itoa(r.Duration) + "," +
			strconv.Itoa(r.BillableSec) + "," +
			r.HangupCause + "," +
			r.RecordingPath + "\n"
		c.WriteString(line)
	}

	return nil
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
		// Map UI categories to action types
		switch category {
		case "security":
			query = query.Where("action IN ?", []string{"login", "logout"})
		case "configuration":
			query = query.Where("action IN ?", []string{"create", "update", "delete", "config", "import", "export"})
		case "user":
			query = query.Where("resource IN ?", []string{"user", "extension"})
		case "telephony":
			query = query.Where("resource IN ?", []string{"call", "gateway", "trunk", "route", "ivr", "queue"})
		}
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
	query.Order("created_at DESC").Offset(offset).Limit(limit).Find(&logs)

	return c.JSON(fiber.Map{
		"data":  logs,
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
