package handlers

import (
	"net/http"
	"strings"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/events"
	"callsign/services/wakeup"

	"github.com/gofiber/fiber/v2"
)

type wakeupCallRequest struct {
	Extension  string  `json:"extension"`
	Time       string  `json:"time"`
	Date       *string `json:"date"`
	Recurrence string  `json:"recurrence"`
	Status     string  `json:"status"`

	Purpose     string `json:"purpose"`
	Prompt      string `json:"prompt"`
	Confirm     *bool  `json:"confirm"`
	SnoozeMin   *int   `json:"snooze_min"`
	Retries     *int   `json:"retries"`
	RetryMin    *int   `json:"retry_min"`
	RespectDND  bool   `json:"respect_dnd"`
	ExternalRef string `json:"external_ref"`
}

// Defaults for a new scheduled call: confirm with 1, snooze 9 minutes,
// two more tries 5 minutes apart.
const (
	defaultSnoozeMin = 9
	defaultRetries   = 2
	defaultRetryMin  = 5
)

func pick[T any](v *T, keep T) T {
	if v != nil {
		return *v
	}
	return keep
}

// apply copies the request onto w and works out when it next rings.
func (r wakeupCallRequest) apply(h *Handler, w *models.WakeupCall) error {
	w.Extension = r.Extension
	w.Time = r.Time
	w.Date = r.Date
	if w.Date != nil && *w.Date == "" {
		w.Date = nil
	}
	w.Recurrence = r.Recurrence
	if w.Recurrence == "" {
		w.Recurrence = models.WakeupOnce
	}
	if r.Status == models.WakeupRinging {
		r.Status = "" // set by the worker only
	}
	if r.Status != "" || w.Status != models.WakeupRinging {
		w.Status = r.Status
	}
	if w.Status == "" {
		w.Status = models.WakeupPending
	}
	w.Purpose = r.Purpose
	if w.Purpose == "" {
		w.Purpose = models.PurposeWakeup
	}
	w.Prompt = strings.TrimSpace(r.Prompt)
	if w.ID == 0 {
		w.Confirm, w.SnoozeMin, w.Retries, w.RetryMin = true, defaultSnoozeMin, defaultRetries, defaultRetryMin
	}
	w.Confirm = pick(r.Confirm, w.Confirm)
	w.SnoozeMin = pick(r.SnoozeMin, w.SnoozeMin)
	w.Retries = pick(r.Retries, w.Retries)
	w.RetryMin = pick(r.RetryMin, w.RetryMin)
	w.RespectDND = r.RespectDND
	w.ExternalRef = strings.TrimSpace(r.ExternalRef)
	if err := w.Validate(); err != nil {
		return err
	}
	if w.Prompt != "" {
		if err := models.ValidateIVRAudio(h.DB, w.TenantID, w.Prompt); err != nil {
			return fiber.NewError(http.StatusBadRequest, "prompt: "+err.Error())
		}
	}
	if w.Status == models.WakeupRinging {
		return nil // under way: the worker moves it on when the attempt ends
	}
	w.OccurrenceAt, w.Attempts, w.Snoozes = nil, 0, 0
	w.NextRunAt = nil
	if w.Waiting() {
		w.NextRunAt = w.NextRun(time.Now(), models.TenantLocation(h.DB, w.TenantID))
		if w.NextRunAt == nil {
			return fiber.NewError(http.StatusBadRequest, "that date and time have already passed")
		}
	}
	return nil
}

func (h *Handler) findWakeupCall(c *fiber.Ctx) (*models.WakeupCall, error) {
	var w models.WakeupCall
	if err := h.DB.Where("id = ? AND tenant_id = ?", c.Params("id"), middleware.GetTenantID(c)).First(&w).Error; err != nil {
		return nil, c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Wake-up call not found"})
	}
	return &w, nil
}

func wakeupError(c *fiber.Ctx, err error) error {
	if fe, ok := err.(*fiber.Error); ok {
		return c.Status(fe.Code).JSON(fiber.Map{"error": fe.Message})
	}
	return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
}

// ListWakeupCalls lists the tenant's wake-up calls, soonest first.
// ?status=pending,active filters by status.
func (h *Handler) ListWakeupCalls(c *fiber.Ctx) error {
	q := h.DB.Where("tenant_id = ?", middleware.GetTenantID(c))
	if s := c.Query("status"); s != "" {
		q = q.Where("status IN ?", strings.Split(s, ","))
	}
	var calls []models.WakeupCall
	if err := q.Order("next_run_at IS NULL, next_run_at, id DESC").Limit(500).Find(&calls).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to list wake-up calls"})
	}
	return c.JSON(fiber.Map{"data": calls})
}

// GetWakeupCall returns one wake-up call.
func (h *Handler) GetWakeupCall(c *fiber.Ctx) error {
	w, err := h.findWakeupCall(c)
	if w == nil {
		return err
	}
	return c.JSON(fiber.Map{"data": w})
}

// CreateWakeupCall schedules a wake-up call.
func (h *Handler) CreateWakeupCall(c *fiber.Ctx) error {
	if !models.ModuleEnabled(h.DB, middleware.GetTenantID(c), models.ModuleScheduledCalls) {
		return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "Scheduled calls are turned off for this tenant (Tenant Settings → Modules)"})
	}
	var req wakeupCallRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	w := models.WakeupCall{TenantID: middleware.GetTenantID(c), Source: models.SourcePortal}
	if err := req.apply(h, &w); err != nil {
		return wakeupError(c, err)
	}
	if err := h.DB.Create(&w).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save wake-up call"})
	}
	wakeup.Announce(h.DB, &w, events.ScheduleCreated)
	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": w})
}

// UpdateWakeupCall changes a wake-up call.
func (h *Handler) UpdateWakeupCall(c *fiber.Ctx) error {
	w, err := h.findWakeupCall(c)
	if w == nil {
		return err
	}
	var req wakeupCallRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	if err := req.apply(h, w); err != nil {
		return wakeupError(c, err)
	}
	cols := []string{"extension", "time", "date", "recurrence", "status", "purpose", "prompt", "confirm",
		"snooze_min", "retries", "retry_min", "respect_dnd", "external_ref"}
	if w.Status != models.WakeupRinging {
		cols = append(cols, "next_run_at", "occurrence_at", "attempts", "snoozes")
	}
	if err := h.DB.Select(cols).Save(w).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save wake-up call"})
	}
	return c.JSON(fiber.Map{"data": w})
}

// CancelWakeupCall stops a wake-up call from ringing.
func (h *Handler) CancelWakeupCall(c *fiber.Ctx) error {
	w, err := h.findWakeupCall(c)
	if w == nil {
		return err
	}
	if err := cancelScheduledCall(h, w); err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to cancel wake-up call"})
	}
	return c.JSON(fiber.Map{"data": w})
}

// DeleteWakeupCall removes a wake-up call.
func (h *Handler) DeleteWakeupCall(c *fiber.Ctx) error {
	w, err := h.findWakeupCall(c)
	if w == nil {
		return err
	}
	if w.Waiting() {
		wakeup.Announce(h.DB, w, events.ScheduleCancelled)
	}
	if err := h.DB.Delete(w).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete wake-up call"})
	}
	return c.SendStatus(http.StatusNoContent)
}

// cancelScheduledCall stops a call from ringing again.
func cancelScheduledCall(h *Handler, w *models.WakeupCall) error { return wakeup.Cancel(h.DB, w) }
