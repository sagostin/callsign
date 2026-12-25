package handlers

import (
	"fmt"
	"net/http"
	"time"

	"callsign/middleware"

	"github.com/gofiber/fiber/v2"
)

// =====================
// Reports & Analytics
// =====================

// reportRange turns the start/end query dates (YYYY-MM-DD, end inclusive)
// into a half-open [from, to) range over start_time. Unparseable dates fall
// back to the last 30 days.
func reportRange(startDate, endDate string) (time.Time, time.Time) {
	now := time.Now()
	from, err := time.ParseInLocation("2006-01-02", startDate, time.Local)
	if err != nil {
		from = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local).AddDate(0, 0, -30)
	}
	to, err := time.ParseInLocation("2006-01-02", endDate, time.Local)
	if err != nil {
		to = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	}
	return from, to.AddDate(0, 0, 1)
}

// GetCallVolumeReport returns call volume statistics grouped by time interval
func (h *Handler) GetCallVolumeReport(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	// Parse query params
	interval := c.Query("interval", "hour") // hour, day, week
	startDate := c.Query("start", time.Now().AddDate(0, 0, -7).Format("2006-01-02"))
	endDate := c.Query("end", time.Now().Format("2006-01-02"))
	from, to := reportRange(startDate, endDate)
	direction := c.Query("direction") // inbound, outbound, or empty for both

	// Build query using CDR data
	var groupBy string
	switch interval {
	case "day":
		groupBy = "DATE(start_time)"
	case "week":
		groupBy = "DATE_TRUNC('week', start_time)"
	default:
		groupBy = "DATE_TRUNC('hour', start_time)"
	}

	type VolumeRow struct {
		Period     time.Time `json:"period"`
		TotalCalls int64     `json:"total_calls"`
		Answered   int64     `json:"answered"`
		Missed     int64     `json:"missed"`
		AvgDur     float64   `json:"avg_duration_seconds"`
	}

	var rows []VolumeRow
	query := h.DB.Table("call_records").
		Select(fmt.Sprintf("%s as period, COUNT(*) as total_calls, "+
			"COALESCE(SUM(CASE WHEN answer_time IS NOT NULL THEN 1 ELSE 0 END), 0) as answered, "+
			"COALESCE(SUM(CASE WHEN answer_time IS NULL THEN 1 ELSE 0 END), 0) as missed, "+
			"COALESCE(AVG(duration), 0) as avg_dur", groupBy)).
		Where("tenant_id = ? AND start_time >= ? AND start_time < ?", tenantID, from, to)

	if direction != "" {
		query = query.Where("direction = ?", direction)
	}

	query.Group(groupBy).Order("period ASC").Find(&rows)

	return c.JSON(fiber.Map{"data": rows, "interval": interval, "start": startDate, "end": endDate})
}

// GetAgentPerformanceReport returns agent-level performance metrics
func (h *Handler) GetAgentPerformanceReport(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	startDate := c.Query("start", time.Now().AddDate(0, 0, -30).Format("2006-01-02"))
	endDate := c.Query("end", time.Now().Format("2006-01-02"))
	from, to := reportRange(startDate, endDate)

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
			tenantID, from, to).
		Group("call_records.extension").
		Order("total_calls DESC").
		Find(&metrics)

	return c.JSON(fiber.Map{"data": metrics, "start": startDate, "end": endDate})
}

// GetQueueStatsReport returns queue-level statistics
func (h *Handler) GetQueueStatsReport(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	type QueueStats struct {
		QueueID      uint    `json:"queue_id"`
		QueueName    string  `json:"queue_name"`
		TotalAgents  int64   `json:"total_agents"`
		ActiveAgents int64   `json:"active_agents"`
		PausedAgents int64   `json:"paused_agents"`
		AvgWaitTime  float64 `json:"avg_wait_time_seconds"`
	}

	var stats []QueueStats
	h.DB.Table("queues").
		Select("queues.id as queue_id, queues.name as queue_name, "+
			"COUNT(queue_agents.id) as total_agents, "+
			"COALESCE(SUM(CASE WHEN queue_agents.status = 'active' THEN 1 ELSE 0 END), 0) as active_agents, "+
			"COALESCE(SUM(CASE WHEN queue_agents.status = 'paused' THEN 1 ELSE 0 END), 0) as paused_agents").
		Joins("LEFT JOIN queue_agents ON queues.id = queue_agents.queue_id").
		Where("queues.tenant_id = ?", tenantID).
		Group("queues.id, queues.name").
		Order("queues.name").
		Find(&stats)

	return c.JSON(fiber.Map{"data": stats})
}

