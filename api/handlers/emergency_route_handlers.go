package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// Emergency routes (models/emergency_routes.go): the provider sets them,
// and tenants see whether their emergency calls go anywhere.

// maxEmergencyTrunks is the most trunks one emergency route lists.
const maxEmergencyTrunks = 5

// ListEmergencyRoutes: GET /api/system/emergency-routes. The routes, and
// what can be chosen for one.
func (h *Handler) ListEmergencyRoutes(c *fiber.Ctx) error {
	routes := []models.EmergencyRoute{}
	var trunks []models.Gateway
	var tenants []models.Tenant
	var locs []models.Location
	if err := errors.Join(
		h.DB.Order("CASE WHEN tenant_id IS NOT NULL THEN 2 WHEN country <> '' THEN 1 ELSE 0 END, country, tenant_id, location_id IS NOT NULL, id").Find(&routes).Error,
		h.DB.Select("id", "gateway_name", "enabled", "tenant_id").Where("by_tenant = ?", false).Order("gateway_name").Find(&trunks).Error,
		h.DB.Select("id", "name").Order("name").Find(&tenants).Error,
		h.DB.Select("id", "name", "tenant_id").Order("name").Find(&locs).Error,
	); err != nil {
		h.logError("ROUTING", "ListEmergencyRoutes: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't load the emergency routes"})
	}
	type named struct {
		ID       uint   `json:"id"`
		Name     string `json:"name"`
		TenantID *uint  `json:"tenant_id,omitempty"`
		Enabled  bool   `json:"enabled"`
	}
	trunkList, tenantList, locList := []named{}, []named{}, []named{}
	for _, g := range trunks {
		trunkList = append(trunkList, named{g.ID, g.GatewayName, g.TenantID, g.Enabled})
	}
	for _, t := range tenants {
		tenantList = append(tenantList, named{ID: t.ID, Name: t.Name, Enabled: true})
	}
	for _, l := range locs {
		id := l.TenantID
		locList = append(locList, named{l.ID, l.Name, &id, true})
	}
	return c.JSON(fiber.Map{"data": routes, "trunks": trunkList, "tenants": tenantList, "locations": locList, "countries": models.KnownCountries()})
}

// CheckEmergencyRoutes: GET /api/system/emergency-routes/check. Where each
// tenant's emergency calls would go now.
func (h *Handler) CheckEmergencyRoutes(c *fiber.Ctx) error {
	var tenants []models.Tenant
	if err := h.DB.Select("id", "name").Where("enabled = ?", true).Order("name").Find(&tenants).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't load the tenants"})
	}
	type row struct {
		ID     uint                    `json:"id"`
		Name   string                  `json:"name"`
		Gaps   []string                `json:"gaps"`
		Places []models.EmergencyPlace `json:"places"`
	}
	rows := []row{}
	for _, t := range tenants {
		places, err := models.EmergencyPlaces(h.DB, t.ID)
		if err != nil {
			h.logError("ROUTING", "CheckEmergencyRoutes: "+err.Error(), h.reqFields(c, nil))
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't check " + t.Name})
		}
		rows = append(rows, row{t.ID, t.Name, append([]string{}, models.EmergencyGaps(places)...), places})
	}
	return c.JSON(fiber.Map{"data": rows})
}

// GetEmergencyRouting: GET /api/tenant/emergency-routing. Whether calls to
// emergency numbers go out from each of the tenant's locations. Which
// trunks carry them is the provider's business.
func (h *Handler) GetEmergencyRouting(c *fiber.Ctx) error {
	places, err := models.EmergencyPlaces(h.DB, middleware.GetTenantID(c))
	if err != nil {
		h.logError("ROUTING", "GetEmergencyRouting: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't check the emergency numbers"})
	}
	for i := range places {
		for j := range places[i].Numbers {
			places[i].Numbers[j].Route, places[i].Numbers[j].Trunks = "", nil
		}
	}
	return c.JSON(fiber.Map{"data": places})
}

type emergencyRouteInput struct {
	Country    string `json:"country"`
	TenantID   uint   `json:"tenant_id"`
	LocationID uint   `json:"location_id"`
	GatewayIDs []uint `json:"gateway_ids"`
}

