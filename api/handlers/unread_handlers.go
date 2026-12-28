package handlers

import (
	"net/http"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// GetUnread counts what the caller hasn't read, for the menu's badges:
// texts in the open conversations they may see, and new messages in their
// own mailbox. A module that is turned off counts nothing.
// GET /api/extension/portal/unread
func (h *Handler) GetUnread(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}
	tenantID := middleware.GetTenantID(c)
	var texts, voicemails int64
	if models.ModuleEnabled(h.DB, tenantID, models.ModuleTexting) {
		open := h.visibleTo(h.DB.Model(&models.ChatThread{}).Select("id").
			Where("tenant_id = ? AND channel IN ? AND status = ?", tenantID, textChannels, "open"), c, tenantID)
		h.unreadIn(c, tenantID, open).Count(&texts)
	}
	if number := h.ownMailbox(claims, tenantID); number != "" && models.ModuleEnabled(h.DB, tenantID, models.ModuleVoicemail) {
		boxes := h.DB.Model(&models.VoicemailBox{}).Select("id").Where("tenant_id = ? AND extension = ?", tenantID, number)
		h.DB.Model(&models.VoicemailMessage{}).Where("box_id IN (?) AND is_new = ?", boxes, true).Count(&voicemails)
	}
	return c.JSON(fiber.Map{"data": fiber.Map{"messages": texts, "voicemail": voicemails}})
}

// ownMailbox is the number of the caller's own mailbox in the tenant, the
// one their Voicemail page shows, or "".
func (h *Handler) ownMailbox(claims *middleware.Claims, tenantID uint) string {
	var ext models.Extension
	if claims.ExtensionID != nil {
		h.DB.Select("id", "extension").Where("id = ? AND tenant_id = ?", *claims.ExtensionID, tenantID).Limit(1).Find(&ext)
		return ext.Extension
	}
	if claims.UserID == 0 {
		return ""
	}
	var user models.User
	if h.DB.Select("id", "extension", "tenant_id").Limit(1).Find(&user, claims.UserID); user.Extension != "" && user.TenantID != nil && *user.TenantID == tenantID {
		return user.Extension
	}
	h.DB.Select("id", "extension").Where("user_id = ? AND tenant_id = ?", claims.UserID, tenantID).Order("id").Limit(1).Find(&ext)
	return ext.Extension
}