// GetExtensionUsageReport returns per-extension call usage statistics
func (h *Handler) GetExtensionUsageReport(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	startDate := c.Query("start", time.Now().AddDate(0, 0, -30).Format("2006-01-02"))
	endDate := c.Query("end", time.Now().Format("2006-01-02"))
	from, to := reportRange(startDate, endDate)

	// Try ClickHouse first for better performance on large datasets
	if h.CHClient != nil && h.CHClient.IsEnabled() {
		stats, err := h.CHClient.QueryExtensionStats(tenantID, from, to.Add(-time.Second))
		if err == nil {
			return c.JSON(fiber.Map{"data": stats, "source": "clickhouse", "start": startDate, "end": endDate})
		}
		// Fallback to PostgreSQL
	}

	type ExtUsage struct {
		Extension     string  `json:"extension"`
		InboundCalls  int64   `json:"inbound_calls"`
		OutboundCalls int64   `json:"outbound_calls"`
		TotalMinutes  float64 `json:"total_minutes"`
	}

	var usage []ExtUsage
	h.DB.Table("call_records").
		Select("call_records.extension as extension, "+
			"COALESCE(SUM(CASE WHEN call_records.direction = 'inbound' THEN 1 ELSE 0 END), 0) as inbound_calls, "+
			"COALESCE(SUM(CASE WHEN call_records.direction = 'outbound' THEN 1 ELSE 0 END), 0) as outbound_calls, "+
			"COALESCE(SUM(call_records.billable_sec) / 60.0, 0) as total_minutes").
		Where("call_records.tenant_id = ? AND call_records.extension <> '' AND call_records.start_time >= ? AND call_records.start_time < ?",
			tenantID, from, to).
		Group("call_records.extension").
		Order("total_minutes DESC").
		Find(&usage)

	return c.JSON(fiber.Map{"data": usage, "source": "postgresql", "start": startDate, "end": endDate})
}

// GetKPIReport returns key performance indicators
func (h *Handler) GetKPIReport(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	startDate := c.Query("start", time.Now().AddDate(0, 0, -30).Format("2006-01-02"))
	endDate := c.Query("end", time.Now().Format("2006-01-02"))
	from, to := reportRange(startDate, endDate)

	// Try ClickHouse first for better performance on large datasets
	if h.CHClient != nil && h.CHClient.IsEnabled() {
		kpi, err := h.CHClient.QueryKPI(tenantID, from, to.Add(-time.Second))
		if err == nil {
			return c.JSON(fiber.Map{"data": kpi, "source": "clickhouse", "start": startDate, "end": endDate})
		}
		// Fallback to PostgreSQL
	}

	type KPIs struct {
		TotalCalls     int64   `json:"total_calls"`
		AnsweredCalls  int64   `json:"answered_calls"`
		MissedCalls    int64   `json:"missed_calls"`
		ASR            float64 `json:"asr_percent"`
		ACD            float64 `json:"acd_seconds"`
		TotalMinutes   float64 `json:"total_minutes"`
		AvgCallsPerDay float64 `json:"avg_calls_per_day"`
	}

	var kpis KPIs
	h.DB.Table("call_records").
		Select("COUNT(*) as total_calls, "+
			"COALESCE(SUM(CASE WHEN answer_time IS NOT NULL THEN 1 ELSE 0 END), 0) as answered_calls, "+
			"COALESCE(SUM(CASE WHEN answer_time IS NULL THEN 1 ELSE 0 END), 0) as missed_calls, "+
			"CASE WHEN COUNT(*) > 0 THEN (SUM(CASE WHEN answer_time IS NOT NULL THEN 1 ELSE 0 END)::float / COUNT(*)::float) * 100 ELSE 0 END as asr, "+
			"COALESCE(AVG(CASE WHEN billable_sec > 0 THEN billable_sec ELSE NULL END), 0) as acd, "+
			"COALESCE(SUM(billable_sec) / 60.0, 0) as total_minutes").
		Where("tenant_id = ? AND start_time >= ? AND start_time < ?", tenantID, from, to).
		Scan(&kpis)

	// Calculate avg calls per day (end date inclusive)
	days := to.Sub(from).Hours() / 24
	if days > 0 {
		kpis.AvgCallsPerDay = float64(kpis.TotalCalls) / days
	}

	return c.JSON(fiber.Map{"data": kpis, "source": "postgresql", "start": startDate, "end": endDate})
}