// SaveEmergencyRoute creates a route (POST), or replaces one (PUT /:id).
func (h *Handler) SaveEmergencyRoute(c *fiber.Ctx) error {
	bad := func(code int, format string, args ...interface{}) error {
		return c.Status(code).JSON(fiber.Map{"error": fmt.Sprintf(format, args...)})
	}
	var in emergencyRouteInput
	if err := c.BodyParser(&in); err != nil {
		return bad(http.StatusBadRequest, "Invalid request payload")
	}
	var route models.EmergencyRoute
	status := http.StatusCreated
	if p := c.Params("id"); p != "" {
		id, _ := strconv.ParseUint(p, 10, 32)
		if h.DB.Where("id = ?", id).First(&route).Error != nil {
			return bad(http.StatusNotFound, "Emergency route not found")
		}
		status = http.StatusOK
	}

	route.Country, route.TenantID, route.LocationID = strings.ToUpper(strings.TrimSpace(in.Country)), nil, nil
	switch {
	case in.LocationID != 0 && in.TenantID == 0:
		return bad(http.StatusBadRequest, "Pick the location's tenant")
	case in.TenantID != 0:
		route.Country, route.TenantID = "", &in.TenantID
		if h.DB.Select("id").First(&models.Tenant{}, in.TenantID).Error != nil {
			return bad(http.StatusBadRequest, "That tenant doesn't exist")
		}
		if in.LocationID != 0 {
			route.LocationID = &in.LocationID
			if !h.tenantRow(&models.Location{}, route.LocationID, in.TenantID, false) {
				return bad(http.StatusBadRequest, "That location isn't one of the tenant's")
			}
		}
	case route.Country != "" && !models.KnownCountry(route.Country):
		return bad(http.StatusBadRequest, "Unknown country %q", route.Country)
	}

	route.GatewayIDs = []uint{}
	seen := map[uint]bool{}
	for _, id := range in.GatewayIDs {
		if seen[id] {
			return bad(http.StatusBadRequest, "Each trunk can be listed once")
		}
		seen[id] = true
		var g models.Gateway
		if id == 0 || h.DB.Select("id", "gateway_name", "tenant_id", "by_tenant").First(&g, id).Error != nil {
			return bad(http.StatusBadRequest, "That trunk doesn't exist")
		}
		if g.TenantID != nil && (route.TenantID == nil || *g.TenantID != *route.TenantID) {
			return bad(http.StatusBadRequest, "%s belongs to one tenant, so other tenants' calls can't use it", g.GatewayName)
		}
		if g.ByTenant {
			return bad(http.StatusBadRequest, "The tenant looks after %s and can change it at any time, so emergency calls can't go out on it", g.GatewayName)
		}
		route.GatewayIDs = append(route.GatewayIDs, id)
	}
	if len(route.GatewayIDs) == 0 {
		return bad(http.StatusBadRequest, "Pick the trunk emergency calls go out on")
	}
	if len(route.GatewayIDs) > maxEmergencyTrunks {
		return bad(http.StatusBadRequest, "Up to %d trunks", maxEmergencyTrunks)
	}

	route.SetScope()
	var other models.EmergencyRoute
	switch err := h.DB.Where("scope = ? AND id <> ?", route.Scope, route.ID).First(&other).Error; {
	case err == nil:
		return bad(http.StatusConflict, "There's already an emergency route for that. Change it instead")
	case !errors.Is(err, gorm.ErrRecordNotFound):
		return bad(http.StatusInternalServerError, "Couldn't save the emergency route")
	}
	if err := h.DB.Save(&route).Error; err != nil {
		h.logError("ROUTING", "SaveEmergencyRoute: "+err.Error(), h.reqFields(c, nil))
		return bad(http.StatusInternalServerError, "Couldn't save the emergency route")
	}
	h.flushXMLCache()
	h.logInfo("ROUTING", "Emergency route saved", h.reqFields(c, map[string]interface{}{"scope": route.Scope, "gateways": route.GatewayIDs}))
	return c.Status(status).JSON(fiber.Map{"data": route})
}

func (h *Handler) DeleteEmergencyRoute(c *fiber.Ctx) error {
	id, _ := strconv.ParseUint(c.Params("id"), 10, 32)
	if h.DB.Where("id = ?", id).Delete(&models.EmergencyRoute{}).RowsAffected == 0 {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Emergency route not found"})
	}
	h.flushXMLCache()
	h.logInfo("ROUTING", "Emergency route deleted", h.reqFields(c, map[string]interface{}{"route_id": id}))
	return c.JSON(fiber.Map{"message": "Emergency route deleted"})
}
