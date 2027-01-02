package handlers

import (
	"net/http"
	"strconv"
	"time"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// Call limits: a tenant's own, and the provider's for its tenants. They are
// looked up for each call, so changes need no cache flush.

const (
	// hitDays is how long a limit that was reached stays listed.
	hitDays = 30
	hitMax  = 100
)

type callLimitInput struct {
	Who     *string `json:"who"`
	Kind    *string `json:"kind"`
	Period  *string `json:"period"`
	Calls   *int    `json:"calls"`
	Minutes *int    `json:"minutes"`
	Action  *string `json:"action"`
	Enabled *bool   `json:"enabled"`
}

func (in *callLimitInput) apply(l *models.LimitRule) {
	for _, f := range []struct{ in, out *string }{{in.Who, &l.Who}, {in.Kind, &l.Kind}, {in.Period, &l.Period}, {in.Action, &l.Action}} {
		if f.in != nil {
			*f.out = *f.in
		}
	}
	for _, f := range []struct{ in, out *int }{{in.Calls, &l.Calls}, {in.Minutes, &l.Minutes}} {
		if f.in != nil {
			*f.out = *f.in
		}
	}
	if in.Enabled != nil {
		l.Enabled = *in.Enabled
	}
}

type limitHitView struct {
	models.CallLimitHit
	Tenant string `json:"tenant,omitempty"`
	Text   string `json:"text"`
	Limit  string `json:"limit"`
	// Stopping is whether it has calls refused at this moment: it stops
	// calls, and its time isn't over.
	Stopping bool `json:"stopping"`
}

func (h *Handler) limitHits(q *gorm.DB, names bool) ([]limitHitView, error) {
	var hits []models.CallLimitHit
	now := time.Now()
	if err := q.Where("at > ?", now.AddDate(0, 0, -hitDays)).Order("at DESC, id DESC").Limit(hitMax).Find(&hits).Error; err != nil {
		return nil, err
	}
	out := make([]limitHitView, len(hits))
	tenants := map[uint]string{}
	for i, x := range hits {
		rule := x.Rule()
		out[i] = limitHitView{CallLimitHit: x, Text: x.Text(h.DB), Limit: rule.Text(),
			Stopping: x.ClearedAt == nil && x.Action == models.LimitStop && x.At.After(now.Add(-rule.Window()))}
		if names {
			if _, ok := tenants[x.TenantID]; !ok {
				var t models.Tenant
				h.DB.Select("name").Limit(1).Find(&t, x.TenantID)
				tenants[x.TenantID] = t.Name
			}
			out[i].Tenant = tenants[x.TenantID]
		}
	}
	return out, nil
}

func (h *Handler) limitsFailed(c *fiber.Ctx, err error) error {
	h.logError("ROUTING", "Call limits: "+err.Error(), h.reqFields(c, nil))
	return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Something went wrong with the call limits. Try again."})
}

// ListCallLimits is the tenant's limits, the provider's that apply to it,
// what was reached lately and the countries it may call.
func (h *Handler) ListCallLimits(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	own := []models.CallLimit{}
	if err := h.DB.Where("tenant_id = ?", tenantID).Order("id").Find(&own).Error; err != nil {
		return h.limitsFailed(c, err)
	}
	provider, err := models.ProviderLimitsOn(h.DB, tenantID)
	if err != nil {
		return h.limitsFailed(c, err)
	}
	rules := make([]models.LimitRule, len(provider))
	for i, l := range provider {
		rules[i] = l.LimitRule
	}
	hits, err := h.limitHits(h.DB.Where("tenant_id = ?", tenantID), false)
	if err != nil {
		return h.limitsFailed(c, err)
	}
	var t models.Tenant
	if err := h.DB.Select("id", "call_countries").First(&t, tenantID).Error; err != nil {
		return h.limitsFailed(c, err)
	}
	if t.CallCountries == nil {
		t.CallCountries = []string{}
	}
	return c.JSON(fiber.Map{"data": own, "provider": rules, "hits": hits, "countries": t.CallCountries,
		"call_classes": models.CallClassChoices(h.DB, tenantID)})
}

// checkLimit is Validate, and that it limits something. A provider's may
// limit nothing: it lifts a wider one.
func checkLimit(l *models.LimitRule, provider bool) string {
	if err := l.Validate(); err != nil {
		return err.Error()
	}
	if !provider && l.Calls == 0 && l.Minutes == 0 {
		return "Enter a number of calls, minutes, or both"
	}
	return ""
}

// SaveCallLimit creates a limit (POST), or changes the given fields of one
// (PUT /:id).
func (h *Handler) SaveCallLimit(c *fiber.Ctx) error {
	var in callLimitInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	limit := models.CallLimit{TenantID: middleware.GetTenantID(c), LimitRule: models.LimitRule{Enabled: true}}
	status := http.StatusCreated
	if c.Params("id") != "" {
		if !h.byID(c, h.DB.Where("tenant_id = ?", limit.TenantID), &limit) {
			return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Call limit not found"})
		}
		status = http.StatusOK
	}
	in.apply(&limit.LimitRule)
	if problem := checkLimit(&limit.LimitRule, false); problem != "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": problem})
	}
	var n int64
	if err := h.DB.Model(&models.CallLimit{}).Where("tenant_id = ? AND id <> ? AND who = ? AND kind = ? AND period = ? AND action = ?",
		limit.TenantID, limit.ID, limit.Who, limit.Kind, limit.Period, limit.Action).Count(&n).Error; err != nil {
		return h.limitsFailed(c, err)
	}
	if n > 0 {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "You already have a limit like this. Edit that one."})
	}
	if err := h.DB.Save(&limit).Error; err != nil {
		return h.limitsFailed(c, err)
	}
	return c.Status(status).JSON(fiber.Map{"data": limit})
}

