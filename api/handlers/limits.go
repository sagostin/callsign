package handlers

import (
	"net/http"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// writeLimitError sends the plan-limit response:
// 403 {"error": msg, "code": "limit_reached", "resource": ..., "limit": N}.
func writeLimitError(c *fiber.Ctx, le *models.LimitError) error {
	return c.Status(http.StatusForbidden).JSON(fiber.Map{
		"error":    le.Error(),
		"code":     "limit_reached",
		"resource": le.Resource,
		"limit":    le.Limit,
	})
}

// enforceLimit checks that tenantID may add `adding` more of resource.
// When it may not (or the check fails), it writes the response and returns
// blocked=true; the caller returns resp. Use it before creating anything.
//
//	if resp, blocked := enforceLimit(c, db, tenantID, models.LimitQueues, 1); blocked {
//		return resp
//	}
func enforceLimit(c *fiber.Ctx, db *gorm.DB, tenantID uint, resource models.LimitResource, adding int) (resp error, blocked bool) {
	err := models.CheckTenantLimit(db, tenantID, resource, adding)
	if err == nil {
		return nil, false
	}
	if le, ok := models.AsLimitError(err); ok {
		log.WithFields(log.Fields{"tenant_id": tenantID, "resource": resource, "limit": le.Limit, "used": le.Used, "path": c.Path()}).
			Info("plan limit reached")
		return writeLimitError(c, le), true
	}
	log.WithError(err).WithFields(log.Fields{"tenant_id": tenantID, "resource": resource}).Error("plan limit check failed")
	return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to check plan limits"}), true
}

// GetTenantUsage returns the current tenant's usage of each plan-limited
// resource: {"data": [{resource, label, used, limit}]}; limit -1 = unlimited.
func (h *Handler) GetTenantUsage(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	if tenantID == 0 {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Tenant context required"})
	}
	usage, err := models.TenantUsage(h.DB, tenantID)
	if err != nil {
		h.logError("API", "GetTenantUsage: failed to load usage", h.reqFields(c, map[string]interface{}{"error": err.Error()}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to load usage"})
	}
	if h.ESLManager != nil {
		if n, ok := models.LinesInUse(h.ESLManager.API, tenantID); ok {
			usage = append(usage, models.LimitUsage{Resource: "outside_lines", Label: "outside calls right now", Used: n, Limit: models.MaxLines(h.DB, tenantID)})
		}
	}
	if tr := h.transcriptionUsage(tenantID); tr != nil {
		usage = append(usage, *tr)
	}
	if sm := h.summaryUsage(tenantID); sm != nil {
		usage = append(usage, *sm)
	}
	if sp := h.spokenUsage(tenantID); sp != nil {
		usage = append(usage, *sp)
	}
	return c.JSON(fiber.Map{"data": usage})
}
