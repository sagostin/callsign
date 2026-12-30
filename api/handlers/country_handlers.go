package handlers

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"callsign/models"
)

// Countries a system admin adds, and emergency numbers added to built-in
// ones: /api/system/countries.

func (h *Handler) ListCountries(c *fiber.Ctx) error {
	views, err := models.CountryViews(h.DB)
	if err != nil {
		h.logError("ROUTING", "ListCountries: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't load the countries"})
	}
	return c.JSON(fiber.Map{"data": views})
}

// SaveCountry adds a country (POST) or changes one (PUT /:code). A built-in
// one takes only extra emergency numbers.
func (h *Handler) SaveCountry(c *fiber.Ctx) error {
	bad := func(code int, msg string) error { return c.Status(code).JSON(fiber.Map{"error": msg}) }
	var in models.CustomCountry
	if err := c.BodyParser(&in); err != nil {
		return bad(http.StatusBadRequest, "Invalid request payload")
	}
	adding := c.Params("code") == ""
	if !adding {
		in.Code = strings.ToUpper(c.Params("code"))
	}
	if err := in.Clean(); err != nil {
		return bad(http.StatusBadRequest, sentence(err))
	}
	if adding && models.KnownCountry(in.Code) {
		return bad(http.StatusConflict, models.CountryByCode(in.Code).Name+" is in the list already")
	}
	var old models.CustomCountry
	switch err := h.DB.Where("code = ?", in.Code).First(&old).Error; {
	case err == nil:
		in.ID, in.CreatedAt = old.ID, old.CreatedAt
	case !errors.Is(err, gorm.ErrRecordNotFound):
		return bad(http.StatusInternalServerError, "Couldn't save the country")
	case !adding && !models.BuiltInCountry(in.Code):
		return bad(http.StatusNotFound, "Country not found")
	}
	added := slices.DeleteFunc(slices.Clone(in.EmergencyNumbers), func(n string) bool { return slices.Contains(old.EmergencyNumbers, n) })
	taken, err := models.EmergencyNumberTaken(h.DB, in.Code, added)
	if err != nil {
		h.logError("ROUTING", "SaveCountry: "+err.Error(), h.reqFields(c, nil))
		return bad(http.StatusInternalServerError, "Couldn't check the emergency numbers")
	}
	if taken != "" {
		return bad(http.StatusConflict, taken+". Change that first, or people there couldn't be sure what the number reaches")
	}
	if err := h.DB.Save(&in).Error; err != nil {
		h.logError("ROUTING", "SaveCountry: "+err.Error(), h.reqFields(c, nil))
		return bad(http.StatusInternalServerError, "Couldn't save the country")
	}
	if err := h.countriesChanged(); err != nil {
		h.logError("ROUTING", "SaveCountry: "+err.Error(), h.reqFields(c, nil))
		return bad(http.StatusInternalServerError, "The country is saved, but isn't in use until the server restarts")
	}
	h.logInfo("ROUTING", "Country saved", h.reqFields(c, map[string]interface{}{"country": in.Code, "emergency_numbers": in.EmergencyNumbers}))
	status := http.StatusOK
	if adding {
		status = http.StatusCreated
	}
	return c.Status(status).JSON(fiber.Map{"data": in})
}

func (h *Handler) DeleteCountry(c *fiber.Ctx) error {
	bad := func(code int, msg string) error { return c.Status(code).JSON(fiber.Map{"error": msg}) }
	code := strings.ToUpper(c.Params("code"))
	if models.BuiltInCountry(code) {
		return bad(http.StatusBadRequest, "Built-in countries can't be deleted")
	}
	use, err := models.CountryUse(h.DB, code)
	if err != nil {
		h.logError("ROUTING", "DeleteCountry: "+err.Error(), h.reqFields(c, nil))
		return bad(http.StatusInternalServerError, "Couldn't check what uses the country")
	}
	if use != "" {
		return bad(http.StatusConflict, "It's in use: "+use)
	}
	res := h.DB.Where("code = ?", code).Delete(&models.CustomCountry{})
	if res.Error != nil {
		return bad(http.StatusInternalServerError, "Couldn't delete the country")
	}
	if res.RowsAffected == 0 {
		return bad(http.StatusNotFound, "Country not found")
	}
	if err := h.countriesChanged(); err != nil {
		h.logError("ROUTING", "DeleteCountry: "+err.Error(), h.reqFields(c, nil))
	}
	h.logInfo("ROUTING", "Country deleted", h.reqFields(c, map[string]interface{}{"country": code}))
	return c.JSON(fiber.Map{"message": "Country deleted"})
}

// countriesChanged puts the saved countries in use, from the next call.
func (h *Handler) countriesChanged() error {
	if err := models.LoadCountries(h.DB); err != nil {
		return err
	}
	h.flushXMLCache()
	return nil
}
