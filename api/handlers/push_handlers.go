package handlers

import (
	"net/http"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/push"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// GetPushKey is what the portal needs to have its device ring while closed.
func (h *Handler) GetPushKey(c *fiber.Ctx) error {
	key, err := h.Push.PublicKey()
	if err != nil {
		h.logError("PUSH", "No key for push notifications", h.reqFields(c, map[string]interface{}{"error": err.Error()}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Calls can't be shown while the app is closed: the server has no key for it"})
	}
	return c.JSON(fiber.Map{"key": key})
}

// SubscribePush has the portal's softphone sign-in ring while it's closed.
// The browser's address and keys can change, so it's sent at each start.
func (h *Handler) SubscribePush(c *fiber.Ctx) error {
	ext, reg, ok := h.ownSoftphone(c)
	if !ok {
		return nil
	}
	var req struct {
		Endpoint string `json:"endpoint"`
		Keys     struct {
			P256dh string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
	}
	if c.BodyParser(&req) != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request"})
	}
	if err := push.Check(req.Endpoint, req.Keys.P256dh, req.Keys.Auth); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "This browser can't be used: " + err.Error()})
	}
	var s models.AuthSession
	if h.DB.Where("key = ?", middleware.GetSessionID(c)).First(&s).Error != nil {
		return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "Only a signed-in person's own app can ring"})
	}
	if !models.SoftphoneAllowed(h.DB, ext) {
		return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "Softphones and apps are turned off for this extension"})
	}
	sub := models.PushSubscription{TenantID: ext.TenantID, ExtensionID: ext.ID, ClientRegistrationID: reg.ID, SessionKey: s.Key,
		Endpoint: req.Endpoint, P256dh: req.Keys.P256dh, Auth: models.SealSecret(req.Keys.Auth)}
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		// Someone else was signed in on this browser before.
		if err := tx.Where("endpoint = ? AND client_registration_id <> ?", req.Endpoint, reg.ID).Delete(&models.PushSubscription{}).Error; err != nil {
			return err
		}
		if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "client_registration_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"updated_at", "tenant_id", "extension_id", "session_key", "endpoint", "p256dh", "auth"}),
		}).Create(&sub).Error; err != nil {
			return err
		}
		s.RingsClosed = true
		return tx.Model(&s).Updates(map[string]interface{}{"rings_closed": true, "idle_until": s.IdleLimit(tx, time.Now())}).Error
	})
	if err != nil {
		h.logError("PUSH", "Subscription not saved", h.reqFields(c, map[string]interface{}{"error": err.Error()}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't be saved"})
	}
	h.flushDirectoryUsers(h.tenantDomain(ext.TenantID), []string{ext.Extension})
	return c.JSON(fiber.Map{"message": "Calls ring here while the app is closed"})
}

// UnsubscribePush stops that.
func (h *Handler) UnsubscribePush(c *fiber.Ctx) error {
	ext, reg, ok := h.ownSoftphone(c)
	if !ok {
		return nil
	}
	if err := h.DB.Where("client_registration_id = ?", reg.ID).Delete(&models.PushSubscription{}).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't be saved"})
	}
	h.DB.Model(&models.AuthSession{}).Where("key = ?", middleware.GetSessionID(c)).Update("rings_closed", false)
	h.flushDirectoryUsers(h.tenantDomain(ext.TenantID), []string{ext.Extension})
	return c.JSON(fiber.Map{"message": "Calls only ring here while the app is open"})
}

// ownSoftphone is the caller's extension and its sign-in named in the path.
func (h *Handler) ownSoftphone(c *fiber.Ctx) (*models.Extension, *models.ClientRegistration, bool) {
	ext, ok := h.resolveExtension(c)
	if !ok {
		return nil, nil, false
	}
	var reg models.ClientRegistration
	if h.DB.Where("registration_user = ? AND extension_id = ? AND tenant_id = ? AND enabled = ?", c.Params("user"), ext.ID, ext.TenantID, true).
		First(&reg).Error != nil {
		c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "This phone isn't signed in as your extension"})
		return nil, nil, false
	}
	return ext, &reg, true
}

// DeclineWake is Decline on a call notification. It's public: the app may be
// closed, with nothing to sign the request. The id is random, was only sent
// to that device, encrypted, and works while the call rings there.
func (h *Handler) DeclineWake(c *fiber.Ctx) error {
	if h.Wake == nil || !h.Wake.Decline(c.Params("id")) {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "This call isn't ringing any more"})
	}
	return c.JSON(fiber.Map{"message": "Declined"})
}
