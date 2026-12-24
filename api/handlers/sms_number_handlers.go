package handlers

import (
	"callsign/middleware"
	"callsign/models"
	"callsign/services/messaging"
	"net/http"
	"strconv"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// SMSNumberHandler handles SMS number management API requests
type SMSNumberHandler struct {
	DB *gorm.DB
}

// NewSMSNumberHandler creates a new SMS number handler
func NewSMSNumberHandler(db *gorm.DB) *SMSNumberHandler {
	return &SMSNumberHandler{DB: db}
}

// ListSMSNumbers returns SMS-enabled DIDs for the tenant
func (h *SMSNumberHandler) ListSMSNumbers(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var numbers []models.Destination
	h.DB.Where("tenant_id = ? AND sms_enabled = true", tenantID).
		Order("destination_number").Find(&numbers)

	return c.JSON(fiber.Map{"data": numbers})
}

// ConfigureSMSNumber enables/disables SMS and sets the mode for a DID
func (h *SMSNumberHandler) ConfigureSMSNumber(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var dest models.Destination
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&dest).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Number not found"})
	}

	var input struct {
		SMSEnabled    *bool   `json:"sms_enabled"`
		SMSMode       string  `json:"sms_mode"` // disabled, shared, dedicated
		SMSProviderID *uint   `json:"sms_provider_id"`
		SMSDelivery   string  `json:"sms_delivery"` // inbox, webhook ("both" is inbox)
		SMSEmailTo    *string `json:"sms_email_to"`
	}
	if err := c.BodyParser(&input); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	updates := map[string]interface{}{}
	if input.SMSEnabled != nil {
		updates["sms_enabled"] = *input.SMSEnabled
	}
	if input.SMSMode != "" {
		// Validate mode
		switch input.SMSMode {
		case "disabled", "shared", "dedicated":
			// A personal number has one owner.
			if input.SMSMode == "dedicated" && dest.SMSMode != "dedicated" && len(messaging.NumberMembers(h.DB, tenantID, dest.ID)) > 1 {
				return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "A personal number has one owner: remove the other members first"})
			}
			updates["sms_mode"] = input.SMSMode
		default:
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid SMS mode. Must be: disabled, shared, or dedicated"})
		}
	}
	if input.SMSProviderID != nil {
		// Verify provider exists
		var provider models.MessagingProvider
		// A system connector or the tenant's own, never another tenant's.
		if *input.SMSProviderID == 0 {
			updates["sms_provider_id"] = nil // use the default
		} else if err := h.DB.Where("id = ? AND (tenant_id IS NULL OR tenant_id = ?)", *input.SMSProviderID, tenantID).
			First(&provider).Error; err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Messaging connector not found"})
		} else {
			updates["sms_provider_id"] = input.SMSProviderID
		}
	}

	switch input.SMSDelivery {
	case "":
	case "inbox", "both":
		updates["sms_delivery"] = messaging.DeliveryInbox
	case "webhook":
		updates["sms_delivery"] = messaging.DeliveryWebhook
	default:
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Delivery must be inbox or webhook"})
	}
	if input.SMSEmailTo != nil {
		list, err := messaging.ParseEmailList(*input.SMSEmailTo)
		if err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Email: " + err.Error()})
		}
		updates["sms_email_to"] = list
	}

	if len(updates) > 0 {
		h.DB.Model(&dest).Updates(updates)
	}

	// Reload
	h.DB.First(&dest, id)
	return c.JSON(fiber.Map{"data": dest})
}

// ListNumberAssignments returns extension assignments for an SMS number
func (h *SMSNumberHandler) ListNumberAssignments(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	// Verify the destination exists and belongs to tenant
	var dest models.Destination
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&dest).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Number not found"})
	}

	var assignments []models.SMSNumberAssignment
	h.DB.Where("destination_id = ? AND tenant_id = ?", id, tenantID).Find(&assignments)

	return c.JSON(fiber.Map{"data": assignments})
}

// AssignNumber adds an extension to a texting number: a member of a shared
// number, or a personal number's owner (one only).
func (h *SMSNumberHandler) AssignNumber(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	// Verify the destination exists and is SMS-enabled
	var dest models.Destination
	if err := h.DB.Where("id = ? AND tenant_id = ? AND sms_enabled = true", id, tenantID).First(&dest).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "SMS-enabled number not found"})
	}

	var input struct {
		ExtensionID uint `json:"extension_id"`
		IsDefault   bool `json:"is_default"`
	}
	if err := c.BodyParser(&input); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	if input.ExtensionID == 0 {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "extension_id is required"})
	}
	var n int64
	h.DB.Model(&models.Extension{}).Where("id = ? AND tenant_id = ?", input.ExtensionID, tenantID).Count(&n)
	if n == 0 {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Choose one of your extensions"})
	}
	if dest.SMSMode == "dedicated" && len(messaging.NumberMembers(h.DB, tenantID, dest.ID)) > 0 {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "A personal number has one owner: remove the current one first"})
	}

	// Check for existing assignment
	var existing models.SMSNumberAssignment
	if err := h.DB.Where("destination_id = ? AND extension_id = ? AND tenant_id = ?",
		id, input.ExtensionID, tenantID).First(&existing).Error; err == nil {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "This number is already assigned to this extension"})
	}

	// If setting as default, unset other defaults for this extension
	if input.IsDefault {
		h.DB.Model(&models.SMSNumberAssignment{}).
			Where("extension_id = ? AND tenant_id = ?", input.ExtensionID, tenantID).
			Update("is_default", false)
	}

	assignment := models.SMSNumberAssignment{
		TenantID:      tenantID,
		DestinationID: uint(id),
		ExtensionID:   input.ExtensionID,
		IsDefault:     input.IsDefault,
		Enabled:       true,
	}

	if err := h.DB.Create(&assignment).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": assignment})
}

// UnassignNumber removes an SMS number assignment
func (h *SMSNumberHandler) UnassignNumber(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	assignID, _ := strconv.ParseUint(c.Params("assignId"), 10, 64)

	result := h.DB.Where("id = ? AND tenant_id = ?", assignID, tenantID).
		Delete(&models.SMSNumberAssignment{})

	if result.RowsAffected == 0 {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Assignment not found"})
	}

	c.Status(http.StatusNoContent)
	return nil
}
