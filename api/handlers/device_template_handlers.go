package handlers

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"callsign/middleware"
	"callsign/models"
	"callsign/utils/textdiff"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// ==================
// Device Template Handlers (Tenant)
// ==================

// templateInput is the editable part of a device template.
type templateInput struct {
	Name           *string `json:"name"`
	Description    *string `json:"description"`
	Manufacturer   *string `json:"manufacturer"`
	Model          *string `json:"model"`
	Family         *string `json:"family"`
	ConfigTemplate *string `json:"config_template"`
	ConfigType     *string `json:"config_type"`
	Enabled        *bool   `json:"enabled"`
	CloneFromID    *uint   `json:"clone_from_id"`
}

func (in templateInput) apply(t *models.DeviceTemplate) {
	if in.Name != nil {
		t.Name = strings.TrimSpace(*in.Name)
	}
	if in.Description != nil {
		t.Description = *in.Description
	}
	if in.Manufacturer != nil {
		t.Manufacturer = *in.Manufacturer
	}
	if in.Model != nil {
		t.Model = *in.Model
	}
	if in.Family != nil {
		t.Family = *in.Family
	}
	if in.ConfigTemplate != nil {
		t.ConfigTemplate = *in.ConfigTemplate
	}
	if in.ConfigType != nil {
		t.ConfigType = *in.ConfigType
	}
	if in.Enabled != nil {
		t.Enabled = *in.Enabled
	}
}

// validateDeviceTemplate checks that a template parses, so a typo can't
// break provisioning for every phone using it.
func validateDeviceTemplate(t *models.DeviceTemplate) error {
	if t.Name == "" {
		return errors.New("name is required")
	}
	switch t.ConfigType {
	case "", "xml", "cfg", "json", "txt":
	default:
		return fmt.Errorf("unsupported config_type %q", t.ConfigType)
	}
	if _, err := models.ParseDeviceTemplate(t.ConfigTemplate); err != nil {
		return fmt.Errorf("template does not parse: %v", err)
	}
	return nil
}

// tenantVisibleTemplate loads a template the tenant can see (its own or a
// system one).
func (h *Handler) tenantVisibleTemplate(tenantID uint, id string) (*models.DeviceTemplate, error) {
	var tmpl models.DeviceTemplate
	err := h.DB.Where("id = ? AND (tenant_id = ? OR tenant_id IS NULL)", id, tenantID).First(&tmpl).Error
	if err != nil {
		return nil, err
	}
	return &tmpl, nil
}

// ListDeviceTemplates returns templates available to tenant
func (h *Handler) ListDeviceTemplates(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var templates []models.DeviceTemplate
	q := h.DB.Where("tenant_id = ? OR tenant_id IS NULL", tenantID)
	if c.Query("all") != "true" {
		q = q.Where("enabled = ?", true)
	}
	if m := c.Query("manufacturer"); m != "" {
		q = q.Where("LOWER(manufacturer) = ?", strings.ToLower(m))
	}
	q.Order("manufacturer, model, name").Find(&templates)

	for i := range templates {
		h.DB.Model(&models.Device{}).Where("template_id = ? AND tenant_id = ?", templates[i].ID, tenantID).Count(&templates[i].DeviceCount)
	}
	models.AnnotateDeviceTemplates(h.DB, templates)

	return c.JSON(fiber.Map{"data": templates})
}

// GetDeviceTemplate returns one template (tenant-owned or system).
func (h *Handler) GetDeviceTemplate(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	tmpl, err := h.tenantVisibleTemplate(tenantID, c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Template not found"})
	}
	h.DB.Model(&models.Device{}).Where("template_id = ? AND tenant_id = ?", tmpl.ID, tenantID).Count(&tmpl.DeviceCount)
	list := []models.DeviceTemplate{*tmpl}
	models.AnnotateDeviceTemplates(h.DB, list)
	return c.JSON(fiber.Map{"data": list[0]})
}

