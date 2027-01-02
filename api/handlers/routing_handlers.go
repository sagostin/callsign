package handlers

import (
	"callsign/middleware"
	"callsign/models"
	"callsign/utils/egress"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// ReorderItem represents a single item in a reorder request
type ReorderItem struct {
	ID    uint `json:"id"`
	Order int  `json:"order"`
}

// normalizeToE164In converts a phone number to E.164, reading national
// formats as the country dials them (020… in the UK is +4420…).
func normalizeToE164In(number string, country models.Country) string {
	if e := country.Number(number); e != "" {
		return e
	}
	return number
}

// =====================
// Inbound Routes (Dialplan context=public)
// =====================

func (h *Handler) ListInboundRoutes(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var routes []models.Dialplan
	// Inbound routes typically live in the 'public' context
	if err := h.DB.Where("tenant_id = ? AND dialplan_context = ?", tenantID, "public").
		Preload("Details", func(db *gorm.DB) *gorm.DB {
			return db.Order("detail_order ASC")
		}).
		Order("dialplan_order ASC").Find(&routes).Error; err != nil {
		h.logError("ROUTING", "ListInboundRoutes: Failed to retrieve inbound routes", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to retrieve inbound routes"})
	}

	return c.JSON(fiber.Map{"data": routes})
}

func (h *Handler) CreateInboundRoute(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var route models.Dialplan
	if err := c.BodyParser(&route); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	route.ID = 0
	route.TenantID = &tenantID
	if route.DialplanContext == "" {
		route.DialplanContext = "public"
	}
	for i := range route.Details {
		route.Details[i].ID = 0
	}
	if err := h.guardTenantDialplan(c, &route, route.Details, tenantID, "", "public"); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	if err := h.DB.Create(&route).Error; err != nil {
		h.logError("ROUTING", "CreateInboundRoute: Failed to create inbound route", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create inbound route"})
	}

	// Reload FreeSWITCH so new inbound route is active
	h.reloadXML()
	return c.Status(http.StatusCreated).JSON(route)
}

func (h *Handler) GetInboundRoute(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var route models.Dialplan
	if err := h.DB.Where("id = ? AND tenant_id = ? AND dialplan_context = ?", id, tenantID, "public").
		Preload("Details", func(db *gorm.DB) *gorm.DB {
			return db.Order("detail_order ASC")
		}).First(&route).Error; err != nil {
		h.logWarn("ROUTING", "GetInboundRoute: Inbound route not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Inbound route not found"})
	}

	return c.JSON(fiber.Map{"data": route})
}

func (h *Handler) UpdateInboundRoute(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var route models.Dialplan
	if err := h.DB.Where("id = ? AND tenant_id = ? AND dialplan_context = ?", id, tenantID, "public").First(&route).Error; err != nil {
		h.logWarn("ROUTING", "UpdateInboundRoute: Inbound route not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Inbound route not found"})
	}

	origXML := route.DialplanXML
	if err := bindRecord(c, &route); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	route.ID = uint(id)
	route.TenantID = &tenantID
	route.DialplanContext = "public"
	details, err := bodyDetails(c)
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if err := h.guardTenantDialplan(c, &route, details, tenantID, origXML, "public"); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	if err := h.DB.Save(&route).Error; err != nil {
		h.logError("ROUTING", "UpdateInboundRoute: Failed to update inbound route", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update inbound route"})
	}

	// Replace details if present
	if len(details) > 0 {
		h.DB.Where("dialplan_uuid = ?", route.UUID).Delete(&models.DialplanDetail{})
		for i := range details {
			details[i].DialplanUUID = route.UUID
		}
		h.DB.Create(&details)
	}

	// Reload with details
	h.DB.Preload("Details", func(db *gorm.DB) *gorm.DB {
		return db.Order("detail_order ASC")
	}).First(&route, id)

	h.reloadXML()
	return c.JSON(fiber.Map{"data": route, "message": "Inbound route updated"})
}

func (h *Handler) DeleteInboundRoute(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var route models.Dialplan
	if err := h.DB.Where("id = ? AND tenant_id = ? AND dialplan_context = ?", id, tenantID, "public").First(&route).Error; err != nil {
		h.logWarn("ROUTING", "DeleteInboundRoute: Inbound route not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Inbound route not found"})
	}

	// Delete details first
	h.DB.Where("dialplan_uuid = ?", route.UUID).Delete(&models.DialplanDetail{})
	h.DB.Delete(&route)
	h.reloadXML()
	c.Status(http.StatusNoContent)
	return nil
}

func (h *Handler) ReorderInboundRoutes(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var items []ReorderItem
	if err := c.BodyParser(&items); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	tx := h.DB.Begin()
	for _, item := range items {
		if err := tx.Model(&models.Dialplan{}).
			Where("id = ? AND tenant_id = ? AND dialplan_context = ?", item.ID, tenantID, "public").
			Update("dialplan_order", item.Order).Error; err != nil {
			tx.Rollback()
			h.logError("ROUTING", "ReorderInboundRoutes: Failed to reorder routes", h.reqFields(c, nil))
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to reorder routes"})
		}
	}
	tx.Commit()

	return c.JSON(fiber.Map{"message": "Inbound routes reordered"})
}

// =====================
// Outbound Routes (Dialplan context=default/domain)
// =====================

func (h *Handler) ListOutboundRoutes(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var routes []models.Dialplan
	// Outbound routes live in the 'default' context (or the tenant's domain context)
	if err := h.DB.Where("tenant_id = ? AND dialplan_context != ?", tenantID, "public").
		Preload("Details", func(db *gorm.DB) *gorm.DB {
			return db.Order("detail_order ASC")
		}).
		Order("dialplan_order ASC").Find(&routes).Error; err != nil {
		h.logError("ROUTING", "ListOutboundRoutes: Failed to retrieve outbound routes", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to retrieve outbound routes"})
	}

	return c.JSON(fiber.Map{"data": routes})
}

func (h *Handler) CreateOutboundRoute(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var route models.Dialplan
	if err := c.BodyParser(&route); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	route.ID = 0
	route.TenantID = &tenantID
	if route.DialplanContext == "" {
		route.DialplanContext = "default"
	}
	for i := range route.Details {
		route.Details[i].ID = 0
	}
	if err := h.guardTenantDialplan(c, &route, route.Details, tenantID, "", "default", h.tenantDomain(tenantID)); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	if err := h.DB.Create(&route).Error; err != nil {
		h.logError("ROUTING", "CreateOutboundRoute: Failed to create outbound route", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create outbound route"})
	}

	h.reloadXML()
	return c.Status(http.StatusCreated).JSON(route)
}

func (h *Handler) GetOutboundRoute(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var route models.Dialplan
	if err := h.DB.Where("id = ? AND tenant_id = ? AND dialplan_context != ?", id, tenantID, "public").
		Preload("Details", func(db *gorm.DB) *gorm.DB {
			return db.Order("detail_order ASC")
		}).First(&route).Error; err != nil {
		h.logWarn("ROUTING", "GetOutboundRoute: Outbound route not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Outbound route not found"})
	}

	return c.JSON(fiber.Map{"data": route})
}

func (h *Handler) UpdateOutboundRoute(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var route models.Dialplan
	if err := h.DB.Where("id = ? AND tenant_id = ? AND dialplan_context != ?", id, tenantID, "public").First(&route).Error; err != nil {
		h.logWarn("ROUTING", "UpdateOutboundRoute: Outbound route not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Outbound route not found"})
	}

	originalContext := route.DialplanContext

	origXML := route.DialplanXML
	if err := bindRecord(c, &route); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	route.ID = uint(id)
	route.TenantID = &tenantID
	// Preserve context — don't allow switching to "public"
	if route.DialplanContext == "" || route.DialplanContext == "public" {
		route.DialplanContext = originalContext
	}
	details, err := bodyDetails(c)
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if err := h.guardTenantDialplan(c, &route, details, tenantID, origXML, "default", h.tenantDomain(tenantID)); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	if err := h.DB.Save(&route).Error; err != nil {
		h.logError("ROUTING", "UpdateOutboundRoute: Failed to update outbound route", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update outbound route"})
	}

	// Replace details if present
	if len(details) > 0 {
		h.DB.Where("dialplan_uuid = ?", route.UUID).Delete(&models.DialplanDetail{})
		for i := range details {
			details[i].DialplanUUID = route.UUID
		}
		h.DB.Create(&details)
	}

	// Reload with details
	h.DB.Preload("Details", func(db *gorm.DB) *gorm.DB {
		return db.Order("detail_order ASC")
	}).First(&route, id)

	h.reloadXML()
	return c.JSON(fiber.Map{"data": route, "message": "Outbound route updated"})
}

func (h *Handler) DeleteOutboundRoute(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var route models.Dialplan
	if err := h.DB.Where("id = ? AND tenant_id = ? AND dialplan_context != ?", id, tenantID, "public").First(&route).Error; err != nil {
		h.logWarn("ROUTING", "DeleteOutboundRoute: Outbound route not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Outbound route not found"})
	}

	// Delete details first
	h.DB.Where("dialplan_uuid = ?", route.UUID).Delete(&models.DialplanDetail{})
	h.DB.Delete(&route)
	h.reloadXML()
	c.Status(http.StatusNoContent)
	return nil
}

func (h *Handler) ReorderOutboundRoutes(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var items []ReorderItem
	if err := c.BodyParser(&items); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	tx := h.DB.Begin()
	for _, item := range items {
		if err := tx.Model(&models.Dialplan{}).
			Where("id = ? AND tenant_id = ? AND dialplan_context != ?", item.ID, tenantID, "public").
			Update("dialplan_order", item.Order).Error; err != nil {
			tx.Rollback()
			h.logError("ROUTING", "ReorderOutboundRoutes: Failed to reorder routes", h.reqFields(c, nil))
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to reorder routes"})
		}
	}
	tx.Commit()

	return c.JSON(fiber.Map{"message": "Outbound routes reordered"})
}

// =====================
// Generic Dial Plans (CRUD)
// =====================

func (h *Handler) ListDialPlans(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var dialplans []models.Dialplan
	// List all dialplans for this tenant
	if err := h.DB.Where("tenant_id = ?", tenantID).
		Preload("Details", func(db *gorm.DB) *gorm.DB {
			return db.Order("detail_order ASC")
		}).
		Order("dialplan_order ASC").Find(&dialplans).Error; err != nil {
		h.logError("ROUTING", "ListDialPlans: Failed to retrieve dial plans", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to retrieve dial plans"})
	}
	return c.JSON(dialplans)
}

func (h *Handler) CreateDialPlan(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	dialplan := models.Dialplan{Enabled: true}
	if err := c.BodyParser(&dialplan); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	dialplan.ID = 0
	dialplan.TenantID = &tenantID
	for i := range dialplan.Details {
		dialplan.Details[i].ID = 0
	}
	domain := h.tenantDomain(tenantID)
	if err := checkDialPlan(&dialplan, dialplan.Details, "", domain, true); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if err := h.guardTenantDialplan(c, &dialplan, dialplan.Details, tenantID, "", domain, "default"); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	if err := createDialPlan(h.DB, &dialplan); err != nil {
		h.logError("ROUTING", "CreateDialPlan: Failed to create dial plan", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create dial plan"})
	}

	h.reloadXML()
	return c.Status(http.StatusCreated).JSON(dialplan)
}

func (h *Handler) GetDialPlan(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var dialplan models.Dialplan
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).
		Preload("Details", func(db *gorm.DB) *gorm.DB {
			return db.Order("detail_order ASC")
		}).
		First(&dialplan).Error; err != nil {
		h.logWarn("ROUTING", "GetDialPlan: Dial plan not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Dial plan not found"})
	}

	return c.JSON(dialplan)
}

func (h *Handler) UpdateDialPlan(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var dialplan models.Dialplan
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&dialplan).Error; err != nil {
		h.logWarn("ROUTING", "UpdateDialPlan: Dial plan not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Dial plan not found"})
	}

	origXML := dialplan.DialplanXML
	contexts := []string{h.tenantDomain(tenantID), "default"}
	if dialplan.DialplanContext == "public" {
		// An inbound route: it can be changed here but not made here.
		contexts = append(contexts, "public")
	}
	if err := bindRecord(c, &dialplan); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	dialplan.ID = uint(id)
	dialplan.TenantID = &tenantID
	details, err := bodyDetails(c)
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if err := checkDialPlan(&dialplan, details, origXML, contexts[0], false); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if err := h.guardTenantDialplan(c, &dialplan, details, tenantID, origXML, contexts...); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	if err := updateDialPlan(h.DB, &dialplan, details); err != nil {
		h.logError("ROUTING", "UpdateDialPlan: Failed to update dial plan", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update dial plan"})
	}

	// Reload with details
	h.DB.Preload("Details", func(db *gorm.DB) *gorm.DB {
		return db.Order("detail_order ASC")
	}).First(&dialplan, id)

	h.reloadXML()
	return c.JSON(dialplan)
}

