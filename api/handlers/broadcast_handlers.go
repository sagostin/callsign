package handlers

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/broadcast"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// Call broadcasts. services/broadcast places the calls; these handlers
// only change what is stored.

// broadcastInput is what a client may set; fields left out stay as they are.
type broadcastInput struct {
	Name            *string   `json:"name"`
	Description     *string   `json:"description"`
	Play            *string   `json:"play"`
	Say             *string   `json:"say"`
	CallerID        *string   `json:"caller_id"`
	CallerName      *string   `json:"caller_name"`
	ConcurrentLimit *int      `json:"concurrent_limit"`
	Timeout         *int      `json:"timeout"`
	RetryAttempts   *int      `json:"retry_attempts"`
	RetryDelay      *int      `json:"retry_delay"`
	International   *bool     `json:"international"`
	WindowStart     *string   `json:"window_start"`
	WindowEnd       *string   `json:"window_end"`
	WeekdaysOnly    *bool     `json:"weekdays_only"`
	OptOut          *bool     `json:"opt_out"`
	Recipients      *[]string `json:"recipients"`
}

func (in *broadcastInput) apply(b *models.BroadcastCampaign) {
	b.Name = derefOr(in.Name, b.Name)
	b.Description = derefOr(in.Description, b.Description)
	b.Play = derefOr(in.Play, b.Play)
	b.Say = derefOr(in.Say, b.Say)
	b.CallerID = derefOr(in.CallerID, b.CallerID)
	b.CallerName = derefOr(in.CallerName, b.CallerName)
	b.ConcurrentLimit = derefOr(in.ConcurrentLimit, b.ConcurrentLimit)
	b.Timeout = derefOr(in.Timeout, b.Timeout)
	b.RetryAttempts = derefOr(in.RetryAttempts, b.RetryAttempts)
	b.RetryDelay = derefOr(in.RetryDelay, b.RetryDelay)
	b.International = derefOr(in.International, b.International)
	b.WindowStart = derefOr(in.WindowStart, b.WindowStart)
	b.WindowEnd = derefOr(in.WindowEnd, b.WindowEnd)
	b.WeekdaysOnly = derefOr(in.WeekdaysOnly, b.WeekdaysOnly)
	b.OptOut = derefOr(in.OptOut, b.OptOut)
}

// broadcastView is a campaign with how far it has got.
type broadcastView struct {
	models.BroadcastCampaign
	Counts models.BroadcastCounts `json:"counts"`
	// Waiting: running, but outside its calling hours.
	Waiting bool `json:"waiting"`
	// ScheduledLocal is ScheduledAt on the tenant's clock.
	ScheduledLocal string   `json:"scheduled_local,omitempty"`
	Recipients     []string `json:"recipients,omitempty"`
}

func (h *Handler) broadcastViews(tenantID uint, list ...models.BroadcastCampaign) ([]broadcastView, error) {
	ids := make([]uint, len(list))
	for i, b := range list {
		ids[i] = b.ID
	}
	counts, err := models.CountBroadcasts(h.DB, ids...)
	if err != nil {
		return nil, err
	}
	loc := models.TenantLocation(h.DB, tenantID)
	out := make([]broadcastView, len(list))
	for i, b := range list {
		out[i] = broadcastView{BroadcastCampaign: b, Counts: counts[b.ID],
			Waiting: b.Status == models.BroadcastStatusRunning && !b.InWindow(time.Now().In(loc))}
		if b.ScheduledAt != nil {
			out[i].ScheduledLocal = b.ScheduledAt.In(loc).Format("2006-01-02T15:04")
		}
	}
	return out, nil
}

func (h *Handler) broadcastError(c *fiber.Ctx, status int, msg string) error {
	h.logWarn("BROADCAST", msg, h.reqFields(c, nil))
	return c.Status(status).JSON(fiber.Map{"error": msg})
}

func (h *Handler) broadcastFailed(c *fiber.Ctx, what string, err error) error {
	h.logError("BROADCAST", what+": "+err.Error(), h.reqFields(c, nil))
	return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": what})
}

