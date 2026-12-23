package handlers

import (
	_ "embed"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

//go:embed openapi/v1.json
var v1OpenAPI []byte

// V1OpenAPI serves the public API's OpenAPI description (no key needed).
// GET /api/v1/openapi.json
func (h *Handler) V1OpenAPI(c *fiber.Ctx) error {
	c.Set("Content-Type", "application/json")
	c.Set("Cache-Control", "public, max-age=300")
	return c.Send(v1OpenAPI)
}

// V1RequireModule is RequireModule for the public API: a problem answer.
func (h *Handler) V1RequireModule(key models.ModuleKey) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if models.ModuleEnabled(h.DB, middleware.GetTenantID(c), key) {
			return c.Next()
		}
		label := string(key)
		if def, ok := models.LookupModule(key); ok {
			label = def.Label
		}
		return middleware.Problem(c, 403, "module_disabled", label+" is turned off for this tenant")
	}
}

// V1NotFound answers unknown public API paths.
func (h *Handler) V1NotFound(c *fiber.Ctx) error {
	return middleware.Problem(c, 404, "not_found", "No such endpoint; see /api/v1/openapi.json")
}