func (h *Handler) DeleteDialPlan(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var dialplan models.Dialplan
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&dialplan).Error; err != nil {
		h.logWarn("ROUTING", "DeleteDialPlan: Dial plan not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Dial plan not found"})
	}

	// Delete details first
	h.DB.Where("dialplan_uuid = ?", dialplan.UUID).Delete(&models.DialplanDetail{})

	h.DB.Delete(&dialplan)
	h.reloadXML()
	c.Status(http.StatusNoContent)
	return nil
}

// =====================
// Feature Codes
// =====================

func (h *Handler) ListFeatureCodes(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var codes []models.FeatureCode
	h.DB.Where("tenant_id = ?", tenantID).Order("code").Find(&codes)

	return c.JSON(codes)
}

func (h *Handler) ListSystemFeatureCodes(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	modules := models.ListAvailableModules(h.DB, tenantID)
	return c.JSON(fiber.Map{"data": modules})
}

// reloadFeatureCodes makes a change to a tenant's codes take effect: the
// dialled ones are in its dialplan, the ones pressed during a call
// (models.InCallVars) in its extensions' directory entries.
func (h *Handler) reloadFeatureCodes(tenantID uint) {
	h.flushTenantDirectory(tenantID)
	h.reloadXML()
}

func (h *Handler) CreateFeatureCode(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var code models.FeatureCode
	if err := c.BodyParser(&code); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	code.TenantID = &tenantID

	if err := code.Validate(); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if msg := models.CheckFeatureCodeOwned(h.DB, tenantID, &code); msg != "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	if resp, blocked := rejectNumberConflict(c, h.DB, tenantID, models.FeatureCodeCandidate(&code)); blocked {
		return resp
	}

	off := turnedOff(c.Body(), map[string]bool{"enabled": code.Enabled, "park_announce": code.ParkAnnounce})
	if err := createWithOff(h.DB, &code, off); err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	h.reloadFeatureCodes(tenantID)
	return c.Status(http.StatusCreated).JSON(code)
}

