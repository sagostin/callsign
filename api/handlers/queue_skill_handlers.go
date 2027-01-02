package handlers

import (
	"errors"
	"net/http"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// GetQueueSkills lists the tenant's skills with the people who have them.
// GET /api/queues/skills
func (h *Handler) GetQueueSkills(c *fiber.Ctx) error {
	list, err := models.QueueSkills(h.DB, middleware.GetTenantID(c))
	if err != nil {
		h.logError("API", "GetQueueSkills: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't load the skills"})
	}
	return c.JSON(fiber.Map{"data": list})
}

// SaveQueueSkills replaces the list. Queues follow it at once, and callers who
// wait for a skill keep their place. PUT /api/queues/skills
func (h *Handler) SaveQueueSkills(c *fiber.Ctx) error {
	var in struct {
		Skills []models.QueueSkill `json:"skills"`
	}
	if err := c.BodyParser(&in); err != nil || in.Skills == nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "skills must be a list"})
	}
	tenantID := middleware.GetTenantID(c)
	if err := models.SaveQueueSkills(h.DB, tenantID, in.Skills); err != nil {
		var problem models.SkillProblem
		if errors.As(err, &problem) {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": problem.Error()})
		}
		h.logError("API", "SaveQueueSkills: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't save the skills"})
	}
	h.reloadCallcenter()
	h.syncTenantSkills(tenantID)
	return h.GetQueueSkills(c)
}