// sendBroadcast answers with one campaign, and its list when asked.
func (h *Handler) sendBroadcast(c *fiber.Ctx, status int, id uint, withList bool) error {
	tenantID := middleware.GetTenantID(c)
	var b models.BroadcastCampaign
	if err := h.DB.Where("tenant_id = ?", tenantID).First(&b, id).Error; err != nil {
		return h.broadcastFailed(c, "Couldn't load the broadcast", err)
	}
	views, err := h.broadcastViews(tenantID, b)
	if err != nil {
		return h.broadcastFailed(c, "Couldn't load the broadcast", err)
	}
	v := views[0]
	if withList {
		if err := h.DB.Model(&models.BroadcastRecipient{}).Where("campaign_id = ?", id).Order("id").Pluck("number", &v.Recipients).Error; err != nil {
			return h.broadcastFailed(c, "Couldn't load the list", err)
		}
	}
	return c.Status(status).JSON(fiber.Map{"data": v, "timezone": models.TenantLocation(h.DB, tenantID).String()})
}

// findBroadcast loads the campaign in the path, or answers 404.
func (h *Handler) findBroadcast(c *fiber.Ctx) (*models.BroadcastCampaign, error) {
	id, err := c.ParamsInt("id")
	var b models.BroadcastCampaign
	if err != nil || id <= 0 || h.DB.Where("id = ? AND tenant_id = ?", id, middleware.GetTenantID(c)).First(&b).Error != nil {
		return nil, h.broadcastError(c, http.StatusNotFound, "Broadcast not found")
	}
	return &b, nil
}

// ListBroadcasts returns the tenant's broadcasts, newest first.
func (h *Handler) ListBroadcasts(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	var list []models.BroadcastCampaign
	q := h.DB.Where("tenant_id = ?", tenantID).Order("created_at DESC")
	if status := c.Query("status"); status != "" {
		q = q.Where("status = ?", status)
	}
	if err := q.Find(&list).Error; err != nil {
		return h.broadcastFailed(c, "Couldn't load the broadcasts", err)
	}
	views, err := h.broadcastViews(tenantID, list...)
	if err != nil {
		return h.broadcastFailed(c, "Couldn't load the broadcasts", err)
	}
	return c.JSON(fiber.Map{"data": views, "timezone": models.TenantLocation(h.DB, tenantID).String()})
}

// GetBroadcast returns one broadcast with its list of numbers.
func (h *Handler) GetBroadcast(c *fiber.Ctx) error {
	b, err := h.findBroadcast(c)
	if b == nil {
		return err
	}
	return h.sendBroadcast(c, http.StatusOK, b.ID, true)
}

// CreateBroadcast saves a draft. It calls nobody until it's started.
func (h *Handler) CreateBroadcast(c *fiber.Ctx) error {
	b := models.BroadcastCampaign{TenantID: middleware.GetTenantID(c), Status: models.BroadcastStatusDraft,
		ConcurrentLimit: 5, Timeout: 30, RetryDelay: 300, WindowStart: "09:00", WindowEnd: "20:00", OptOut: true}
	return h.saveBroadcast(c, &b, http.StatusCreated)
}

// UpdateBroadcast changes a broadcast that isn't running or finished.
func (h *Handler) UpdateBroadcast(c *fiber.Ctx) error {
	b, err := h.findBroadcast(c)
	if b == nil {
		return err
	}
	return h.saveBroadcast(c, b, http.StatusOK)
}

var errBroadcastMoved = errors.New("not editable")