func (h *Handler) GetFeatureCode(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var code models.FeatureCode
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&code).Error; err != nil {
		h.logWarn("ROUTING", "GetFeatureCode: Feature code not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Feature code not found"})
	}

	return c.JSON(code)
}

func (h *Handler) UpdateFeatureCode(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var code models.FeatureCode
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&code).Error; err != nil {
		h.logWarn("ROUTING", "UpdateFeatureCode: Feature code not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Feature code not found"})
	}

	before, wasEnabled := models.FeatureCodeCandidate(&code), code.Enabled
	if err := bindRecord(c, &code); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	code.TenantID = &tenantID
	if err := code.Validate(); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if msg := models.CheckFeatureCodeOwned(h.DB, tenantID, &code); msg != "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	if after := models.FeatureCodeCandidate(&code); numbersChanged(before, after, wasEnabled, code.Enabled) {
		if resp, blocked := rejectNumberConflict(c, h.DB, tenantID, after); blocked {
			return resp
		}
	}
	if err := h.DB.Save(&code).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	h.reloadFeatureCodes(tenantID)
	return c.JSON(code)
}

func (h *Handler) DeleteFeatureCode(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var code models.FeatureCode
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&code).Error; err != nil {
		h.logWarn("ROUTING", "DeleteFeatureCode: Feature code not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Feature code not found"})
	}

	h.DB.Delete(&code)
	h.reloadFeatureCodes(tenantID)
	c.Status(http.StatusNoContent)
	return nil
}

// =====================
// Feature Code Module Provisioning
// =====================

// ProvisionFeatureCodeModules enables selected feature code modules for this tenant.
// Body: {"modules": ["voicemail", "parking", "dnd"]}
// Passing empty/null modules provisions ALL modules.
func (h *Handler) ProvisionFeatureCodeModules(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var req struct {
		Modules []models.FeatureCodeModule `json:"modules"`
	}
	if err := c.BodyParser(&req); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	if err := models.ProvisionFeatureCodes(h.DB, tenantID, req.Modules); err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	h.reloadFeatureCodes(tenantID)

	// Return updated module list
	modules := models.ListAvailableModules(h.DB, tenantID)
	return c.JSON(fiber.Map{
		"message": "Feature code modules provisioned",
		"data":    modules,
	})
}

// DeprovisionFeatureCodeModules disables selected feature code modules for this tenant.
// Body: {"modules": ["voicemail", "parking"]}
// Passing empty/null modules removes ALL feature codes.
func (h *Handler) DeprovisionFeatureCodeModules(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var req struct {
		Modules []models.FeatureCodeModule `json:"modules"`
	}
	if err := c.BodyParser(&req); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	if err := models.DeprovisionFeatureCodes(h.DB, tenantID, req.Modules); err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	h.reloadFeatureCodes(tenantID)

	modules := models.ListAvailableModules(h.DB, tenantID)
	return c.JSON(fiber.Map{
		"message": "Feature code modules deprovisioned",
		"data":    modules,
	})
}

// ListFeatureCodeModules returns all available modules with their enabled status.
func (h *Handler) ListFeatureCodeModules(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	modules := models.ListAvailableModules(h.DB, tenantID)
	return c.JSON(fiber.Map{"data": modules})
}

// =====================
// Time Conditions
// =====================

func (h *Handler) ListTimeConditions(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var conditions []models.TimeCondition
	h.DB.Where("tenant_id = ?", tenantID).Order("name").Find(&conditions)

	return c.JSON(conditions)
}

