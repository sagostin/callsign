package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// siteSettings are the inherited settings a site can set.
var siteSettings = []string{models.SetCHHoldMusic, models.SetCHLanguage}

// ListSites lists the tenant's offices, with how many extensions each has.
// GET /api/tenant/sites
func (h *Handler) ListSites(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	sites := []models.Site{}
	if err := h.DB.Where("tenant_id = ?", tenantID).Order("name").Find(&sites).Error; err != nil {
		h.logError("SITE", "ListSites: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't load the sites"})
	}
	var counts []struct {
		SiteID uint
		N      int
	}
	h.DB.Model(&models.Extension{}).Select("site_id, COUNT(*) AS n").Where("tenant_id = ? AND site_id IS NOT NULL", tenantID).Group("site_id").Scan(&counts)
	people := map[uint]int{}
	for _, n := range counts {
		people[n.SiteID] = n.N
	}
	type view struct {
		models.Site
		Extensions int `json:"extensions"`
	}
	out := make([]view, 0, len(sites))
	for _, s := range sites {
		out = append(out, view{s, people[s.ID]})
	}
	return c.JSON(fiber.Map{"data": out})
}

// GetSite is one site with its people, and the settings it can set as they
// come out for it. Id 0 is a new one. GET /api/tenant/sites/:id
func (h *Handler) GetSite(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	site := models.Site{TenantID: tenantID}
	if c.Params("id") != "0" && h.DB.Where("id = ? AND tenant_id = ?", c.Params("id"), tenantID).First(&site).Error != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Site not found"})
	}
	return h.siteResponse(c, &site)
}

func (h *Handler) siteResponse(c *fiber.Ctx, site *models.Site) error {
	layers, err := models.LoadSettingLayers(h.DB, site.TenantID, nil)
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't load the settings"})
	}
	settings := []models.EffectiveSetting{}
	for _, s := range layers.WithExtension(site.Settings()).All(models.SettingScopeExtension) {
		if s.Module == models.SettingsCallHandling && slices.Contains(siteSettings, s.Key) {
			settings = append(settings, s)
		}
	}
	h.addFileOptions(settings, site.TenantID)
	ids := []uint{}
	if site.ID != 0 {
		h.DB.Model(&models.Extension{}).Where("tenant_id = ? AND site_id = ?", site.TenantID, site.ID).Order("extension").Pluck("id", &ids)
	}
	return c.JSON(fiber.Map{"data": site, "settings": settings, "extension_ids": ids})
}

// SaveSite makes a site or changes one. Fields left out keep their value.
// POST /api/tenant/sites, PUT /api/tenant/sites/:id
func (h *Handler) SaveSite(c *fiber.Ctx) error {
	bad := func(msg string) error { return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg}) }
	tenantID := middleware.GetTenantID(c)
	site := models.Site{TenantID: tenantID}
	if id := c.Params("id"); id != "" && h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&site).Error != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Site not found"})
	}
	var in struct {
		Name           *string `json:"name"`
		LocationID     *uint   `json:"location_id"` // 0 for the default location
		CallerIDName   *string `json:"caller_id_name"`
		CallerIDNumber *string `json:"caller_id_number"`
		Timezone       *string `json:"timezone"`
		// Null goes back to the tenant's.
		HoldMusic json.RawMessage `json:"hold_music"`
		Language  json.RawMessage `json:"language"`
		// ExtensionIDs are all the site's people.
		ExtensionIDs *[]uint `json:"extension_ids"`
	}
	if err := c.BodyParser(&in); err != nil {
		return bad("That site can't be read")
	}
	site.Name, site.Timezone = derefOr(in.Name, site.Name), derefOr(in.Timezone, site.Timezone)
	site.CallerIDName, site.CallerIDNumber = derefOr(in.CallerIDName, site.CallerIDName), derefOr(in.CallerIDNumber, site.CallerIDNumber)
	if in.LocationID != nil {
		if site.LocationID = in.LocationID; *in.LocationID == 0 {
			site.LocationID = nil
		}
		if !h.tenantRow(&models.Location{}, site.LocationID, tenantID, false) {
			return bad("Location not found")
		}
	}
	if err := site.Clean(h.DB); err != nil {
		return bad(sentence(err))
	}
	// A body with the key set to null is a RawMessage "null".
	var keys map[string]json.RawMessage
	_ = json.Unmarshal(c.Body(), &keys)
	for key, to := range map[string]*string{models.SetCHHoldMusic: &site.HoldMusic, models.SetCHLanguage: &site.Language} {
		raw, ok := keys[key]
		if !ok {
			continue
		}
		if was, _ := json.Marshal(*to); string(was) == string(raw) {
			continue
		}
		_, v, err := models.CheckSettingWrite(h.DB, models.SettingsCallHandling, key, models.SettingScopeExtension, tenantID, nil, models.SettingSet{Value: raw})
		if err != nil {
			return settingError(c, err)
		}
		*to, _ = v.(string)
	}
	if in.ExtensionIDs != nil {
		if !middleware.CanAdmin(c, models.AreaExtensions, models.AccessManage) {
			return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "Your account can't change extensions, so it can't choose a site's people"})
		}
		slices.Sort(*in.ExtensionIDs)
		*in.ExtensionIDs = slices.Compact(*in.ExtensionIDs)
	}
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(&site).Error; err != nil {
			return err
		}
		if in.ExtensionIDs == nil {
			return nil
		}
		ids := append([]uint{0}, *in.ExtensionIDs...)
		if err := tx.Model(&models.Extension{}).Where("tenant_id = ? AND site_id = ? AND id NOT IN ?", tenantID, site.ID, ids).Update("site_id", nil).Error; err != nil {
			return err
		}
		res := tx.Model(&models.Extension{}).Where("tenant_id = ? AND id IN ?", tenantID, ids).Update("site_id", site.ID)
		if res.Error == nil && res.RowsAffected != int64(len(*in.ExtensionIDs)) {
			return errNotTheirs
		}
		return res.Error
	})
	if errors.Is(err, errNotTheirs) {
		return bad("One of those extensions doesn't exist")
	}
	if err != nil {
		h.logError("SITE", "SaveSite: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't save the site"})
	}
	h.siteChanged(tenantID)
	if c.Method() == fiber.MethodPost {
		c.Status(http.StatusCreated)
	}
	return h.siteResponse(c, &site)
}

var errNotTheirs = errors.New("not the tenant's")

// DeleteSite removes a site. Its people stay, and use the tenant's settings.
// DELETE /api/tenant/sites/:id
func (h *Handler) DeleteSite(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	var site models.Site
	if h.DB.Where("id = ? AND tenant_id = ?", c.Params("id"), tenantID).First(&site).Error != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Site not found"})
	}
	if err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.Extension{}).Where("tenant_id = ? AND site_id = ?", tenantID, site.ID).Update("site_id", nil).Error; err != nil {
			return err
		}
		return tx.Delete(&site).Error
	}); err != nil {
		h.logError("SITE", "DeleteSite: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't delete the site"})
	}
	h.siteChanged(tenantID)
	return c.JSON(fiber.Map{"message": "Site deleted"})
}

// siteChanged makes phones' calls follow the sites at once.
func (h *Handler) siteChanged(tenantID uint) {
	h.flushTenantDirectory(tenantID) // caller ID, hold music, language, address
	h.flushXMLCache()                // emergency routes
}
