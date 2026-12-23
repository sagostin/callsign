package handlers

import (
	"net/http"
	"strings"
	"time"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

type wakeupCallRequest struct {
	Extension  string  `json:"extension"`
	Time       string  `json:"time"`
	Date       *string `json:"date"`
	Recurrence string  `json:"recurrence"`
	Status     string  `json:"status"`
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
	w.Status = r.Status
	if w.Status == "" {
		w.Status = models.WakeupPending
	}
	if err := w.Validate(); err != nil {
		return err
	}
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
	var req wakeupCallRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	w := models.WakeupCall{TenantID: middleware.GetTenantID(c)}
	if err := req.apply(h, &w); err != nil {
		return wakeupError(c, err)
	}
	if err := h.DB.Create(&w).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save wake-up call"})
	}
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
	if err := h.DB.Select("extension", "time", "date", "recurrence", "status", "next_run_at").Save(w).Error; err != nil {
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
	w.Status = models.WakeupCancelled
	w.NextRunAt = nil
	if err := h.DB.Select("status", "next_run_at").Save(w).Error; err != nil {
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
	if err := h.DB.Delete(w).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete wake-up call"})
	}
	return c.SendStatus(http.StatusNoContent)
}
