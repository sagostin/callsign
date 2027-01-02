package handlers

import (
	"net/http"
	"time"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	log "github.com/sirupsen/logrus"
)

// TextMissedCaller texts an outside caller nobody answered, where the number
// they rang says so. It is given the record of every such call.
func (h *Handler) TextMissedCaller(rec *models.CallRecord, number string) {
	var d models.Destination
	if h.MsgManager == nil || h.DB.Where("tenant_id = ? AND destination_number = ? AND missed_text_on = ?", rec.TenantID, number, true).
		First(&d).Error != nil {
		return
	}
	logger := log.WithFields(log.Fields{"uuid": rec.UUID, "tenant_id": rec.TenantID})
	told := func(what, why string) {
		models.LogCallStep(h.DB, rec.TenantID, rec.UUID.String(), models.StepText, what, why)
	}
	caller := models.TenantCountry(h.DB, rec.TenantID).ToE164(rec.CallerIDNumber)
	if !models.MayGetMissedText(models.TenantCountry(h.DB, rec.TenantID), caller) || models.WaitsForCallback(h.DB, rec.TenantID, caller) {
		return
	}
	from := &d
	if d.MissedTextFromID != nil {
		from = &models.Destination{}
		if h.DB.Where("id = ? AND tenant_id = ?", *d.MissedTextFromID, rec.TenantID).First(from).Error != nil {
			told("Missed-call text not sent", "the number it came from is gone")
			return
		}
	}
	if _, _, err := h.MsgManager.SenderNumber(rec.TenantID, from.DestinationNumber); err != nil {
		logger.WithError(err).Warn("Missed-call text not sent")
		told("Missed-call text not sent", "the number can't send texts")
		return
	}
	// Refused before the day's one text counts as sent.
	if err := h.MsgManager.CheckSend(rec.TenantID, from.DestinationNumber, caller); err != nil {
		told("Missed-call text not sent", refusalOf(err).Detail)
		return
	}
	if !h.MsgManager.ClaimMissedText(rec.TenantID, from.DestinationNumber, caller, time.Now()) {
		return // they had one
	}
	thread, err := h.MsgManager.TextThread(rec.TenantID, from, caller)
	if err != nil {
		logger.WithError(err).Error("Missed-call text not sent")
		return
	}
	if thread.LastMessageAt == nil {
		// Nobody has to do anything until they answer, which reopens it.
		now := time.Now()
		h.DB.Model(thread).Updates(map[string]interface{}{"status": "resolved", "resolved_at": &now})
	}
	if _, no := h.queueText(rec.TenantID, thread, d.MissedText(h.DB, rec.StartTime, caller), nil, models.SenderMissedCall, 0); no != nil {
		told("Missed-call text not sent", no.Detail)
		return
	}
	told("Missed-call text sent", "from "+from.DestinationNumber)
}

// GetTextReplies lists the ready-made replies. GET /api/messaging/replies
func (h *Handler) GetTextReplies(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	list, err := models.TextReplies(h.DB, tenantID)
	if err != nil {
		h.logError("MESSAGING", "GetTextReplies: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't load the replies"})
	}
	var t models.Tenant
	h.DB.Select("id", "name").First(&t, tenantID)
	return c.JSON(fiber.Map{"data": list, "name": t.Name})
}

// SaveTextReplies replaces the list. PUT /api/messaging/replies
func (h *Handler) SaveTextReplies(c *fiber.Ctx) error {
	var in struct {
		Replies []models.TextReply `json:"replies"`
	}
	if err := c.BodyParser(&in); err != nil || in.Replies == nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "replies must be a list"})
	}
	if err := models.SaveTextReplies(h.DB, middleware.GetTenantID(c), in.Replies); err != nil {
		return h.noteFailed(c, err)
	}
	return h.GetTextReplies(c)
}