func (h *Handler) CreateTimeCondition(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var condition models.TimeCondition
	if err := c.BodyParser(&condition); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	if condition.Timezone == "" {
		condition.Timezone = models.TenantLocation(h.DB, tenantID).String()
	}
	condition.TenantID = tenantID
	if err := checkDestinations(h.DB, tenantID, timeConditionDestinations(&condition)...); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "" + err.Error()})
	}
	if resp, blocked := rejectNumberConflict(c, h.DB, tenantID, models.LiteralCandidate(models.NumberKindTimeCondition, 0, condition.Extension)); blocked {
		return resp
	}

	if err := h.DB.Create(&condition).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	h.reloadXML()
	return c.Status(http.StatusCreated).JSON(condition)
}

func (h *Handler) GetTimeCondition(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var condition models.TimeCondition
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&condition).Error; err != nil {
		h.logWarn("ROUTING", "GetTimeCondition: Time condition not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Time condition not found"})
	}

	return c.JSON(condition)
}

func (h *Handler) UpdateTimeCondition(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var condition models.TimeCondition
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&condition).Error; err != nil {
		h.logWarn("ROUTING", "UpdateTimeCondition: Time condition not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Time condition not found"})
	}

	before, wasEnabled := condition.Extension, condition.Enabled
	if err := bindRecord(c, &condition); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	condition.TenantID = tenantID
	if err := checkDestinations(h.DB, tenantID, timeConditionDestinations(&condition)...); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "" + err.Error()})
	}
	if resp, blocked := h.rejectChangedNumbers(c, tenantID, models.NumberKindTimeCondition, condition.ID,
		[]string{before}, []string{condition.Extension}, wasEnabled, condition.Enabled); blocked {
		return resp
	}
	h.DB.Save(&condition)
	h.reloadXML()
	return c.JSON(condition)
}

func (h *Handler) DeleteTimeCondition(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var condition models.TimeCondition
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&condition).Error; err != nil {
		h.logWarn("ROUTING", "DeleteTimeCondition: Time condition not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Time condition not found"})
	}

	// A rule without its hours would stop applying, quietly.
	if used := models.RulesUsingTimeCondition(h.DB, tenantID, condition.ID); len(used) > 0 {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "Routing rules use its hours (" + strings.Join(used, ", ") + "). Change them first."})
	}
	if used := models.CallRulesUsing(h.DB, tenantID, models.CondTimeCondition, condition.ID); len(used) > 0 {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "Call handling rules use its hours (" + strings.Join(used, ", ") + "). Change them first."})
	}
	if used := models.NumbersUsingHours(h.DB, tenantID, condition.ID); len(used) > 0 {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "Numbers use its hours (" + strings.Join(used, ", ") + "). Change them first."})
	}
	h.DB.Delete(&condition)
	h.reloadXML()
	c.Status(http.StatusNoContent)
	return nil
}

// =====================
// Holiday Lists
// =====================

func (h *Handler) ListHolidayLists(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	var lists []models.HolidayList
	h.DB.Where("tenant_id = ?", tenantID).Order("name ASC").Find(&lists)
	return c.JSON(fiber.Map{"data": lists})
}

func (h *Handler) CreateHolidayList(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var list models.HolidayList
	if err := c.BodyParser(&list); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	list.TenantID = tenantID
	if err := h.DB.Create(&list).Error; err != nil {
		h.logError("ROUTING", "CreateHolidayList: Failed to create holiday list", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create holiday list"})
	}
	h.reloadXML() // time conditions' dialplans and routing rules hold the dates

	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": list})
}

func (h *Handler) GetHolidayList(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var list models.HolidayList
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&list).Error; err != nil {
		h.logWarn("ROUTING", "GetHolidayList: Holiday list not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Holiday list not found"})
	}

	return c.JSON(fiber.Map{"data": list})
}

func (h *Handler) UpdateHolidayList(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var list models.HolidayList
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&list).Error; err != nil {
		h.logWarn("ROUTING", "UpdateHolidayList: Holiday list not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Holiday list not found"})
	}

	if err := bindRecord(c, &list); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	list.TenantID = tenantID
	h.DB.Save(&list)
	h.reloadXML() // time conditions' dialplans and routing rules hold the dates
	return c.JSON(fiber.Map{"data": list})
}

func (h *Handler) DeleteHolidayList(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var list models.HolidayList
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&list).Error; err != nil {
		h.logWarn("ROUTING", "DeleteHolidayList: Holiday list not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Holiday list not found"})
	}

	if used := models.CallRulesUsing(h.DB, tenantID, models.CondHolidayList, list.ID); len(used) > 0 {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "Call handling rules use this list (" + strings.Join(used, ", ") + "). Change them first."})
	}
	h.DB.Delete(&list)
	h.reloadXML() // time conditions' dialplans and routing rules hold the dates
	c.Status(http.StatusNoContent)
	return nil
}

// fetchAndParseICS fetches an ICS file from a URL and extracts holiday dates.
func fetchAndParseICS(url string) ([]models.HolidayDate, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}

	resp, err := egress.Do(req, 30*time.Second)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, err
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	return parseICSEvents(string(body))
}

// parseICSEvents extracts VEVENT entries from ICS content and returns holiday dates.
func parseICSEvents(icsContent string) ([]models.HolidayDate, error) {
	var holidays []models.HolidayDate

	// Match VEVENT blocks: BEGIN:VEVENT...END:VEVENT
	veventRegex := regexp.MustCompile(`(?is:BEGIN:VEVENT.*?END:VEVENT)`)
	events := veventRegex.FindAllString(icsContent, -1)

	for _, event := range events {
		var date, name string

		// Extract DTSTART (event date)
		dtstartRegex := regexp.MustCompile(`(?im)^DTSTART[^:]*:\s*(\d{4})(\d{2})(\d{2})`)
		if match := dtstartRegex.FindStringSubmatch(event); len(match) == 4 {
			date = match[1] + "-" + match[2] + "-" + match[3]
		}

		// Extract SUMMARY (event name/title)
		summaryRegex := regexp.MustCompile(`(?im)^SUMMARY[^:]*:\s*(.+)`)
		if match := summaryRegex.FindStringSubmatch(event); len(match) == 2 {
			name = strings.TrimSpace(match[1])
		}

		if date != "" && name != "" {
			holidays = append(holidays, models.HolidayDate{
				Date: date,
				Name: name,
			})
		}
	}

	return holidays, nil
}

