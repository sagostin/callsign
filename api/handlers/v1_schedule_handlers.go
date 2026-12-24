package handlers

import (
	"strings"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/events"
	"callsign/services/wakeup"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

// The public API's scheduled calls: /api/v1/extensions/{ext}/scheduled-calls.
// A schedule's id is its UUID, the schedule_id of schedule.* events.

type v1ScheduledCall struct {
	ID          string     `json:"id"`
	Extension   string     `json:"extension"`
	Purpose     string     `json:"purpose"`
	Time        string     `json:"time"`
	Date        *string    `json:"date,omitempty"`
	Recurrence  string     `json:"recurrence"`
	Prompt      string     `json:"prompt,omitempty"`
	Confirm     bool       `json:"confirm"`
	SnoozeMin   int        `json:"snooze_min"`
	Retries     int        `json:"retries"`
	RetryMin    int        `json:"retry_min"`
	RespectDND  bool       `json:"respect_dnd"`
	ExternalRef string     `json:"external_ref,omitempty"`
	Source      string     `json:"source"`
	Status      string     `json:"status"`
	NextRunAt   *time.Time `json:"next_run_at"`
	Attempts    int        `json:"attempts"`
	Outcome     string     `json:"outcome,omitempty"`
	LastResult  string     `json:"last_result,omitempty"`
	LastRunAt   *time.Time `json:"last_run_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
}

func v1Schedule(w *models.WakeupCall) v1ScheduledCall {
	return v1ScheduledCall{ID: w.UUID.String(), Extension: w.Extension, Purpose: w.Purpose, Time: w.Time, Date: w.Date,
		Recurrence: w.Recurrence, Prompt: w.Prompt, Confirm: w.Confirm, SnoozeMin: w.SnoozeMin, Retries: w.Retries,
		RetryMin: w.RetryMin, RespectDND: w.RespectDND, ExternalRef: w.ExternalRef, Source: w.Source, Status: w.Status,
		NextRunAt: w.NextRunAt, Attempts: w.Attempts, Outcome: w.Outcome, LastResult: w.LastResult, LastRunAt: w.LastRunAt,
		CreatedAt: w.CreatedAt}
}

// v1Extension checks the path's extension is one of the tenant's.
func (h *Handler) v1Extension(c *fiber.Ctx) (string, error) {
	ext := c.Params("ext")
	var n int64
	h.DB.Model(&models.Extension{}).Where("tenant_id = ? AND extension = ?", middleware.GetTenantID(c), ext).Count(&n)
	if n == 0 {
		return "", middleware.Problem(c, 404, "not_found", "No such extension")
	}
	return ext, nil
}

func (h *Handler) v1FindSchedule(c *fiber.Ctx, ext string) (*models.WakeupCall, error) {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return nil, middleware.Problem(c, 404, "not_found", "No such scheduled call")
	}
	var w models.WakeupCall
	if h.DB.Where("tenant_id = ? AND extension = ? AND uuid = ?", middleware.GetTenantID(c), ext, id).First(&w).Error != nil {
		return nil, middleware.Problem(c, 404, "not_found", "No such scheduled call")
	}
	return &w, nil
}

// V1ListScheduledCalls lists an extension's scheduled calls, soonest
// first; ?status=pending,ringing filters.
func (h *Handler) V1ListScheduledCalls(c *fiber.Ctx) error {
	ext, err := h.v1Extension(c)
	if ext == "" {
		return err
	}
	q := h.DB.Where("tenant_id = ? AND extension = ?", middleware.GetTenantID(c), ext)
	if s := c.Query("status"); s != "" {
		q = q.Where("status IN ?", strings.Split(s, ","))
	}
	var calls []models.WakeupCall
	q.Order("next_run_at IS NULL, next_run_at, id DESC").Limit(200).Find(&calls)
	out := make([]v1ScheduledCall, len(calls))
	for i := range calls {
		out[i] = v1Schedule(&calls[i])
	}
	return c.JSON(fiber.Map{"data": out})
}

// V1GetScheduledCall returns one scheduled call.
func (h *Handler) V1GetScheduledCall(c *fiber.Ctx) error {
	ext, err := h.v1Extension(c)
	if ext == "" {
		return err
	}
	w, err := h.v1FindSchedule(c, ext)
	if w == nil {
		return err
	}
	return c.JSON(v1Schedule(w))
}

// V1CreateScheduledCall sets a scheduled call for the extension.
func (h *Handler) V1CreateScheduledCall(c *fiber.Ctx) error {
	ext, err := h.v1Extension(c)
	if ext == "" {
		return err
	}
	var req wakeupCallRequest
	if err := c.BodyParser(&req); err != nil {
		return middleware.Problem(c, 400, "invalid_body", "The body isn't valid JSON")
	}
	req.Extension = ext
	if req.Status != "" && req.Status != models.WakeupPending {
		return middleware.Problem(c, 400, "invalid_status", "A new scheduled call is always pending")
	}
	w := models.WakeupCall{TenantID: middleware.GetTenantID(c), Source: models.SourceAPI}
	if err := req.apply(h, &w); err != nil {
		msg := err.Error()
		if fe, ok := err.(*fiber.Error); ok {
			msg = fe.Message
		}
		return middleware.Problem(c, 400, "invalid_schedule", msg)
	}
	if err := h.DB.Create(&w).Error; err != nil {
		return middleware.Problem(c, 500, "internal", "Couldn't save the scheduled call")
	}
	wakeup.Announce(h.DB, &w, events.ScheduleCreated)
	return c.Status(201).JSON(v1Schedule(&w))
}

// V1CancelScheduledCall cancels a scheduled call; it stays listed, cancelled.
func (h *Handler) V1CancelScheduledCall(c *fiber.Ctx) error {
	ext, err := h.v1Extension(c)
	if ext == "" {
		return err
	}
	w, err := h.v1FindSchedule(c, ext)
	if w == nil {
		return err
	}
	if err := wakeup.Cancel(h.DB, w); err != nil {
		return middleware.Problem(c, 500, "internal", "Couldn't cancel the scheduled call")
	}
	return c.JSON(v1Schedule(w))
}
