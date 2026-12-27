package handlers

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/vmemail"

	"github.com/gofiber/fiber/v2"
)

// ListVoicemailEmails lists the last 30 days' emails about voice messages,
// newest first, with counts, what the messages take up, and which mail
// server sends them.
func (h *Handler) ListVoicemailEmails(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	now := time.Now()
	fail := func(err error) error {
		h.logError("VOICEMAIL", "ListVoicemailEmails: failed to read", h.reqFields(c, map[string]interface{}{"error": err.Error()}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to read the voicemail emails"})
	}
	rows := []models.VoicemailEmail{}
	if err := h.DB.Where("tenant_id = ? AND tried_at >= ?", tenantID, now.AddDate(0, 0, -30)).
		Order("tried_at DESC").Limit(200).Find(&rows).Error; err != nil {
		return fail(err)
	}
	// Only a message that is still there can be sent again.
	ids := make([]uint, 0, len(rows))
	for _, r := range rows {
		if r.Status == models.VoicemailEmailFailed {
			ids = append(ids, r.MessageID)
		}
	}
	there := map[uint]bool{}
	if len(ids) > 0 {
		var left []uint
		if err := h.DB.Model(&models.VoicemailMessage{}).Where("tenant_id = ? AND id IN ?", tenantID, ids).Pluck("id", &left).Error; err != nil {
			return fail(err)
		}
		for _, id := range left {
			there[id] = true
		}
	}
	type row struct {
		models.VoicemailEmail
		CanRetry bool `json:"can_retry"`
	}
	out := make([]row, 0, len(rows))
	for _, r := range rows {
		out = append(out, row{r, there[r.MessageID]})
	}

	y, m, d := now.In(models.TenantLocation(h.DB, tenantID)).Date()
	midnight := time.Date(y, m, d, 0, 0, 0, 0, models.TenantLocation(h.DB, tenantID))
	var sent, failed, stored int64
	count := func(status string, since time.Time, n *int64) error {
		return h.DB.Model(&models.VoicemailEmail{}).Where("tenant_id = ? AND status = ? AND tried_at >= ?", tenantID, status, since).Count(n).Error
	}
	if err := errors.Join(
		count(models.VoicemailEmailSent, midnight, &sent),
		count(models.VoicemailEmailFailed, now.AddDate(0, 0, -7), &failed),
		h.DB.Model(&models.VoicemailMessage{}).Where("tenant_id = ?", tenantID).Select("COALESCE(SUM(file_size), 0)").Scan(&stored).Error,
	); err != nil {
		return fail(err)
	}

	server := "none"
	var tenant models.Tenant
	h.DB.Select("id", "settings").First(&tenant, tenantID)
	if h.EmailService.IsEnabled() {
		server = "system"
	} else if h.EmailService.ForTenant(tenant.Settings) != nil {
		server = "own"
	}
	return c.JSON(fiber.Map{"data": out, "sent_today": sent, "failed_week": failed, "stored_bytes": stored, "mail_server": server})
}

// RetryVoicemailEmail sends a failed email again, to the mailbox's address
// as it is now.
func (h *Handler) RetryVoicemailEmail(c *fiber.Ctx) error {
	id, err := strconv.ParseUint(c.Params("id"), 10, 32)
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid email ID"})
	}
	tenantID := middleware.GetTenantID(c)
	var r models.VoicemailEmail
	if h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&r).Error != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Email not found"})
	}
	if r.Status != models.VoicemailEmailFailed {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "This email has already been sent"})
	}
	var m models.VoicemailMessage
	var box models.VoicemailBox
	if h.DB.Where("id = ? AND tenant_id = ?", r.MessageID, tenantID).First(&m).Error != nil ||
		h.DB.Where("id = ? AND tenant_id = ?", m.BoxID, tenantID).First(&box).Error != nil {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "The message has been deleted"})
	}
	deleted, err := vmemail.Send(h.DB, h.EmailService, &box, &m, false)
	if deleted {
		h.syncVoicemailBox(box.ID)
	}
	if err != nil {
		return c.Status(http.StatusUnprocessableEntity).JSON(fiber.Map{"error": "Not sent: " + err.Error()})
	}
	return c.JSON(fiber.Map{"message": "Email sent"})
}