func (h *Handler) SyncHolidayList(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var list models.HolidayList
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&list).Error; err != nil {
		h.logWarn("ROUTING", "SyncHolidayList: Holiday list not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Holiday list not found"})
	}

	if list.ExternalURL == "" {
		h.logWarn("ROUTING", "SyncHolidayList: No external URL configured for this holiday list", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "No external URL configured for this holiday list"})
	}

	holidays, err := fetchAndParseICS(list.ExternalURL)
	if err != nil {
		h.logWarn("ROUTING", "SyncHolidayList: Failed to fetch ICS from URL", h.reqFields(c, nil))
		return c.Status(http.StatusBadGateway).JSON(fiber.Map{"error": "Failed to fetch ICS calendar"})
	}

	datesJSON, err := json.Marshal(holidays)
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to process holiday data"})
	}

	list.Dates = datesJSON
	now := time.Now()
	list.LastSynced = &now
	h.DB.Save(&list)
	h.reloadXML() // time conditions' dialplans and routing rules hold the dates

	return c.JSON(fiber.Map{"message": "Holiday list synced", "data": list})
}

// =====================
// Call Flows
// =====================

func (h *Handler) ListCallFlows(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var flows []models.CallFlow
	h.DB.Where("tenant_id = ?", tenantID).Order("name").Find(&flows)

	return c.JSON(flows)
}

func (h *Handler) CreateCallFlow(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var flow models.CallFlow
	if err := c.BodyParser(&flow); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	flow.TenantID = tenantID
	if err := checkDestinations(h.DB, tenantID, callFlowDestinations(&flow)...); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "" + err.Error()})
	}
	if resp, blocked := rejectNumberConflict(c, h.DB, tenantID, models.LiteralCandidate(models.NumberKindCallFlow, 0, flow.Extension, flow.FeatureCode)); blocked {
		return resp
	}

	if err := h.DB.Create(&flow).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	h.reloadXML()
	return c.Status(http.StatusCreated).JSON(flow)
}

func (h *Handler) GetCallFlow(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var flow models.CallFlow
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&flow).Error; err != nil {
		h.logWarn("ROUTING", "GetCallFlow: Call flow not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Call flow not found"})
	}

	return c.JSON(flow)
}

func (h *Handler) UpdateCallFlow(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var flow models.CallFlow
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&flow).Error; err != nil {
		h.logWarn("ROUTING", "UpdateCallFlow: Call flow not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Call flow not found"})
	}

	before, wasEnabled := []string{flow.Extension, flow.FeatureCode}, flow.Enabled
	if err := bindRecord(c, &flow); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	flow.TenantID = tenantID
	if resp, blocked := h.rejectChangedNumbers(c, tenantID, models.NumberKindCallFlow, flow.ID,
		before, []string{flow.Extension, flow.FeatureCode}, wasEnabled, flow.Enabled); blocked {
		return resp
	}
	if err := checkDestinations(h.DB, tenantID, callFlowDestinations(&flow)...); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "" + err.Error()})
	}
	h.DB.Save(&flow)
	h.reloadXML()
	h.callFlowLamps(&flow)
	return c.JSON(flow)
}

func (h *Handler) DeleteCallFlow(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var flow models.CallFlow
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&flow).Error; err != nil {
		h.logWarn("ROUTING", "DeleteCallFlow: Call flow not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Call flow not found"})
	}

	h.DB.Delete(&flow)
	h.reloadXML()
	c.Status(http.StatusNoContent)
	return nil
}

func (h *Handler) ToggleCallFlow(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var flow models.CallFlow
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&flow).Error; err != nil {
		h.logWarn("ROUTING", "ToggleCallFlow: Call flow not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Call flow not found"})
	}

	// Cycle through states: 0 -> 1 -> 2 -> ... -> 0
	numStates := len(flow.Destinations)
	if numStates > 0 {
		flow.CurrentState = (flow.CurrentState + 1) % numStates
	}

	h.DB.Save(&flow)

	// Return current state label
	stateLabel := ""
	if numStates > 0 && flow.CurrentState < numStates {
		stateLabel = flow.Destinations[flow.CurrentState].Label
	}

	h.reloadXML()
	h.callFlowLamps(&flow)

	return c.JSON(fiber.Map{
		"data":        flow,
		"state_index": flow.CurrentState,
		"state_label": stateLabel,
	})
}

// =====================
// Numbers / DIDs
// =====================