// byID loads the row of the path's id.
func (h *Handler) byID(c *fiber.Ctx, q *gorm.DB, row any) bool {
	id, err := strconv.ParseUint(c.Params("id"), 10, 32)
	return err == nil && q.Where("id = ?", id).First(row).Error == nil
}

func (h *Handler) DeleteCallLimit(c *fiber.Ctx) error {
	var limit models.CallLimit
	if !h.byID(c, h.DB.Where("tenant_id = ?", middleware.GetTenantID(c)), &limit) {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Call limit not found"})
	}
	if err := h.DB.Delete(&limit).Error; err != nil {
		return h.limitsFailed(c, err)
	}
	return c.JSON(fiber.Map{"message": "Call limit deleted"})
}

// SetCallCountries sets where outside its own country the tenant may call.
func (h *Handler) SetCallCountries(c *fiber.Ctx) error {
	var in struct {
		Countries []string `json:"countries"`
	}
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	list, err := models.CleanCallCountries(in.Countries)
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	t := models.Tenant{CallCountries: list}
	if err := h.DB.Model(&models.Tenant{}).Where("id = ?", middleware.GetTenantID(c)).Select("CallCountries").Updates(&t).Error; err != nil {
		return h.limitsFailed(c, err)
	}
	return c.JSON(fiber.Map{"data": fiber.Map{"countries": list}})
}

// AllowCallsAgain starts a limit's count over after it was reached. What the
// provider's limit stopped is for the provider to allow.
func (h *Handler) AllowCallsAgain(c *fiber.Ctx) error {
	return h.allowAgain(c, h.DB.Where("tenant_id = ? AND provider = ?", middleware.GetTenantID(c), false))
}

func (h *Handler) AllowTenantCallsAgain(c *fiber.Ctx) error { return h.allowAgain(c, h.DB) }