func (h *Handler) saveBroadcast(c *fiber.Ctx, b *models.BroadcastCampaign, status int) error {
	var in broadcastInput
	if err := c.BodyParser(&in); err != nil {
		return h.broadcastError(c, http.StatusBadRequest, "Invalid request body")
	}
	const locked = "Pause the broadcast to change it. A finished one can be copied instead."
	if !b.Editable() {
		return h.broadcastError(c, http.StatusConflict, locked)
	}
	in.apply(b)
	if err := b.Validate(h.DB); err != nil {
		return h.broadcastError(c, http.StatusBadRequest, sentence(err))
	}
	var numbers []string
	entries := in.Recipients
	if entries == nil && b.ID != 0 {
		// International may have been turned off: the list must still fit.
		var pending []string
		h.DB.Model(&models.BroadcastRecipient{}).Where("campaign_id = ? AND status = ?", b.ID, models.BroadcastPending).Pluck("number", &pending)
		if _, err := models.BroadcastNumbers(h.DB, b.TenantID, pending, b.International); err != nil {
			return h.broadcastError(c, http.StatusBadRequest, sentence(err))
		}
	}
	if entries != nil {
		var err error
		if numbers, err = models.BroadcastNumbers(h.DB, b.TenantID, *entries, b.International); err != nil {
			return h.broadcastError(c, http.StatusBadRequest, sentence(err))
		}
	}
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if b.ID == 0 {
			if err := tx.Create(b).Error; err != nil {
				return err
			}
		} else {
			// Only the settings, and only if it hasn't started meanwhile.
			res := tx.Model(&models.BroadcastCampaign{}).Where("id = ? AND status = ?", b.ID, b.Status).
				Select("name", "description", "play", "say", "caller_id", "caller_name", "concurrent_limit", "timeout",
					"retry_attempts", "retry_delay", "international", "window_start", "window_end", "weekdays_only", "opt_out").
				Updates(b)
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected != 1 {
				return errBroadcastMoved
			}
		}
		if entries == nil {
			return nil
		}
		return models.SetBroadcastRecipients(tx, b, numbers)
	})
	if errors.Is(err, errBroadcastMoved) {
		return h.broadcastError(c, http.StatusConflict, locked)
	}
	if err != nil {
		return h.broadcastFailed(c, "Couldn't save the broadcast", err)
	}
	if b.Say != "" {
		h.speaker().Prepare(b.TenantID, []models.SpokenText{{Text: b.Say}})
	}
	return h.sendBroadcast(c, status, b.ID, true)
}

// DeleteBroadcast removes a broadcast that isn't running, with its results.
func (h *Handler) DeleteBroadcast(c *fiber.Ctx) error {
	b, err := h.findBroadcast(c)
	if b == nil {
		return err
	}
	res := h.DB.Where("id = ? AND status <> ?", b.ID, models.BroadcastStatusRunning).Delete(&models.BroadcastCampaign{})
	if res.Error != nil {
		return h.broadcastFailed(c, "Couldn't delete the broadcast", res.Error)
	}
	if res.RowsAffected == 0 {
		return h.broadcastError(c, http.StatusConflict, "Pause the broadcast before deleting it")
	}
	h.DB.Where("campaign_id = ?", b.ID).Delete(&models.BroadcastRecipient{})
	return c.JSON(fiber.Map{"message": "Broadcast deleted"})
}

// StartBroadcast starts or resumes a broadcast, or with "at" (a time on
// the tenant's clock, or with a zone) schedules it.
func (h *Handler) StartBroadcast(c *fiber.Ctx) error {
	b, err := h.findBroadcast(c)
	if b == nil {
		return err
	}
	var in struct {
		At string `json:"at"`
	}
	if len(c.Body()) > 0 {
		if err := c.BodyParser(&in); err != nil {
			return h.broadcastError(c, http.StatusBadRequest, "Invalid request body")
		}
	}
	switch b.Status {
	case models.BroadcastStatusRunning:
		return h.broadcastError(c, http.StatusConflict, "The broadcast is already running")
	case models.BroadcastStatusCompleted:
		return h.broadcastError(c, http.StatusConflict, "The broadcast has finished. Copy it to call again.")
	}
	if err := broadcast.Ready(h.DB, b); err != nil {
		return h.broadcastError(c, http.StatusBadRequest, sentence(err))
	}
	now := time.Now()
	upd := map[string]interface{}{"status": models.BroadcastStatusRunning, "note": "", "scheduled_at": nil, "completed_at": nil}
	if b.StartedAt == nil {
		upd["started_at"] = now
	}
	if at := strings.TrimSpace(in.At); at != "" {
		t, err := time.Parse(time.RFC3339, at)
		if err != nil {
			t, err = time.ParseInLocation("2006-01-02T15:04", at, models.TenantLocation(h.DB, b.TenantID))
		}
		switch {
		case err != nil:
			return h.broadcastError(c, http.StatusBadRequest, "The start time must look like 2026-05-31T09:00")
		case !t.After(now):
			return h.broadcastError(c, http.StatusBadRequest, "The start time has already passed")
		case t.After(now.AddDate(1, 0, 0)):
			return h.broadcastError(c, http.StatusBadRequest, "The start time must be within a year")
		}
		upd = map[string]interface{}{"status": models.BroadcastStatusScheduled, "note": "", "scheduled_at": t}
	} else if h.ESLManager == nil || !h.ESLManager.IsConnected() {
		return h.broadcastError(c, http.StatusServiceUnavailable, "The phone system isn't connected")
	}
	res := h.DB.Model(&models.BroadcastCampaign{}).Where("id = ? AND status = ?", b.ID, b.Status).Updates(upd)
	if res.Error != nil {
		return h.broadcastFailed(c, "Couldn't start the broadcast", res.Error)
	}
	if res.RowsAffected != 1 {
		return h.broadcastError(c, http.StatusConflict, "The broadcast has just changed. Look again before starting it.")
	}
	return h.sendBroadcast(c, http.StatusOK, b.ID, false)
}