func (h *Handler) ListNumbers(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var numbers []models.Destination
	if err := h.DB.Where("tenant_id = ?", tenantID).Order("destination_number").Find(&numbers).Error; err != nil {
		h.logError("ROUTING", "ListNumbers: Failed to retrieve numbers", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to retrieve numbers"})
	}
	return c.JSON(h.withNumberChoices(c, tenantID, numbers))
}

// withNumberChoices answers with data and what may be added: numbers on the
// provider's trunks, and on which trunks of the tenant's own.
func (h *Handler) withNumberChoices(c *fiber.Ctx, tenantID uint, data interface{}) fiber.Map {
	trunks := []models.Gateway{}
	if limit, _ := models.OwnTrunkLimit(h.DB, tenantID); limit > 0 {
		h.DB.Select("id", "gateway_name").Where("tenant_id = ? AND by_tenant = ?", tenantID, true).Order("gateway_name").Find(&trunks)
	}
	own := make([]fiber.Map, len(trunks))
	for i, t := range trunks {
		own[i] = fiber.Map{"id": t.ID, "name": t.GatewayName}
	}
	skills, err := models.QueueSkills(h.DB, tenantID)
	if err != nil {
		h.logError("ROUTING", "Skills: "+err.Error(), h.reqFields(c, nil))
	}
	return fiber.Map{"data": data, "may_add": h.mayAddNumbers(c, tenantID), "own_trunks": own, "queue_skills": skills,
		"missed_text_defaults": []string{models.DefaultMissedText, models.DefaultMissedTextClosed}}
}

// mayAddNumbers reports whether whoever asks may add and remove a tenant's
// numbers on the provider's trunks.
func (h *Handler) mayAddNumbers(c *fiber.Ctx, tenantID uint) bool {
	return isSystemAdmin(c) || models.MayAddNumbers(h.DB, tenantID)
}

// A pattern takes every number it matches, whoever they are for.
const errNumberPattern = "Only your provider can set a pattern of numbers"

// checkNewNumber says why a tenant can't have a number it adds, with the
// status to answer; "" when it can.
func (h *Handler) checkNewNumber(c *fiber.Ctx, d *models.Destination, tenantID uint) (int, string) {
	if d.OwnTrunkID != nil {
		if code, msg := h.checkOwnTrunk(*d.OwnTrunkID, tenantID); msg != "" {
			return code, msg
		}
	} else if !h.mayAddNumbers(c, tenantID) {
		return http.StatusForbidden, "Your provider adds the numbers on its trunks. Ask them for this one, or pick the trunk of your own it arrives on."
	}
	held, err := models.NumberHolders(h.DB, d.DestinationNumber)
	if err != nil {
		return http.StatusInternalServerError, "Couldn't check the number"
	}
	for _, o := range held {
		switch {
		case o.ID == d.ID:
		case o.TenantID == tenantID:
			return http.StatusConflict, "You already have this number"
		default:
			return http.StatusConflict, "number " + d.DestinationNumber + " belongs to another tenant"
		}
	}
	if isSystemAdmin(c) && d.OwnTrunkID == nil {
		return 0, ""
	}
	spare, err := models.SpareNumber(h.DB, d.DestinationNumber)
	if err != nil {
		return http.StatusInternalServerError, "Couldn't check the number"
	}
	if spare {
		return http.StatusConflict, "This is one of your provider's numbers. Ask them to give it to you."
	}
	return 0, ""
}

func (h *Handler) checkOwnTrunk(id, tenantID uint) (int, string) {
	var n int64
	if err := h.DB.Model(&models.Gateway{}).Where("id = ? AND tenant_id = ? AND by_tenant = ?", id, tenantID, true).Count(&n).Error; err != nil {
		return http.StatusInternalServerError, "Couldn't check the trunk"
	}
	if limit, err := models.OwnTrunkLimit(h.DB, tenantID); err != nil || limit == 0 || n == 0 {
		return http.StatusBadRequest, "Pick one of your own trunks"
	}
	return 0, ""
}

func (h *Handler) CreateNumber(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var number models.Destination
	if err := c.BodyParser(&number); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	number.TenantID = tenantID

	// Typed with a + it's kept as it is; without one it's read the way the
	// tenant's country writes numbers.
	number.DestinationNumber = normalizeToE164In(strings.TrimSpace(number.DestinationNumber), models.TenantCountry(h.DB, tenantID))
	if !strings.HasPrefix(number.DestinationNumber, "+") {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Enter the phone number, with + and the country code"})
	}
	number.ID = 0
	if number.DestinationNumberRegex != "" && !isSystemAdmin(c) {
		return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": errNumberPattern})
	}
	if err := h.checkNumberDestination(c, &number, tenantID); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if code, msg := h.checkNewNumber(c, &number, tenantID); msg != "" {
		return c.Status(code).JSON(fiber.Map{"error": msg})
	}

	if err := h.DB.Create(&number).Error; err != nil {
		h.logError("ROUTING", "CreateNumber: Failed to create number", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create number"})
	}

	h.syncNumbers(c)
	h.reloadXML()
	return c.Status(http.StatusCreated).JSON(number)
}

func (h *Handler) GetNumber(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var number models.Destination
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&number).Error; err != nil {
		h.logWarn("ROUTING", "GetNumber: Number not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Number not found"})
	}

	return c.JSON(h.withNumberChoices(c, tenantID, number))
}

func (h *Handler) UpdateNumber(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var number models.Destination
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&number).Error; err != nil {
		h.logWarn("ROUTING", "UpdateNumber: Number not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Number not found"})
	}

	before, wasTrunk, wasPattern := number.DestinationNumber, number.OwnTrunkID, number.DestinationNumberRegex
	if err := bindRecord(c, &number); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	// A changed number is read as a new one is. One that wasn't changed stays
	// as it was saved.
	if number.DestinationNumber != before {
		number.DestinationNumber = normalizeToE164In(strings.TrimSpace(number.DestinationNumber), models.TenantCountry(h.DB, tenantID))
		if !strings.HasPrefix(number.DestinationNumber, "+") {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Enter the phone number, with + and the country code"})
		}
	}

	if number.DestinationNumberRegex != wasPattern && !isSystemAdmin(c) {
		return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": errNumberPattern})
	}

	number.TenantID = tenantID
	// An older screen that sends only an action string replaces the target.
	if body := c.Body(); strings.Contains(string(body), `"destination_action"`) && !strings.Contains(string(body), `"destination_target"`) {
		number.DestinationTarget = ""
	}
	if err := h.checkNumberDestination(c, &number, tenantID); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	// Another number is a new one. A number of the provider's can't become
	// one of the tenant's own trunk, or the other way round, by the tenant.
	ownBefore, ownNow := wasTrunk != nil, number.OwnTrunkID != nil
	switch {
	case number.DestinationNumber != before && !ownBefore && !h.mayAddNumbers(c, tenantID):
		return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "Your provider manages this number, so it can't be changed to another"})
	case number.DestinationNumber != before:
		if code, msg := h.checkNewNumber(c, &number, tenantID); msg != "" {
			return c.Status(code).JSON(fiber.Map{"error": msg})
		}
	case ownBefore != ownNow && !h.mayAddNumbers(c, tenantID):
		return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "Ask your provider to change whose trunk this number arrives on"})
	case ownNow && (!ownBefore || *wasTrunk != *number.OwnTrunkID):
		if code, msg := h.checkOwnTrunk(*number.OwnTrunkID, tenantID); msg != "" {
			return c.Status(code).JSON(fiber.Map{"error": msg})
		}
	}
	if err := h.DB.Save(&number).Error; err != nil {
		h.logError("ROUTING", "UpdateNumber: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save the number"})
	}
	h.syncNumbers(c)
	h.reloadXML()
	return c.JSON(number)
}

