package handlers

import (
	"net/http"
	"sort"
	"time"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// What AI providers did, by calendar month (UTC): characters spoken, minutes
// transcribed and summaries written.

// aiUsage is a tenant's month. The Own ones are by its own providers, whose
// minutes aren't measured.
type aiUsage struct {
	TenantID       uint    `json:"tenant_id,omitempty"`
	Tenant         string  `json:"tenant,omitempty"` // "" for the system's own recordings and tests
	Month          string  `json:"month"`
	Characters     int64   `json:"characters"`
	CharacterLimit int64   `json:"character_limit,omitempty"` // 0 is none
	OwnCharacters  int64   `json:"own_characters"`
	Minutes        float64 `json:"minutes"`
	Summaries      int64   `json:"summaries"`
	OwnSummaries   int64   `json:"own_summaries"`
}

// usageMonths is how many months there are to look back on.
const usageMonths = 12

// aiUsageBetween is the use of one tenant, or of every one (nil), from a
// month up to another, by tenant and month.
func (h *Handler) aiUsageBetween(tenantID *uint, from, to time.Time) ([]aiUsage, error) {
	type key struct {
		tenant uint
		month  string
	}
	found := map[key]*aiUsage{}
	at := func(tenant uint, month string) *aiUsage {
		k := key{tenant, month}
		if found[k] == nil {
			found[k] = &aiUsage{TenantID: tenant, Month: month}
		}
		return found[k]
	}
	first, after := from.Format("2006-01"), to.Format("2006-01")
	only := func(table string) (string, []interface{}) {
		if tenantID == nil {
			return "", nil
		}
		return " AND " + table + "tenant_id = ?", []interface{}{*tenantID}
	}
	and, arg := only("")

	var spoken []models.SpeechUsage
	if err := h.DB.Where("month >= ? AND month < ?"+and, append([]interface{}{first, after}, arg...)...).Find(&spoken).Error; err != nil {
		return nil, err
	}
	for _, s := range spoken {
		if s.Characters > 0 {
			at(s.TenantID, s.Month).Characters = s.Characters
		}
	}
	var by []models.SpokenByProvider
	if err := h.DB.Where("month >= ? AND month < ?"+and, append([]interface{}{first, after}, arg...)...).Find(&by).Error; err != nil {
		return nil, err
	}
	for _, s := range by {
		if s.Own {
			at(s.TenantID, s.Month).OwnCharacters += s.Characters
		} else if s.TenantID == 0 { // has no limit, so isn't in the other count
			at(0, s.Month).Characters += s.Characters
		}
	}
	// A month at a time: a date's month is asked differently of each database.
	for m := from; m.Before(to); m = m.AddDate(0, 1, 0) {
		var jobs []struct {
			TenantID uint
			Kind     string
			Byok     bool
			Secs     float64
			N        int64
		}
		if err := h.DB.Model(&models.AIJob{}).Where("created_at >= ? AND created_at < ? AND state IN ?"+and,
			append([]interface{}{m, m.AddDate(0, 1, 0), []string{models.AIJobRunning, models.AIJobDone}}, arg...)...).
			Select("tenant_id, kind, byok, COALESCE(SUM(billed_sec), 0) AS secs, COUNT(*) AS n").
			Group("tenant_id, kind, byok").Scan(&jobs).Error; err != nil {
			return nil, err
		}
		for _, j := range jobs {
			u := at(j.TenantID, m.Format("2006-01"))
			switch {
			case j.Kind == models.AIJobTranscribe:
				u.Minutes += j.Secs / 60
			case j.Byok:
				u.OwnSummaries += j.N
			default:
				u.Summaries += j.N
			}
		}
	}
	out := make([]aiUsage, 0, len(found))
	for _, u := range found {
		out = append(out, *u)
	}
	return out, nil
}

func thisMonth() time.Time {
	now := time.Now().UTC()
	return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// GetAIUsage: GET /system/ai-usage?month=2026-12: each tenant's use in a
// month, and what each of the system's voice providers spoke.
func (h *Handler) GetAIUsage(c *fiber.Ctx) error {
	month := thisMonth()
	if q := c.Query("month"); q != "" {
		m, err := time.Parse("2006-01", q)
		if err != nil {
			return badRequest(c, "The month is written like 2026-12")
		}
		month = m
	}
	fail := func(err error) error {
		h.logError("API", "GetAIUsage: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Usage couldn't be loaded"})
	}
	rows, err := h.aiUsageBetween(nil, month, month.AddDate(0, 1, 0))
	if err != nil {
		return fail(err)
	}
	names := map[uint]string{}
	var tenants []models.Tenant
	h.DB.Unscoped().Select("id", "name").Find(&tenants)
	for _, t := range tenants {
		names[t.ID] = t.Name
	}
	for i := range rows {
		if id := rows[i].TenantID; id != 0 {
			rows[i].Tenant = names[id]
			if rows[i].Tenant == "" {
				rows[i].Tenant = "Deleted tenant"
			}
			rows[i].CharacterLimit = models.SpokenLimit(h.DB, id)
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Characters != rows[j].Characters {
			return rows[i].Characters > rows[j].Characters
		}
		return rows[i].Tenant < rows[j].Tenant
	})
	type provider struct {
		ProfileID  uint   `json:"profile_id"`
		Name       string `json:"name"`
		Characters int64  `json:"characters"`
		Times      int64  `json:"times"`
	}
	providers := []provider{}
	if err := h.DB.Model(&models.SpokenByProvider{}).Where("month = ? AND own = ?", month.Format("2006-01"), false).
		Select("profile_id, SUM(characters) AS characters, SUM(times) AS times").Group("profile_id").Order("characters DESC").Scan(&providers).Error; err != nil {
		return fail(err)
	}
	for i := range providers {
		var p models.SpeechProfile
		h.DB.Unscoped().Select("name").Limit(1).Find(&p, providers[i].ProfileID)
		providers[i].Name = p.Name
	}
	return c.JSON(fiber.Map{"data": rows, "providers": providers, "month": month.Format("2006-01"), "months": usageMonths})
}

// GetTenantAIUsage: GET /api/tenant/ai-usage: the tenant's own last months,
// newest first, those it used something in.
func (h *Handler) GetTenantAIUsage(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	if tenantID == 0 {
		return noTenant(c)
	}
	next := thisMonth().AddDate(0, 1, 0)
	rows, err := h.aiUsageBetween(&tenantID, next.AddDate(0, -usageMonths, 0), next)
	if err != nil {
		h.logError("API", "GetTenantAIUsage: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Usage couldn't be loaded"})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Month > rows[j].Month })
	return c.JSON(fiber.Map{"data": rows, "character_limit": models.SpokenLimit(h.DB, tenantID)})
}