// CreateDeviceTemplate creates a tenant-specific template. With
// clone_from_id it copies a visible template (keeping its seeded origin,
// so the copy can be diffed against the original).
func (h *Handler) CreateDeviceTemplate(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var in templateInput
	if err := c.BodyParser(&in); err != nil {
		h.logWarn("DEVICE", "CreateDeviceTemplate: Invalid request body", h.reqFields(c, nil))
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}

	tmpl := models.DeviceTemplate{ConfigType: "cfg", Enabled: true}
	if in.CloneFromID != nil {
		base, err := h.tenantVisibleTemplate(tenantID, strconv.FormatUint(uint64(*in.CloneFromID), 10))
		if err != nil {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Template to copy not found"})
		}
		tmpl = models.DeviceTemplate{
			Name:             base.Name + " (copy)",
			Description:      base.Description,
			Manufacturer:     base.Manufacturer,
			Model:            base.Model,
			Family:           base.Family,
			ConfigTemplate:   base.ConfigTemplate,
			ConfigType:       base.ConfigType,
			FirmwareID:       base.FirmwareID,
			UserAgentPattern: base.UserAgentPattern,
			MACPattern:       base.MACPattern,
			ParentID:         &base.ID,
			Enabled:          true,
			SourceKey:        base.SourceKey,
			SourceVersion:    base.SourceVersion,
			SourceHash:       base.SourceHash,
		}
	}
	in.apply(&tmpl)
	tmpl.TenantID = &tenantID
	tmpl.IsSystem = false // Tenant can't create system templates

	if err := validateDeviceTemplate(&tmpl); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	if err := h.DB.Create(&tmpl).Error; err != nil {
		h.logError("DEVICE", "CreateDeviceTemplate: Failed to create template", h.reqFields(c, nil))
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create template"})
	}

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"data": tmpl, "message": "Template created"})
}

// UpdateDeviceTemplate updates a tenant-owned template. System templates
// are read-only here; copy one to customise it.
func (h *Handler) UpdateDeviceTemplate(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	var tmpl models.DeviceTemplate
	if err := h.DB.Where("id = ? AND tenant_id = ?", c.Params("id"), tenantID).First(&tmpl).Error; err != nil {
		var sys int64
		h.DB.Model(&models.DeviceTemplate{}).Where("id = ? AND tenant_id IS NULL", c.Params("id")).Count(&sys)
		if sys > 0 {
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "System templates are read-only; make a copy to edit"})
		}
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Template not found"})
	}

	var in templateInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	in.apply(&tmpl)
	if err := validateDeviceTemplate(&tmpl); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	if err := h.DB.Model(&tmpl).Select("name", "description", "manufacturer", "model", "family",
		"config_template", "config_type", "enabled").Updates(&tmpl).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update template"})
	}
	list := []models.DeviceTemplate{tmpl}
	models.AnnotateDeviceTemplates(h.DB, list)
	return c.JSON(fiber.Map{"data": list[0], "message": "Template updated"})
}

// DeleteDeviceTemplate deletes a tenant-owned template that no device uses.
func (h *Handler) DeleteDeviceTemplate(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	var tmpl models.DeviceTemplate
	if err := h.DB.Where("id = ? AND tenant_id = ?", c.Params("id"), tenantID).First(&tmpl).Error; err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Template not found"})
	}
	var count int64
	h.DB.Model(&models.Device{}).Where("template_id = ?", tmpl.ID).Count(&count)
	if count == 0 {
		h.DB.Model(&models.DeviceProfile{}).Where("template_id = ?", tmpl.ID).Count(&count)
	}
	if count > 0 {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"error": "Template is in use", "device_count": count})
	}
	if err := h.DB.Delete(&tmpl).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete template"})
	}
	return c.JSON(fiber.Map{"message": "Template deleted"})
}

