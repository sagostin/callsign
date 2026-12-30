package handlers

import (
	"callsign/middleware"
	"callsign/models"
	"net/http"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// Bridges: extension numbers that ring a SIP address outside the system.
// Tenant admins can see them and send calls to them. Only system admins
// change them, as with trunks: the address could be anything the server
// can reach.

func (h *Handler) ListBridges(c *fiber.Ctx) error {
	bridges := []models.Bridge{}
	if err := h.DB.Where("tenant_id = ?", middleware.GetTenantID(c)).Order("name").Find(&bridges).Error; err != nil {
		h.logError("BRIDGE", "ListBridges: failed to retrieve bridges", h.reqFields(c, map[string]interface{}{"error": err.Error()}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to retrieve bridges"})
	}
	return c.JSON(fiber.Map{"data": bridges})
}

// bridgeInput is a bridge as the API takes it. Fields left out keep their
// value on an update.
type bridgeInput struct {
	Name          *string `json:"name"`
	Description   *string `json:"description"`
	Enabled       *bool   `json:"enabled"`
	Extension     *string `json:"extension"`
	Address       *string `json:"address"`
	BackupAddress *string `json:"backup_address"`
	Transport     *string `json:"transport"`
	RingSeconds   *int    `json:"ring_seconds"`
}

func (in bridgeInput) apply(b *models.Bridge) {
	b.Name = derefOr(in.Name, b.Name)
	b.Description = derefOr(in.Description, b.Description)
	b.Enabled = derefOr(in.Enabled, b.Enabled)
	b.Extension = derefOr(in.Extension, b.Extension)
	b.Address = derefOr(in.Address, b.Address)
	b.BackupAddress = derefOr(in.BackupAddress, b.BackupAddress)
	b.Transport = derefOr(in.Transport, b.Transport)
	b.RingSeconds = derefOr(in.RingSeconds, b.RingSeconds)
}

func (h *Handler) CreateBridge(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	var in bridgeInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	bridge := models.Bridge{TenantID: &tenantID, Enabled: true}
	in.apply(&bridge)
	if err := bridge.Clean(); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": sentence(err)})
	}
	if models.TenantCountry(h.DB, tenantID).IsEmergency(bridge.Extension) {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": bridge.Extension + " is an emergency number"})
	}
	if resp, blocked := rejectNumberConflict(c, h.DB, tenantID, models.LiteralCandidate(models.NumberKindBridge, 0, bridge.Extension)); blocked {
		return resp
	}

	// A new row takes the column's default for false, so one that starts
	// off is turned off after.
	enabled := bridge.Enabled
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&bridge).Error; err != nil || enabled {
			return err
		}
		bridge.Enabled = false
		return tx.Model(&bridge).Update("enabled", false).Error
	})
	if err != nil {
		h.logError("BRIDGE", "CreateBridge: failed to create bridge", h.reqFields(c, map[string]interface{}{"error": err.Error(), "name": bridge.Name}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create bridge"})
	}
	h.reloadXML()
	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": bridge})
}

// tenantBridge is the request's bridge, if it is the tenant's.
func (h *Handler) tenantBridge(c *fiber.Ctx) (models.Bridge, bool) {
	var bridge models.Bridge
	err := h.DB.Where("id = ? AND tenant_id = ?", c.Params("id"), middleware.GetTenantID(c)).First(&bridge).Error
	return bridge, err == nil
}

func (h *Handler) UpdateBridge(c *fiber.Ctx) error {
	bridge, ok := h.tenantBridge(c)
	if !ok {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Bridge not found"})
	}
	before := bridge
	var in bridgeInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	in.apply(&bridge)
	if err := bridge.Clean(); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": sentence(err)})
	}
	if models.TenantCountry(h.DB, *bridge.TenantID).IsEmergency(bridge.Extension) {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": bridge.Extension + " is an emergency number"})
	}
	if resp, blocked := h.rejectChangedNumbers(c, *bridge.TenantID, models.NumberKindBridge, bridge.ID,
		[]string{before.Extension}, []string{bridge.Extension}, before.Enabled, bridge.Enabled); blocked {
		return resp
	}
	if err := h.DB.Save(&bridge).Error; err != nil {
		h.logError("BRIDGE", "UpdateBridge: failed to update bridge", h.reqFields(c, map[string]interface{}{"error": err.Error(), "bridge_id": bridge.ID}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update bridge"})
	}
	h.reloadXML()
	return c.JSON(fiber.Map{"data": bridge})
}

func (h *Handler) DeleteBridge(c *fiber.Ctx) error {
	bridge, ok := h.tenantBridge(c)
	if !ok {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Bridge not found"})
	}
	if err := h.DB.Delete(&bridge).Error; err != nil {
		h.logError("BRIDGE", "DeleteBridge: failed to delete bridge", h.reqFields(c, map[string]interface{}{"error": err.Error(), "bridge_id": bridge.ID}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete bridge"})
	}
	h.reloadXML()
	return c.JSON(fiber.Map{"message": "Bridge deleted"})
}
