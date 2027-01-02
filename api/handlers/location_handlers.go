package handlers

import (
	"callsign/middleware"
	"callsign/models"
	"net/http"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// =====================
// E911 Location Management
// =====================

// ListLocations returns all E911 locations for the current tenant
func (h *Handler) ListLocations(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var locations []models.Location
	if err := h.DB.Preload("SystemNumber").Where("tenant_id = ?", tenantID).Order("is_default DESC, name ASC").Find(&locations).Error; err != nil {
		h.logError("LOCATION", "ListLocations: Failed to retrieve locations", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to retrieve locations"})
	}

	return c.JSON(locations)
}

// locationInput is a location as the API takes it. Fields left out keep
// their value on an update.
type locationInput struct {
	Name      *string `json:"name"`
	Address1  *string `json:"address1"`
	Address2  *string `json:"address2"`
	City      *string `json:"city"`
	State     *string `json:"state"`
	ZipCode   *string `json:"zip_code"`
	Country   *string `json:"country"`
	CallerID  *string `json:"caller_id"`
	Notes     *string `json:"notes"`
	IsDefault *bool   `json:"is_default"`
	// SystemNumberID links one of the tenant's numbers, which wins over
	// CallerID; 0 removes the link.
	SystemNumberID *uint `json:"system_number_id"`
}

// applyLocation checks the input and puts it on l; it returns what is wrong, or "".
func (h *Handler) applyLocation(l *models.Location, in locationInput) string {
	for to, from := range map[*string]*string{&l.Name: in.Name, &l.Address1: in.Address1, &l.Address2: in.Address2, &l.City: in.City,
		&l.State: in.State, &l.ZipCode: in.ZipCode, &l.Country: in.Country, &l.CallerID: in.CallerID, &l.Notes: in.Notes} {
		*to = strings.TrimSpace(derefOr(from, *to))
	}
	l.CallerID = models.TenantCountry(h.DB, l.TenantID).ToE164(l.CallerID)
	l.IsDefault = derefOr(in.IsDefault, l.IsDefault)
	if in.SystemNumberID != nil {
		l.SystemNumber, l.SystemNumberID = nil, in.SystemNumberID
		if *in.SystemNumberID == 0 {
			l.SystemNumberID = nil
		}
		if !h.tenantRow(&models.SystemNumber{}, l.SystemNumberID, l.TenantID, false) {
			return "Number not found"
		}
	}
	switch {
	case l.Name == "":
		return "Enter a name"
	case l.Address1 == "" || l.City == "":
		return "Enter a street address and city: emergency services are sent there"
	case !models.ValidCallerIDNumber(l.CallerID):
		return "The callback number must be digits, optionally starting with +"
	}
	return ""
}

// saveLocation stores l. A tenant's first location is its default, and
// there is only ever one default.
func (h *Handler) saveLocation(l *models.Location) error {
	return h.DB.Transaction(func(tx *gorm.DB) error {
		others := tx.Model(&models.Location{}).Where("tenant_id = ? AND id <> ? AND is_default = ?", l.TenantID, l.ID, true)
		if l.IsDefault {
			if err := others.Update("is_default", false).Error; err != nil {
				return err
			}
		} else {
			var n int64
			others.Count(&n)
			l.IsDefault = n == 0
		}
		return tx.Omit("SystemNumber").Save(l).Error
	})
}

// CreateLocation creates a new E911 location
func (h *Handler) CreateLocation(c *fiber.Ctx) error {
	var in locationInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	location := models.Location{TenantID: middleware.GetTenantID(c), Country: "US"}
	if msg := h.applyLocation(&location, in); msg != "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	if err := h.saveLocation(&location); err != nil {
		h.logError("LOCATION", "CreateLocation: Failed to create location", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create location"})
	}
	h.flushTenantDirectory(location.TenantID) // E911 callback numbers
	h.flushXMLCache()                         // emergency routes
	return c.Status(http.StatusCreated).JSON(location)
}

// GetLocation returns a specific E911 location
func (h *Handler) GetLocation(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, err := strconv.ParseUint(c.Params("id"), 10, 64)
	if err != nil {
		h.logWarn("LOCATION", "GetLocation: Invalid location ID", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid location ID"})
	}

	var location models.Location
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&location).Error; err != nil {
		h.logWarn("LOCATION", "GetLocation: Location not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Location not found"})
	}

	return c.JSON(location)
}

// UpdateLocation updates an existing E911 location
func (h *Handler) UpdateLocation(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, err := strconv.ParseUint(c.Params("id"), 10, 64)
	if err != nil {
		h.logWarn("LOCATION", "UpdateLocation: Invalid location ID", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid location ID"})
	}

	var existing models.Location
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&existing).Error; err != nil {
		h.logWarn("LOCATION", "UpdateLocation: Location not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Location not found"})
	}

	var in locationInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	if msg := h.applyLocation(&existing, in); msg != "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	if err := h.saveLocation(&existing); err != nil {
		h.logError("LOCATION", "UpdateLocation: Failed to update location", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update location"})
	}
	h.flushTenantDirectory(tenantID) // E911 callback numbers
	h.flushXMLCache()                // emergency routes
	return c.JSON(existing)
}

// DeleteLocation deletes an E911 location
func (h *Handler) DeleteLocation(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, err := strconv.ParseUint(c.Params("id"), 10, 64)
	if err != nil {
		h.logWarn("LOCATION", "DeleteLocation: Invalid location ID", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid location ID"})
	}

	result := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).Delete(&models.Location{})
	if result.RowsAffected == 0 {
		h.logWarn("LOCATION", "DeleteLocation: Location not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Location not found"})
	}

	// Its extensions, sites and profiles go back to the default location.
	h.DB.Model(&models.ExtensionProfile{}).Where("tenant_id = ? AND location_id = ?", tenantID, id).Update("location_id", nil)
	h.DB.Model(&models.Extension{}).Where("tenant_id = ? AND location_id = ?", tenantID, id).Update("location_id", nil)
	h.DB.Model(&models.Site{}).Where("tenant_id = ? AND location_id = ?", tenantID, id).Update("location_id", nil)
	h.DB.Where("location_id = ?", id).Delete(&models.EmergencyRoute{})
	h.flushTenantDirectory(middleware.GetTenantID(c)) // E911 callback numbers
	h.flushXMLCache()                                 // emergency routes
	return c.JSON(fiber.Map{"message": "Location deleted"})
}