// ExportDeviceTemplate downloads a template as JSON.
func (h *Handler) ExportDeviceTemplate(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	tmpl, err := h.tenantVisibleTemplate(tenantID, c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Template not found"})
	}
	c.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="template-%d.json"`, tmpl.ID))
	return c.JSON(fiber.Map{
		"name":            tmpl.Name,
		"description":     tmpl.Description,
		"manufacturer":    tmpl.Manufacturer,
		"model":           tmpl.Model,
		"family":          tmpl.Family,
		"config_type":     tmpl.ConfigType,
		"config_template": tmpl.ConfigTemplate,
		"source_key":      tmpl.SourceKey,
	})
}

// DiffDeviceTemplate (tenant) — see deviceTemplateDiff.
func (h *Handler) DiffDeviceTemplate(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	tmpl, err := h.tenantVisibleTemplate(tenantID, c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Template not found"})
	}
	return h.deviceTemplateDiff(c, tmpl, func(parentID uint) (*models.DeviceTemplate, error) {
		return h.tenantVisibleTemplate(tenantID, strconv.FormatUint(uint64(parentID), 10))
	})
}

// DiffSystemDeviceTemplate (system admin) — see deviceTemplateDiff.
func (h *Handler) DiffSystemDeviceTemplate(c *fiber.Ctx) error {
	var tmpl models.DeviceTemplate
	if err := h.DB.Where("id = ? AND tenant_id IS NULL", c.Params("id")).First(&tmpl).Error; err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Template not found"})
	}
	return h.deviceTemplateDiff(c, &tmpl, func(parentID uint) (*models.DeviceTemplate, error) {
		var p models.DeviceTemplate
		err := h.DB.First(&p, parentID).Error
		return &p, err
	})
}

// deviceTemplateDiff answers GET .../device-templates/:id/diff
//
//	?against=original  (default) seeded original -> this template
//	?against=upstream  raw FusionPBX file(s)     -> seeded original (converted)
//	?against=parent    template it was copied from -> this template
//	&context=N         unchanged lines around changes (default 3, -1 = whole file)
func (h *Handler) deviceTemplateDiff(c *fiber.Ctx, tmpl *models.DeviceTemplate, loadParent func(uint) (*models.DeviceTemplate, error)) error {
	against := c.Query("against", "original")
	context := c.QueryInt("context", 3)
	if context > 1000 {
		context = 1000
	}

	var src *models.DeviceTemplateSource
	if tmpl.SourceKey != "" {
		var s models.DeviceTemplateSource
		if err := h.DB.Where("source_key = ?", tmpl.SourceKey).First(&s).Error; err == nil {
			src = &s
		}
	}

	var res textdiff.Result
	switch against {
	case "original":
		if src == nil {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "This template has no seeded original"})
		}
		res = textdiff.Diff(fmt.Sprintf("original (%s v%d)", src.Key, src.Version), src.Converted,
			tmpl.Name, tmpl.ConfigTemplate, context)
	case "upstream":
		if src == nil {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "This template was not imported from FusionPBX"})
		}
		res = textdiff.Diff(fmt.Sprintf("FusionPBX %s @ %.12s", src.UpstreamPaths, src.UpstreamCommit), src.Raw,
			fmt.Sprintf("CallSign %s v%d", src.Key, src.Version), src.Converted, context)
	case "parent":
		if tmpl.ParentID == nil {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "This template is not a copy"})
		}
		parent, err := loadParent(*tmpl.ParentID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "The template this was copied from no longer exists"})
			}
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to load parent template"})
		}
		res = textdiff.Diff(parent.Name, parent.ConfigTemplate, tmpl.Name, tmpl.ConfigTemplate, context)
	default:
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "against must be original, upstream or parent"})
	}

	out := fiber.Map{"against": against, "diff": res}
	if src != nil {
		fixups := []string{}
		if src.Fixups != "" {
			fixups = strings.Split(src.Fixups, "\n")
		}
		out["source"] = fiber.Map{
			"key":              src.Key,
			"version":          src.Version,
			"template_version": tmpl.SourceVersion,
			"upstream_repo":    src.UpstreamRepo,
			"upstream_commit":  src.UpstreamCommit,
			"upstream_paths":   strings.Split(src.UpstreamPaths, ","),
			"license":          src.License,
			"fixups":           fixups,
		}
	}
	return c.JSON(fiber.Map{"data": out})
}