// GetNumberUsageReport returns phone number/DID utilization statistics
func (h *Handler) GetNumberUsageReport(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	startDate := c.Query("start", time.Now().AddDate(0, 0, -30).Format("2006-01-02"))
	endDate := c.Query("end", time.Now().Format("2006-01-02"))
	from, to := reportRange(startDate, endDate)

	type NumberUsage struct {
		Number       string  `json:"number"`
		InboundCalls int64   `json:"inbound_calls"`
		TotalMinutes float64 `json:"total_minutes"`
	}

	var usage []NumberUsage
	h.DB.Table("call_records").
		Select("destination_number as number, "+
			"COUNT(*) as inbound_calls, "+
			"COALESCE(SUM(billable_sec) / 60.0, 0) as total_minutes").
		Where("tenant_id = ? AND direction = 'inbound' AND start_time >= ? AND start_time < ?",
			tenantID, from, to).
		Group("destination_number").
		Order("inbound_calls DESC").
		Limit(100).
		Find(&usage)

	return c.JSON(fiber.Map{"data": usage, "start": startDate, "end": endDate})
}

// ExportReport exports report data as CSV
func (h *Handler) ExportReport(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	reportType := c.Query("type", "call-volume")
	startDate := c.Query("start", time.Now().AddDate(0, 0, -30).Format("2006-01-02"))
	endDate := c.Query("end", time.Now().Format("2006-01-02"))
	from, to := reportRange(startDate, endDate)

	c.Set("Content-Type", "text/csv")
	c.Set("Content-Disposition", fmt.Sprintf("attachment; filename=%s-report-%s.csv", reportType, startDate))

	// CSV header + data based on type
	switch reportType {
	case "call-quality":
		return h.writeQualityCSV(c)
	case "call-volume":
		c.WriteString("Date,Total Calls,Answered,Missed,Avg Duration\n")
		type Row struct {
			Period     string
			TotalCalls int64
			Answered   int64
			Missed     int64
			AvgDur     float64
		}
		var rows []Row
		h.DB.Table("call_records").
			Select("DATE(start_time) as period, COUNT(*) as total_calls, "+
				"COALESCE(SUM(CASE WHEN answer_time IS NOT NULL THEN 1 ELSE 0 END), 0) as answered, "+
				"COALESCE(SUM(CASE WHEN answer_time IS NULL THEN 1 ELSE 0 END), 0) as missed, "+
				"COALESCE(AVG(duration), 0) as avg_dur").
			Where("tenant_id = ? AND start_time >= ? AND start_time < ?", tenantID, from, to).
			Group("DATE(start_time)").Order("period ASC").
			Find(&rows)
		for _, r := range rows {
			c.WriteString(fmt.Sprintf("%s,%d,%d,%d,%.1f\n", r.Period, r.TotalCalls, r.Answered, r.Missed, r.AvgDur))
		}
	default:
		h.logWarn("REPORT", "ExportReport: Unknown report type", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Unknown report type"})
	}
	return nil
}
