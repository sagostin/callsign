package handlers

import (
	"net/http"
	"strconv"
	"strings"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// Classes of service: named sets of the calls an extension may make.

// checkClassOfService says what's wrong with an extension's class of
// service id, or "".
func (h *Handler) checkClassOfService(tenantID uint, id *uint) string {
	if id == nil || *id == 0 {
		return ""
	}
	var n int64
	h.DB.Model(&models.ClassOfService{}).Where("id = ? AND tenant_id = ?", *id, tenantID).Count(&n)
	if n == 0 {
		return "That class of service doesn't exist"
	}
	return ""
}

type classOfServiceView struct {
	models.ClassOfService
	Extensions int64 `json:"extensions"`
	Profiles   int64 `json:"profiles"`
}

// ListClassesOfService lists the tenant's classes with how many extensions
// and profiles use each, and the call classes one can allow.
func (h *Handler) ListClassesOfService(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	var list []models.ClassOfService
	h.DB.Where("tenant_id = ?", tenantID).Order("name").Find(&list)
	type count struct {
		ClassOfServiceID uint
		N                int64
	}
	uses := func(model interface{}) map[uint]int64 {
		var counts []count
		h.DB.Model(model).Select("class_of_service_id, count(*) as n").
			Where("tenant_id = ? AND class_of_service_id IS NOT NULL", tenantID).Group("class_of_service_id").Scan(&counts)
		used := map[uint]int64{}
		for _, x := range counts {
			used[x.ClassOfServiceID] = x.N
		}
		return used
	}
	extensions, profiles := uses(&models.Extension{}), uses(&models.ExtensionProfile{})
	out := make([]classOfServiceView, len(list))
	for i, cos := range list {
		out[i] = classOfServiceView{cos, extensions[cos.ID], profiles[cos.ID]}
	}
	return c.JSON(fiber.Map{"data": out, "call_classes": models.CallClassChoices(h.DB, tenantID)})
}

func (h *Handler) classOfService(c *fiber.Ctx) (*models.ClassOfService, error) {
	id, _ := strconv.Atoi(c.Params("id"))
	var cos models.ClassOfService
	err := h.DB.Where("id = ? AND tenant_id = ?", id, middleware.GetTenantID(c)).First(&cos).Error
	return &cos, err
}

func (h *Handler) saveClassOfService(c *fiber.Ctx, cos *models.ClassOfService) error {
	var in struct {
		Key         *string   `json:"key"`
		Name        *string   `json:"name"`
		Description *string   `json:"description"`
		TollAllow   *string   `json:"toll_allow"`
		Tags        *[]string `json:"tags"`
	}
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	for _, f := range []struct {
		in  *string
		out *string
	}{{in.Key, &cos.Key}, {in.Name, &cos.Name}, {in.Description, &cos.Description}, {in.TollAllow, &cos.TollAllow}} {
		if f.in != nil {
			*f.out = *f.in
		}
	}
	if in.Tags != nil {
		cos.Tags = *in.Tags
	}
	if err := cos.Validate(); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	var dup int64
	h.DB.Model(&models.ClassOfService{}).Where("tenant_id = ? AND key = ? AND id <> ?", cos.TenantID, cos.Key, cos.ID).Count(&dup)
	if dup > 0 {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "Another class of service has the key " + cos.Key})
	}
	created := cos.ID == 0
	// Without it the class would allow every call, premium numbers included,
	// whatever its name says.
	if created && in.TollAllow == nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": `Say which calls the class allows in toll_allow: "none", classes such as "local,domestic", or "" for every call`})
	}
	if err := h.DB.Save(cos).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't save the class of service"})
	}
	if !created {
		// Its extensions' phones pick up the change on their next call.
		h.flushTenantDirectory(cos.TenantID)
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	return c.Status(status).JSON(fiber.Map{"data": cos})
}

func (h *Handler) CreateClassOfService(c *fiber.Ctx) error {
	return h.saveClassOfService(c, &models.ClassOfService{TenantID: middleware.GetTenantID(c)})
}

func (h *Handler) UpdateClassOfService(c *fiber.Ctx) error {
	cos, err := h.classOfService(c)
	if err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Class of service not found"})
	}
	return h.saveClassOfService(c, cos)
}

// DeleteClassOfService refuses while extensions or profiles use it, naming
// a few.
func (h *Handler) DeleteClassOfService(c *fiber.Ctx) error {
	cos, err := h.classOfService(c)
	if err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Class of service not found"})
	}
	var exts []string
	h.DB.Model(&models.Extension{}).Where("tenant_id = ? AND class_of_service_id = ?", cos.TenantID, cos.ID).
		Order("extension").Limit(5).Pluck("extension", &exts)
	if len(exts) > 0 {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "Extensions use it (" + strings.Join(exts, ", ") +
			"). Give them another class of service first."})
	}
	var profiles []string
	h.DB.Model(&models.ExtensionProfile{}).Where("tenant_id = ? AND class_of_service_id = ?", cos.TenantID, cos.ID).
		Order("name").Limit(5).Pluck("name", &profiles)
	if len(profiles) > 0 {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "Extension profiles use it (" + strings.Join(profiles, ", ") +
			"). Give them another class of service first."})
	}
	h.DB.Delete(cos)
	return c.JSON(fiber.Map{"message": "Class of service deleted"})
}
