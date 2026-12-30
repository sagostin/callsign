package handlers

import (
	"callsign/middleware"
	"callsign/models"
	"net/http"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// =====================
// User Portal Handlers
// =====================

func (h *Handler) GetUserDevices(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("USER_PORTAL", "GetUserDevices: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	// Get user's extension
	var user models.User
	if err := h.DB.First(&user, claims.UserID).Error; err != nil {
		h.logWarn("USER_PORTAL", "GetUserDevices: User not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "User not found"})
	}

	// Find extensions assigned to this user
	var extensions []models.Extension
	if err := h.DB.Where("user_id = ? AND tenant_id = ?", claims.UserID, middleware.GetTenantID(c)).Find(&extensions).Error; err != nil {
		return c.JSON(fiber.Map{"data": []interface{}{}})
	}

	// The desk phones with a line on any of them
	ids := make([]uint, 0, len(extensions))
	for _, ext := range extensions {
		ids = append(ids, ext.ID)
	}
	return c.JSON(fiber.Map{"data": h.deskPhonesOn(middleware.GetTenantID(c), ids)})
}

func (h *Handler) GetUserCallHistory(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("USER_PORTAL", "GetUserCallHistory: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	// Get user's extension number
	var user models.User
	if err := h.DB.First(&user, claims.UserID).Error; err != nil {
		h.logWarn("USER_PORTAL", "GetUserCallHistory: User not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "User not found"})
	}

	// Fetch CDR for the user's extension
	var cdrs []models.CallRecord
	if err := h.DB.Where("tenant_id = ? AND (caller_id_number = ? OR destination_number = ?)",
		middleware.GetTenantID(c), user.Extension, user.Extension).
		Order("start_time DESC").
		Limit(100).
		Find(&cdrs).Error; err != nil {
		return c.JSON(fiber.Map{"data": []interface{}{}})
	}

	return c.JSON(fiber.Map{"data": cdrs})
}

func (h *Handler) GetUserVoicemail(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("USER_PORTAL", "GetUserVoicemail: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	// Get user's extension
	var user models.User
	if err := h.DB.First(&user, claims.UserID).Error; err != nil {
		h.logWarn("USER_PORTAL", "GetUserVoicemail: User not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "User not found"})
	}

	// Find voicemail box for user's extension
	var box models.VoicemailBox
	if err := h.DB.Where("extension = ? AND tenant_id = ?", user.Extension, middleware.GetTenantID(c)).
		Preload("Messages", func(db *gorm.DB) *gorm.DB {
			return db.Order("created_at DESC")
		}).
		First(&box).Error; err != nil {
		return c.JSON(fiber.Map{"data": nil, "messages": []interface{}{}})
	}

	return c.JSON(fiber.Map{
		"data":        box,
		"messages":    box.Messages,
		"new_count":   box.NewMessages,
		"saved_count": box.SavedMessages,
	})
}

func (h *Handler) GetUserSettings(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("USER_PORTAL", "GetUserSettings: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	var user models.User
	if err := h.DB.First(&user, claims.UserID).Error; err != nil {
		h.logWarn("USER_PORTAL", "GetUserSettings: User not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "User not found"})
	}

	// Get associated extension settings
	var ext models.Extension
	h.DB.Where("user_id = ? AND tenant_id = ?", claims.UserID, middleware.GetTenantID(c)).First(&ext)
	perms := models.EffectivePermissionsOf(h.DB, &ext)
	voicemail, _ := models.VoicemailOn(h.DB, &ext)

	return c.JSON(fiber.Map{
		"user": map[string]interface{}{
			"id":         user.ID,
			"username":   user.Username,
			"email":      user.Email,
			"first_name": user.FirstName,
			"last_name":  user.LastName,
			"phone":      user.PhoneNumber,
			"extension":  user.Extension,
		},
		"call_settings": map[string]interface{}{
			"do_not_disturb":         ext.DoNotDisturb,
			"forward_all_enabled":    ext.ForwardAllEnabled,
			"forward_all_dest":       ext.ForwardAllDestination,
			"forward_busy_enabled":   models.EffectiveForward(h.DB, &ext, models.RuleOnPhone) != "",
			"forward_busy_dest":      models.EffectiveForward(h.DB, &ext, models.RuleOnPhone),
			"forward_no_answer":      models.EffectiveForward(h.DB, &ext, models.RuleNoAnswer) != "",
			"forward_no_answer_dest": models.EffectiveForward(h.DB, &ext, models.RuleNoAnswer),
			"voicemail_enabled":      voicemail,
			"follow_me_enabled":      ext.FollowMeEnabled,
			"record_inbound":         perms.RecordInbound,
			"record_outbound":        perms.RecordOutbound,
		},
	})
}

func (h *Handler) UpdateUserSettings(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("USER_PORTAL", "UpdateUserSettings: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	var req struct {
		FirstName   string `json:"first_name"`
		LastName    string `json:"last_name"`
		Email       string `json:"email"`
		PhoneNumber string `json:"phone_number"`
		// Call settings
		DoNotDisturb           *bool   `json:"do_not_disturb"`
		ForwardAllEnabled      *bool   `json:"forward_all_enabled"`
		ForwardAllDestination  *string `json:"forward_all_destination"`
		ForwardBusyEnabled     *bool   `json:"forward_busy_enabled"`
		ForwardBusyDestination *string `json:"forward_busy_destination"`
		VoicemailEnabled       *bool   `json:"voicemail_enabled"`
	}

	if err := c.BodyParser(&req); err != nil {
		h.logWarn("USER_PORTAL", "UpdateUserSettings: Invalid request payload", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	var user models.User
	if err := h.DB.First(&user, claims.UserID).Error; err != nil {
		h.logWarn("USER_PORTAL", "UpdateUserSettings: User not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "User not found"})
	}

	// Update user fields
	if req.FirstName != "" {
		user.FirstName = req.FirstName
	}
	if req.LastName != "" {
		user.LastName = req.LastName
	}
	if req.Email != "" {
		user.Email = req.Email
	}
	if req.PhoneNumber != "" {
		user.PhoneNumber = req.PhoneNumber
	}

	// Their extension's settings, if they have one. Checked before anything
	// is saved.
	var ext models.Extension
	hasExt := h.DB.Where("user_id = ? AND tenant_id = ?", claims.UserID, middleware.GetTenantID(c)).First(&ext).Error == nil
	before := ext
	if hasExt {
		if req.DoNotDisturb != nil {
			ext.DoNotDisturb = *req.DoNotDisturb
			ext.DNDSetElsewhere(before.DoNotDisturb)
		}
		if req.ForwardAllEnabled != nil {
			ext.ForwardAllEnabled = *req.ForwardAllEnabled
		}
		if req.ForwardAllDestination != nil {
			ext.ForwardAllDestination = *req.ForwardAllDestination
		}
		setForward(h.DB, &ext, models.RuleOnPhone, req.ForwardBusyEnabled, req.ForwardBusyDestination)
		if why := models.CallLocksOf(h.DB, &ext).CheckChange(&before, &ext, true); why != "" {
			return callLocked(c, why)
		}
		if err := h.setVoicemail(&ext, req.VoicemailEnabled); err != nil {
			return settingError(c, err)
		}
	}

	if err := h.DB.Save(&user).Error; err != nil {
		h.logError("USER_PORTAL", "UpdateUserSettings: Failed to update user", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update user"})
	}

	if hasExt {
		h.DB.Save(&ext)
		h.extensionLamps(&before, &ext)
	}

	return c.JSON(fiber.Map{"message": "Settings updated"})
}

func (h *Handler) GetUserContacts(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("USER_PORTAL", "GetUserContacts: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	var contacts []models.Contact
	if err := h.DB.Where("user_id = ? AND tenant_id = ?", claims.UserID, middleware.GetTenantID(c)).Find(&contacts).Error; err != nil {
		return c.JSON(fiber.Map{"data": []interface{}{}})
	}

	return c.JSON(fiber.Map{"data": contacts})
}

func (h *Handler) CreateUserContact(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("USER_PORTAL", "CreateUserContact: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	var contact models.Contact
	if err := c.BodyParser(&contact); err != nil {
		h.logWarn("USER_PORTAL", "CreateUserContact: Invalid request payload", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	contact.TenantID = middleware.GetTenantID(c)

	if err := h.DB.Create(&contact).Error; err != nil {
		h.logError("USER_PORTAL", "CreateUserContact: Failed to create contact", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create contact"})
	}

	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": contact, "message": "Contact created"})
}
