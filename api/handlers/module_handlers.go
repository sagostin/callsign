package handlers

import (
	"errors"
	"net/http"
	"strconv"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// RequireModule rejects requests for a tenant that has the module turned
// off, so a page or client that still calls the API gets a clear answer.
func (h *Handler) RequireModule(key models.ModuleKey) fiber.Handler {
	return func(c *fiber.Ctx) error {
		tenantID := middleware.GetTenantID(c)
		if tenantID == 0 || models.ModuleEnabled(h.DB, tenantID, key) {
			return c.Next()
		}
		label := string(key)
		if def, ok := models.LookupModule(key); ok {
			label = def.Label
		}
		return c.Status(http.StatusForbidden).JSON(fiber.Map{
			"error":  label + " is turned off for this tenant",
			"code":   "module_disabled",
			"module": key,
		})
	}
}

// ListTenantModules returns each capability module's resolved state for the
// current tenant (any tenant user: the UI uses it to hide pages).
func (h *Handler) ListTenantModules(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	modules, err := models.TenantModules(h.DB, tenantID)
	if err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Tenant not found"})
	}
	return c.JSON(fiber.Map{"data": modules})
}

type moduleStateRequest struct {
	// Enabled true/false sets an override; null returns to inheriting.
	Enabled *bool `json:"enabled"`
}

// SetTenantModule sets or clears the tenant's override for one module.
func (h *Handler) SetTenantModule(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	var req moduleStateRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	key := models.ModuleKey(c.Params("key"))
	if err := models.SetTenantModule(h.DB, tenantID, key, req.Enabled); err != nil {
		switch {
		case errors.Is(err, models.ErrUnknownModule):
			return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
		case errors.Is(err, models.ErrModuleNotAllowed):
			return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": err.Error(), "code": "module_not_in_plan"})
		}
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	h.reloadXML()
	if key == models.ModuleSoftphone {
		h.refreshExtensionEndpoints(tenantID, nil)
	}
	modules, _ := models.TenantModules(h.DB, tenantID)
	return c.JSON(fiber.Map{"data": modules})
}

// ListFeatureFunctions returns the typed feature-code functions and their
// option schemas, so the UI can render each code's options as a form.
func (h *Handler) ListFeatureFunctions(c *fiber.Ctx) error {
	return c.JSON(fiber.Map{"data": models.FeatureFunctions()})
}

// GetProfileModules returns a plan's module settings (null = not set) and
// the registry, for the system admin's plan editor.
func (h *Handler) GetProfileModules(c *fiber.Ctx) error {
	id, err := strconv.ParseUint(c.Params("id"), 10, 64)
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "invalid id"})
	}
	var profile models.TenantProfile
	if err := h.DB.First(&profile, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Profile not found"})
	}
	values, err := models.ProfileModules(h.DB, profile.ID)
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"data": fiber.Map{"modules": models.Modules(), "values": values}})
}

// SetProfileModule sets or clears a plan's value for one module. Setting it
// to false removes the module from every tenant on the plan.
func (h *Handler) SetProfileModule(c *fiber.Ctx) error {
	id, err := strconv.ParseUint(c.Params("id"), 10, 64)
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "invalid id"})
	}
	var profile models.TenantProfile
	if err := h.DB.First(&profile, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Profile not found"})
	}
	var req moduleStateRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if err := models.SetProfileModule(h.DB, profile.ID, models.ModuleKey(c.Params("key")), req.Enabled); err != nil {
		if errors.Is(err, models.ErrUnknownModule) {
			return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
		}
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	h.reloadXML()
	values, _ := models.ProfileModules(h.DB, profile.ID)
	return c.JSON(fiber.Map{"data": fiber.Map{"modules": models.Modules(), "values": values}})
}
