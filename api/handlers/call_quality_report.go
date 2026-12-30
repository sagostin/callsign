package handlers

import (
	"encoding/csv"
	"fmt"
	"math"
	"time"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// Call quality reports, from what FreeSWITCH measured on each call's first
// leg: the audio it received (from the phone on a call out, from the
// carrier on a call in). The far side's quality isn't posted.
//
// Calls are rated by MOS: good from 4.0, fair from 3.6, poor below. Calls
// with no MOS (not answered, or no audio) aren't counted.

const (
	mosGood = 4.0
	mosFair = 3.6
)

// qualityGroups are the ways a report can be grouped: the column, and its
// label in a CSV.
var qualityGroups = map[string]struct{ col, label string }{
	"day":       {"DATE(start_time)", "Date"},
	"extension": {"extension", "Extension"},
	"gateway":   {"gateway_name", "Carrier"},
	"codec":     {"codec", "Codec"},
	"remote_ip": {"remote_media_ip", "Audio from"},
}

// QualityRow is a group's quality.
type QualityRow struct {
	Key       string  `json:"key"`
	Calls     int64   `json:"calls"`
	AvgMOS    float64 `json:"avg_mos"`
	MinMOS    float64 `json:"min_mos"`
	Poor      int64   `json:"poor"`
	PoorPct   float64 `json:"poor_pct"`
	LossPct   float64 `json:"loss_pct"` // of the packets that should have arrived
	AvgPDDMs  float64 `json:"avg_pdd_ms"`
	PacketsIn int64   `json:"-"`
	Lost      int64   `json:"-"`
}

const qualitySelect = "COUNT(*) AS calls, AVG(mos) AS avg_mos, MIN(mos) AS min_mos, " +
	"SUM(CASE WHEN mos < 3.6 THEN 1 ELSE 0 END) AS poor, " +
	"COALESCE(SUM(packets_in), 0) AS packets_in, COALESCE(SUM(packets_lost), 0) AS lost, " +
	"COALESCE(AVG(CASE WHEN pdd_ms > 0 THEN pdd_ms END), 0) AS avg_pdd_ms"

func (r *QualityRow) finish() {
	if r.Calls > 0 {
		r.PoorPct = round(float64(r.Poor)*100/float64(r.Calls), 1)
	}
	if total := r.PacketsIn + r.Lost; total > 0 {
		r.LossPct = round(float64(r.Lost)*100/float64(total), 2)
	}
	r.AvgMOS, r.MinMOS, r.AvgPDDMs = round(r.AvgMOS, 2), round(r.MinMOS, 2), math.Round(r.AvgPDDMs)
	if r.Key == "" {
		r.Key = "(none)"
	}
}

func round(v float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(v*p) / p
}

// qualityScope is the tenant's measured calls in the range, optionally in
// one direction.
func (h *Handler) qualityScope(c *fiber.Ctx) (*gorm.DB, string, string) {
	start := c.Query("start", time.Now().AddDate(0, 0, -30).Format("2006-01-02"))
	end := c.Query("end", time.Now().Format("2006-01-02"))
	from, to := reportRange(start, end)
	q := h.DB.Model(&models.CallRecord{}).
		Where("tenant_id = ? AND start_time >= ? AND start_time < ? AND mos > 0", middleware.GetTenantID(c), from, to)
	switch d := c.Query("direction"); d {
	case string(models.CallDirectionInbound), string(models.CallDirectionOutbound), string(models.CallDirectionLocal):
		q = q.Where("direction = ?", d)
	}
	return q, start, end
}

// qualityRows groups the tenant's measured calls.
func (h *Handler) qualityRows(c *fiber.Ctx, by string) ([]QualityRow, error) {
	g := qualityGroups[by]
	q, _, _ := h.qualityScope(c)
	// Days in order; anything else worst first.
	order := "avg_mos ASC, calls DESC"
	if by == "day" {
		order = "key ASC"
	}
	var rows []QualityRow
	err := q.Select(g.col + " AS key, " + qualitySelect).Group(g.col).Order(order).Limit(400).Scan(&rows).Error
	for i := range rows {
		rows[i].finish()
		if by == "day" && len(rows[i].Key) > 10 {
			rows[i].Key = rows[i].Key[:10] // Postgres gives a time
		}
	}
	return rows, err
}

// GetCallQualityReport is call quality over a range: the totals, how many
// calls were good, fair and poor, the groups, and the worst calls.
func (h *Handler) GetCallQualityReport(c *fiber.Ctx) error {
	by := c.Query("by", "day")
	if _, ok := qualityGroups[by]; !ok {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Group by day, extension, gateway, codec or remote_ip"})
	}
	q, start, end := h.qualityScope(c)

	var total QualityRow
	q.Session(&gorm.Session{}).Select(qualitySelect).Scan(&total)
	total.finish()
	total.Key = ""

	var dist struct {
		Good, Fair, Poor int64
	}
	q.Session(&gorm.Session{}).Select(fmt.Sprintf("SUM(CASE WHEN mos >= %v THEN 1 ELSE 0 END) AS good, "+
		"SUM(CASE WHEN mos >= %v AND mos < %v THEN 1 ELSE 0 END) AS fair, "+
		"SUM(CASE WHEN mos < %v THEN 1 ELSE 0 END) AS poor", mosGood, mosFair, mosGood, mosFair)).Scan(&dist)

	rows, err := h.qualityRows(c, by)
	if err != nil {
		h.logError("REPORTS", "Call quality report: "+err.Error(), h.reqFields(c, nil))
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't build the report"})
	}

	type worstCall struct {
		ID                uint      `json:"id"`
		UUID              string    `json:"uuid"`
		StartTime         time.Time `json:"start_time"`
		Direction         string    `json:"direction"`
		CallerIDNumber    string    `json:"caller_id_number"`
		DestinationNumber string    `json:"destination_number"`
		Extension         string    `json:"extension"`
		GatewayName       string    `json:"gateway_name"`
		Codec             string    `json:"codec"`
		RemoteMediaIP     string    `json:"remote_media_ip"`
		MOS               float64   `json:"mos"`
		PacketsIn         int       `json:"-"`
		PacketsLost       int       `json:"-"`
		LossPct           float64   `json:"loss_pct"`
		BillableSec       int       `json:"billable_sec"`
	}
	var worst []worstCall
	q.Session(&gorm.Session{}).Select("id, uuid, start_time, direction, caller_id_number, destination_number, extension, "+
		"gateway_name, codec, remote_media_ip, mos, packets_in, packets_lost, billable_sec").
		Where("mos < ?", mosFair).Order("mos ASC, start_time DESC").Limit(20).Scan(&worst)
	for i := range worst {
		if t := worst[i].PacketsIn + worst[i].PacketsLost; t > 0 {
			worst[i].LossPct = round(float64(worst[i].PacketsLost)*100/float64(t), 2)
		}
	}
	if worst == nil {
		worst = []worstCall{}
	}
	if rows == nil {
		rows = []QualityRow{}
	}

	return c.JSON(fiber.Map{"data": fiber.Map{
		"summary":      total,
		"distribution": fiber.Map{"good": dist.Good, "fair": dist.Fair, "poor": dist.Poor},
		"by":           by,
		"rows":         rows,
		"worst":        worst,
		"thresholds":   fiber.Map{"good": mosGood, "fair": mosFair},
	}, "start": start, "end": end})
}

// writeQualityCSV is the call-quality CSV export.
func (h *Handler) writeQualityCSV(c *fiber.Ctx) error {
	by := c.Query("by", "day")
	g, ok := qualityGroups[by]
	if !ok {
		by, g = "day", qualityGroups["day"]
	}
	rows, err := h.qualityRows(c, by)
	if err != nil {
		return err
	}
	w := csv.NewWriter(c)
	w.Write([]string{g.label, "Calls", "Average MOS", "Worst MOS", "Poor calls", "Poor %", "Packet loss %", "Average post-dial delay (ms)"})
	for _, r := range rows {
		w.Write([]string{csvCell(r.Key), fmt.Sprint(r.Calls), fmt.Sprintf("%.2f", r.AvgMOS), fmt.Sprintf("%.2f", r.MinMOS),
			fmt.Sprint(r.Poor), fmt.Sprintf("%.1f", r.PoorPct), fmt.Sprintf("%.2f", r.LossPct), fmt.Sprintf("%.0f", r.AvgPDDMs)})
	}
	w.Flush()
	return w.Error()
}
