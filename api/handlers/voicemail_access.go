package handlers

import (
	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// Voicemail is personal: the portal routes (list, read, play, mark read,
// delete, transcribe) are open to plain users, so each one checks that the
// mailbox is the caller's own. Someone else's mailbox or message answers
// "not found", the same as one that doesn't exist.

// canUseMailbox reports whether the caller may act on a mailbox's
// messages: system and tenant admins may; a user or extension login only
// on its own extension's mailbox.
func (h *Handler) canUseMailbox(c *fiber.Ctx, box *models.VoicemailBox) bool {
	claims := middleware.GetClaims(c)
	if claims == nil {
		return false
	}
	if claims.Role == models.RoleSystemAdmin || claims.Role == models.RoleTenantAdmin {
		return true
	}
	// An extension login: its own extension, by id or number.
	if claims.ExtensionID != nil {
		if box.ExtensionID != 0 && box.ExtensionID == *claims.ExtensionID {
			return true
		}
		var ext models.Extension
		return h.DB.Select("id", "extension").Where("id = ? AND tenant_id = ?", *claims.ExtensionID, box.TenantID).
			First(&ext).Error == nil && ext.Extension == box.Extension
	}
	// A user login: the extension linked to the user, or the user's number.
	if claims.UserID == 0 {
		return false
	}
	var ext models.Extension
	if h.DB.Select("id", "user_id").Where("tenant_id = ? AND extension = ?", box.TenantID, box.Extension).First(&ext).Error == nil &&
		ext.UserID != nil && *ext.UserID == claims.UserID {
		return true
	}
	var user models.User
	return h.DB.Select("id", "extension", "tenant_id").First(&user, claims.UserID).Error == nil && user.Extension != "" &&
		user.Extension == box.Extension && user.TenantID != nil && *user.TenantID == box.TenantID
}

// portalMessage loads the :id message of the tenant, if the caller may see
// its mailbox.
func (h *Handler) portalMessage(c *fiber.Ctx) (*models.VoicemailMessage, bool) {
	var m models.VoicemailMessage
	if h.DB.Where("id = ? AND tenant_id = ?", c.Params("id"), middleware.GetTenantID(c)).First(&m).Error != nil {
		return nil, false
	}
	var box models.VoicemailBox
	if h.DB.First(&box, m.BoxID).Error != nil || !h.canUseMailbox(c, &box) {
		return nil, false
	}
	return &m, true
}