// StopBroadcast pauses a running broadcast (calls under way finish), or
// takes a scheduled one off the schedule.
func (h *Handler) StopBroadcast(c *fiber.Ctx) error {
	b, err := h.findBroadcast(c)
	if b == nil {
		return err
	}
	res := h.DB.Model(&models.BroadcastCampaign{}).Where("id = ? AND status IN ?", b.ID,
		[]models.BroadcastStatus{models.BroadcastStatusRunning, models.BroadcastStatusScheduled}).
		Updates(map[string]interface{}{"status": models.BroadcastStatusPaused, "note": "", "scheduled_at": nil})
	if res.Error != nil {
		return h.broadcastFailed(c, "Couldn't pause the broadcast", res.Error)
	}
	if res.RowsAffected == 0 {
		return h.broadcastError(c, http.StatusConflict, "The broadcast isn't running or scheduled")
	}
	return h.sendBroadcast(c, http.StatusOK, b.ID, false)
}

// ListBroadcastRecipients returns how each person's call went, a page at a time.
func (h *Handler) ListBroadcastRecipients(c *fiber.Ctx) error {
	b, err := h.findBroadcast(c)
	if b == nil {
		return err
	}
	limit := min(max(c.QueryInt("limit", 100), 1), 1000)
	q := h.DB.Model(&models.BroadcastRecipient{}).Where("campaign_id = ?", b.ID)
	if s := c.Query("status"); s != "" {
		q = q.Where("status = ?", s)
	}
	var total int64
	rows := []models.BroadcastRecipient{}
	if err := q.Count(&total).Error; err != nil {
		return h.broadcastFailed(c, "Couldn't load the results", err)
	}
	if err := q.Order("id").Limit(limit).Offset(max(c.QueryInt("offset"), 0)).Find(&rows).Error; err != nil {
		return h.broadcastFailed(c, "Couldn't load the results", err)
	}
	return c.JSON(fiber.Map{"data": rows, "total": total})
}

// ListBroadcastOptOuts returns the numbers that no longer get broadcasts.
func (h *Handler) ListBroadcastOptOuts(c *fiber.Ctx) error {
	rows := []models.BroadcastOptOut{}
	if err := h.DB.Where("tenant_id = ?", middleware.GetTenantID(c)).Order("created_at DESC, id DESC").Find(&rows).Error; err != nil {
		return h.broadcastFailed(c, "Couldn't load the opt-outs", err)
	}
	return c.JSON(fiber.Map{"data": rows})
}

// AddBroadcastOptOuts stops broadcasts to the numbers given.
func (h *Handler) AddBroadcastOptOuts(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	var in struct {
		Numbers []string `json:"numbers"`
	}
	if err := c.BodyParser(&in); err != nil {
		return h.broadcastError(c, http.StatusBadRequest, "Invalid request body")
	}
	numbers, err := models.BroadcastNumbers(h.DB, tenantID, in.Numbers, true)
	if err != nil {
		return h.broadcastError(c, http.StatusBadRequest, sentence(err))
	}
	if len(numbers) == 0 {
		return h.broadcastError(c, http.StatusBadRequest, "Enter a number")
	}
	for _, n := range numbers {
		if err := models.AddBroadcastOptOut(h.DB, tenantID, n, 0); err != nil {
			return h.broadcastFailed(c, "Couldn't save the opt-out", err)
		}
	}
	return h.ListBroadcastOptOuts(c)
}

// DeleteBroadcastOptOut lets broadcasts call a number again.
func (h *Handler) DeleteBroadcastOptOut(c *fiber.Ctx) error {
	id, err := c.ParamsInt("id")
	if err != nil || h.DB.Where("id = ? AND tenant_id = ?", id, middleware.GetTenantID(c)).Delete(&models.BroadcastOptOut{}).RowsAffected == 0 {
		return h.broadcastError(c, http.StatusNotFound, "Opt-out not found")
	}
	return c.JSON(fiber.Map{"message": "Opt-out removed"})
}