func (h *Handler) DeleteNumber(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var number models.Destination
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&number).Error; err != nil {
		h.logWarn("ROUTING", "DeleteNumber: Number not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Number not found"})
	}

	if number.OwnTrunkID == nil && !h.mayAddNumbers(c, tenantID) {
		return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "Your provider manages this number. Ask them to take it back."})
	}
	if err := h.DB.Delete(&number).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to remove the number"})
	}
	h.syncNumbers(c)
	h.reloadXML()
	c.Status(http.StatusNoContent)
	return nil
}

// =====================
// Default Dial Plans (US/CA)
// =====================

func (h *Handler) CreateDefaultUSCANRoutes(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	// 1. 11-digit dialing (1 + 10 digits) -> E.164 (+1 + 10 digits)
	// Order 9000+ for outbound routes (high priority to not conflict with internal)
	r1 := models.Dialplan{
		TenantID:        &tenantID,
		DialplanName:    "US/CA 11-Digit",
		DialplanContext: "default",
		DialplanOrder:   9000,
		Enabled:         true,
		Continue:        true,
		Details: []models.DialplanDetail{
			{DetailType: "condition", ConditionField: "destination_number", ConditionExpression: "^1(\\d{10})$", ConditionBreak: "on-false", DetailOrder: 10},
			{DetailType: "action", ActionApplication: "set", ActionData: "effective_caller_id_number=+${effective_caller_id_number}", DetailOrder: 20},
			{DetailType: "action", ActionApplication: "bridge", ActionData: "sofia/gateway/${default_gateway}/+1$1", DetailOrder: 30},
		},
	}

	// 2. 10-digit dialing (10 digits) -> E.164 (+1 + 10 digits)
	r2 := models.Dialplan{
		TenantID:        &tenantID,
		DialplanName:    "US/CA 10-Digit",
		DialplanContext: "default",
		DialplanOrder:   9010,
		Enabled:         true,
		Continue:        true,
		Details: []models.DialplanDetail{
			{DetailType: "condition", ConditionField: "destination_number", ConditionExpression: "^(\\d{10})$", ConditionBreak: "on-false", DetailOrder: 10},
			{DetailType: "action", ActionApplication: "set", ActionData: "effective_caller_id_number=+${effective_caller_id_number}", DetailOrder: 20},
			{DetailType: "action", ActionApplication: "bridge", ActionData: "sofia/gateway/${default_gateway}/+1$1", DetailOrder: 30},
		},
	}

	// 3. Emergency 911 - Order 100 (highest priority)
	r3 := models.Dialplan{
		TenantID:        &tenantID,
		DialplanName:    "Emergency 911",
		DialplanContext: "default",
		DialplanOrder:   100,
		Enabled:         true,
		Continue:        false,
		Details: []models.DialplanDetail{
			{DetailType: "condition", ConditionField: "destination_number", ConditionExpression: "^911$", ConditionBreak: "on-false", DetailOrder: 10},
			{DetailType: "action", ActionApplication: "bridge", ActionData: "sofia/gateway/${emergency_gateway}/911", DetailOrder: 20},
		},
	}

	h.DB.Create(&r1)
	h.DB.Create(&r2)
	h.DB.Create(&r3)

	return c.Status(http.StatusCreated).JSON(fiber.Map{"message": "Default routes created"})
}

// =====================
// Call Blocks (Blocked Callers)
// =====================

func (h *Handler) ListCallBlocks(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var blocks []models.CallBlock
	if err := h.DB.Where("tenant_id = ?", tenantID).Order("created_at DESC").Find(&blocks).Error; err != nil {
		h.logError("ROUTING", "ListCallBlocks: Failed to retrieve call blocks", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to retrieve call blocks"})
	}

	// The provider's list stops this tenant's calls too: say there is one.
	var provider int64
	h.DB.Model(&models.ProviderBlock{}).Where("enabled = ?", true).Count(&provider)
	return c.JSON(fiber.Map{"data": blocks, "provider_blocks": provider > 0})
}

// callBlockInput is a rule as the API takes it. Fields left out keep their
// value on an update, and take their default on a new rule.
type callBlockInput struct {
	Direction *string `json:"direction"`
	Number    *string `json:"number"`
	MatchType *string `json:"match_type"`
	Action    *string `json:"action"`
	Enabled   *bool   `json:"enabled"`
	Notes     *string `json:"notes"`
}

func (in callBlockInput) apply(b *models.CallBlock) {
	set := func(to *string, from *string) {
		if from != nil {
			*to = *from
		}
	}
	set(&b.Direction, in.Direction)
	set(&b.Number, in.Number)
	set(&b.MatchType, in.MatchType)
	set(&b.Action, in.Action)
	if in.Notes != nil {
		b.Notes = strings.TrimSpace(*in.Notes)
	}
	if in.Enabled != nil {
		b.Enabled = *in.Enabled
	}
}

// sameCallBlock finds another rule of the tenant's for the same numbers.
func sameCallBlock(db *gorm.DB, b *models.CallBlock) bool {
	var n int64
	db.Model(&models.CallBlock{}).Where("tenant_id = ? AND id <> ? AND match_type = ? AND number = ?",
		b.TenantID, b.ID, b.MatchType, b.Number).Count(&n)
	return n > 0
}

// createCallBlock stores a cleaned rule. A new row takes the column's
// default for false, so one that starts off is turned off after.
func createCallBlock(db *gorm.DB, b *models.CallBlock) error {
	enabled := b.Enabled
	if err := db.Create(b).Error; err != nil {
		return err
	}
	if !enabled {
		b.Enabled = false
		return db.Model(b).Update("enabled", false).Error
	}
	return nil
}

const errCallBlockExists = "There's already a rule for that number"

func (h *Handler) CreateCallBlock(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var in callBlockInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	block := models.CallBlock{TenantID: tenantID, Enabled: true}
	in.apply(&block)
	if err := block.Clean(models.TenantCountry(h.DB, tenantID)); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": sentence(err)})
	}
	if sameCallBlock(h.DB, &block) {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": errCallBlockExists})
	}
	if err := createCallBlock(h.DB, &block); err != nil {
		h.logError("ROUTING", "CreateCallBlock: Failed to create call block", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create call block"})
	}
	h.flushXMLCache()

	return c.Status(http.StatusCreated).JSON(fiber.Map{"message": "Call block created", "data": block})
}

// maxCallBlockImport is the most numbers one import takes.
const maxCallBlockImport = 1000

// ImportCallBlocks adds a rule for each number. Numbers it can't add are
// returned with the reason; the rest go in.
func (h *Handler) ImportCallBlocks(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var in struct {
		Numbers   []string `json:"numbers"`
		Direction string   `json:"direction"`
		Action    string   `json:"action"`
		Notes     string   `json:"notes"`
	}
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if len(in.Numbers) > maxCallBlockImport {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": fmt.Sprintf("Import up to %d numbers at a time", maxCallBlockImport)})
	}
	country := models.TenantCountry(h.DB, tenantID)
	added := 0
	skipped := []fiber.Map{}
	for _, n := range in.Numbers {
		if n = strings.TrimSpace(n); n == "" {
			continue
		}
		block := models.CallBlock{TenantID: tenantID, Number: n, Direction: in.Direction,
			Action: in.Action, Notes: strings.TrimSpace(in.Notes), Enabled: true}
		skip := func(why string) { skipped = append(skipped, fiber.Map{"number": n, "error": why}) }
		if err := block.Clean(country); err != nil {
			skip(sentence(err))
		} else if sameCallBlock(h.DB, &block) {
			skip(errCallBlockExists)
		} else if err := createCallBlock(h.DB, &block); err != nil {
			h.logError("ROUTING", "ImportCallBlocks: Failed to create call block", h.reqFields(c, nil))
			skip("Couldn't be saved")
		} else {
			added++
		}
	}
	h.flushXMLCache()
	return c.JSON(fiber.Map{"data": fiber.Map{"added": added, "skipped": skipped}})
}

// sentence is an error's text as the UI shows it.
func sentence(err error) string {
	s := err.Error()
	return strings.ToUpper(s[:1]) + s[1:]
}

func (h *Handler) UpdateCallBlock(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id := c.Params("id")

	var block models.CallBlock
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&block).Error; err != nil {
		h.logWarn("ROUTING", "UpdateCallBlock: Call block not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Call block not found"})
	}

	var in callBlockInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	in.apply(&block)
	if err := block.Clean(models.TenantCountry(h.DB, tenantID)); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": sentence(err)})
	}
	if sameCallBlock(h.DB, &block) {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": errCallBlockExists})
	}

	// Not hits: a call may be counted meanwhile.
	if err := h.DB.Omit("hits", "last_hit_at").Save(&block).Error; err != nil {
		h.logError("ROUTING", "UpdateCallBlock: Failed to update call block", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update call block"})
	}
	h.flushXMLCache()

	return c.JSON(fiber.Map{"message": "Call block updated", "data": block})
}

