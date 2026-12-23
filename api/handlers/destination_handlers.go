package handlers

import (
	"callsign/middleware"
	"callsign/models"
	"net/http"
	"strings"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// GetDestinations lists what the tenant's calls can be sent to: the types
// its modules allow, each with its items. Every destination picker uses it.
// GET /api/destinations
func (h *Handler) GetDestinations(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	if tenantID == 0 {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "No tenant selected"})
	}
	return c.JSON(fiber.Map{"data": models.DestinationChoices(h.DB, tenantID)})
}

// GetDestinationUsage lists what routes to an item.
// GET /api/destinations/usage?type=queue&target=8000
func (h *Handler) GetDestinationUsage(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	if tenantID == 0 {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "No tenant selected"})
	}
	typ, target := c.Query("type"), strings.TrimSpace(c.Query("target"))
	if _, ok := models.LookupDestinationType(typ); !ok || target == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "type and target are required"})
	}
	uses := models.DestinationUsage(h.DB, tenantID, typ, target)
	if uses == nil {
		uses = []models.DestinationUse{}
	}
	return c.JSON(fiber.Map{"data": uses})
}

// GetCallMap returns the tenant's routing as a graph: its numbers, what
// their calls can reach and why. The Call Flows page draws it.
// GET /api/call-map
func (h *Handler) GetCallMap(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	if tenantID == 0 {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "No tenant selected"})
	}
	m, err := models.BuildCallMap(h.DB, tenantID, models.SwitchNow())
	if err != nil {
		h.logError("ROUTING", "GetCallMap: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to work out the call map"})
	}
	return c.JSON(fiber.Map{"data": m})
}

// checkDestinations validates (type, target) pairs before a save.
func checkDestinations(db *gorm.DB, tenantID uint, pairs ...[2]string) error {
	for _, p := range pairs {
		if err := models.ValidateDestination(db, tenantID, p[0], p[1]); err != nil {
			return err
		}
	}
	return nil
}

// timeConditionDestinations are a time condition's three destinations.
func timeConditionDestinations(tc *models.TimeCondition) [][2]string {
	return [][2]string{
		{tc.MatchDestType, tc.MatchDestValue},
		{tc.NoMatchDestType, tc.NoMatchDestValue},
		{tc.HolidayDestType, tc.HolidayDestValue},
	}
}

func callFlowDestinations(f *models.CallFlow) [][2]string {
	var out [][2]string
	for _, d := range f.Destinations {
		out = append(out, [2]string{d.DestType, d.DestValue})
	}
	return out
}