func (h *Handler) allowAgain(c *fiber.Ctx, q *gorm.DB) error {
	var hit models.CallLimitHit
	if !h.byID(c, q, &hit) {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Not found"})
	}
	// The latest one counts, and an older one may be what was on screen.
	err := h.DB.Model(&models.CallLimitHit{}).Where("tenant_id = ? AND provider = ? AND limit_id = ? AND extension = ? AND cleared_at IS NULL",
		hit.TenantID, hit.Provider, hit.LimitID, hit.Extension).Update("cleared_at", time.Now()).Error
	if err != nil {
		return h.limitsFailed(c, err)
	}
	return c.JSON(fiber.Map{"message": "Calls are allowed again"})
}

// ListProviderLimits is the provider's limits, and what was reached lately
// at any tenant.
func (h *Handler) ListProviderLimits(c *fiber.Ctx) error {
	limits := []models.ProviderCallLimit{}
	if err := h.DB.Order("id").Find(&limits).Error; err != nil {
		return h.limitsFailed(c, err)
	}
	hits, err := h.limitHits(h.DB.Session(&gorm.Session{}), true)
	if err != nil {
		return h.limitsFailed(c, err)
	}
	return c.JSON(fiber.Map{"data": limits, "hits": hits, "call_classes": models.CallClassChoices(h.DB, 0)})
}

// SaveProviderLimit creates a limit (POST), or changes one (PUT /:id).
func (h *Handler) SaveProviderLimit(c *fiber.Ctx) error {
	var in struct {
		callLimitInput
		// 0 is none: with neither it is for every tenant.
		OnlyTenant *uint `json:"only_tenant"`
		OnlyPlan   *uint `json:"only_plan"`
	}
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	limit := models.ProviderCallLimit{LimitRule: models.LimitRule{Enabled: true}}
	status := http.StatusCreated
	if c.Params("id") != "" {
		if !h.byID(c, h.DB, &limit) {
			return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Call limit not found"})
		}
		status = http.StatusOK
	}
	in.apply(&limit.LimitRule)
	for _, f := range []struct {
		in    *uint
		out   **uint
		model any
		what  string
	}{{in.OnlyTenant, &limit.OnlyTenant, &models.Tenant{}, "tenant"}, {in.OnlyPlan, &limit.OnlyPlan, &models.TenantProfile{}, "plan"}} {
		if f.in == nil {
			continue
		}
		if *f.out = nil; *f.in == 0 {
			continue
		}
		var n int64
		if h.DB.Model(f.model).Where("id = ?", *f.in).Count(&n); n == 0 {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "That " + f.what + " doesn't exist"})
		}
		*f.out = f.in
	}
	if limit.OnlyTenant != nil && limit.OnlyPlan != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Choose a tenant or a plan"})
	}
	if problem := checkLimit(&limit.LimitRule, true); problem != "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": problem})
	}
	// A wider limit that isn't there can't be lifted.
	if limit.Calls == 0 && limit.Minutes == 0 && limit.OnlyTenant == nil && limit.OnlyPlan == nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Enter a number of calls, minutes, or both"})
	}
	q := h.DB.Model(&models.ProviderCallLimit{}).Where("id <> ? AND who = ? AND kind = ? AND period = ?", limit.ID, limit.Who, limit.Kind, limit.Period)
	for col, id := range map[string]*uint{"only_tenant": limit.OnlyTenant, "only_plan": limit.OnlyPlan} {
		if id == nil {
			q = q.Where(col + " IS NULL")
		} else {
			q = q.Where(col+" = ?", *id)
		}
	}
	var n int64
	if err := q.Count(&n).Error; err != nil {
		return h.limitsFailed(c, err)
	}
	if n > 0 {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "There is already a limit like this. Edit that one."})
	}
	if err := h.DB.Save(&limit).Error; err != nil {
		return h.limitsFailed(c, err)
	}
	return c.Status(status).JSON(fiber.Map{"data": limit})
}

func (h *Handler) DeleteProviderLimit(c *fiber.Ctx) error {
	var limit models.ProviderCallLimit
	if !h.byID(c, h.DB, &limit) {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Call limit not found"})
	}
	if err := h.DB.Delete(&limit).Error; err != nil {
		return h.limitsFailed(c, err)
	}
	return c.JSON(fiber.Map{"message": "Call limit deleted"})
}