func (h *Handler) DeleteCallBlock(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id := c.Params("id")

	result := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).Delete(&models.CallBlock{})
	if result.Error != nil {
		h.logError("ROUTING", "DeleteCallBlock: Failed to delete call block", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete call block"})
	}

	if result.RowsAffected == 0 {
		h.logWarn("ROUTING", "DeleteCallBlock: Call block not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Call block not found"})
	}

	h.flushXMLCache()
	return c.JSON(fiber.Map{"message": "Call block deleted"})
}

// checkNumberDestination stores a number's route as type + target and checks
// it: the target must exist in the tenant, and a custom action must pass the
// dialplan guard.
func (h *Handler) checkNumberDestination(c *fiber.Ctx, number *models.Destination, tenantID uint) error {
	models.NormalizeDestination(number)
	number.AlertInfo = strings.TrimSpace(number.AlertInfo)
	if err := models.CheckRingTone(number.AlertInfo); err != nil {
		return err
	}
	if err := models.CleanCallerRules(h.DB, tenantID, number.CallerRules); err != nil {
		return err
	}
	if err := number.QueueWants.Check(h.DB, tenantID); err != nil {
		return err
	}
	if number.DestinationType == models.DestFaxBox {
		number.ReturnHours = 0
		number.MissedTextOn = false
	}
	if err := number.CheckReturning(h.DB, tenantID); err != nil {
		return err
	}
	if err := number.CheckMissedText(h.DB, tenantID); err != nil {
		return err
	}
	// Fax detection: off for a number that already goes to a fax box.
	if id := number.FaxDetectBoxID; id != nil {
		switch {
		case *id == 0 || number.DestinationType == models.DestFaxBox:
			number.FaxDetectBoxID = nil
		default:
			if _, ok := models.FaxBoxByID(h.DB, tenantID, *id); !ok {
				return fmt.Errorf("fax box for fax detection not found")
			}
		}
	}
	switch number.DestinationType {
	case models.DestCustom:
		if strings.TrimSpace(number.DestinationAction) == "" {
			return fmt.Errorf("custom destination needs a dialplan action")
		}
		return h.guardDestinationAction(c, number.DestinationAction, tenantID)
	case models.DestRingGroup, models.DestQueue, models.DestIVR, models.DestTimeCondition,
		models.DestConference, models.DestCallFlow, models.DestBridge:
		if _, ok := models.ResolveDestinationExtension(h.DB, tenantID, number.DestinationType, number.DestinationTarget); !ok {
			return fmt.Errorf("%s %q not found", strings.ReplaceAll(number.DestinationType, "_", " "), number.DestinationTarget)
		}
	case models.DestExtension:
		if _, ok := models.ResolveDestinationExtension(h.DB, tenantID, models.DestExtension, number.DestinationTarget); !ok {
			return fmt.Errorf("extension %q not found", number.DestinationTarget)
		}
	case models.DestVoicemail:
		// A shared mailbox has no extension of its own.
		var n int64
		h.DB.Model(&models.VoicemailBox{}).Where("tenant_id = ? AND extension = ?", tenantID, number.DestinationTarget).Count(&n)
		if n == 0 {
			h.DB.Model(&models.Extension{}).Where("tenant_id = ? AND extension = ?", tenantID, number.DestinationTarget).Count(&n)
		}
		if n == 0 {
			return fmt.Errorf("mailbox %q not found", number.DestinationTarget)
		}
	}
	return nil
}
