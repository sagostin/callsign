package handlers

import (
	"net/http"
	"strconv"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// Permission groups: admins who may see or change only some areas. Only
// admins with full access reach these (router/admin_areas.go).

type permissionGroupView struct {
	models.PermissionGroup
	Users     int64 `json:"users"`
	Providers int64 `json:"providers"` // sign-in providers that put new admins in it
}

func (h *Handler) permissionGroupUse(g *models.PermissionGroup) permissionGroupView {
	v := permissionGroupView{PermissionGroup: *g}
	h.DB.Model(&models.User{}).Where("tenant_id = ? AND permission_group_id = ?", g.TenantID, g.ID).Count(&v.Users)
	h.DB.Model(&models.IdentityProvider{}).Where("tenant_id = ? AND permission_group_id = ?", g.TenantID, g.ID).Count(&v.Providers)
	return v
}

// ListPermissionGroups lists the tenant's groups with who uses them, and
// the areas a group can open.
func (h *Handler) ListPermissionGroups(c *fiber.Ctx) error {
	var list []models.PermissionGroup
	if err := h.DB.Where("tenant_id = ?", middleware.GetTenantID(c)).Order("name").Find(&list).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't load the permission groups"})
	}
	out := make([]permissionGroupView, len(list))
	for i := range list {
		out[i] = h.permissionGroupUse(&list[i])
	}
	return c.JSON(fiber.Map{"data": out, "areas": models.AdminAreas})
}

func (h *Handler) permissionGroup(c *fiber.Ctx) (*models.PermissionGroup, error) {
	id, _ := strconv.Atoi(c.Params("id"))
	var g models.PermissionGroup
	err := h.DB.Where("id = ? AND tenant_id = ?", id, middleware.GetTenantID(c)).First(&g).Error
	return &g, err
}

func (h *Handler) savePermissionGroup(c *fiber.Ctx, g *models.PermissionGroup) error {
	var in struct {
		Name        *string                 `json:"name"`
		Description *string                 `json:"description"`
		Areas       *models.PermissionAreas `json:"areas"`
	}
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	if in.Name != nil {
		g.Name = *in.Name
	}
	if in.Description != nil {
		g.Description = *in.Description
	}
	if in.Areas != nil {
		g.Areas = *in.Areas
	}
	if g.TenantID == 0 {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Select a tenant first"})
	}
	if err := g.Validate(); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	created := g.ID == 0
	if err := h.DB.Save(g).Error; err != nil {
		if models.IsTaken(err) {
			return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "There is already a group called " + g.Name})
		}
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't save the permission group"})
	}
	if created {
		return c.Status(http.StatusCreated).JSON(fiber.Map{"data": h.permissionGroupUse(g)})
	}
	// Requests read the group each time; live updates don't, so its
	// members' pages connect again.
	var members []uint
	h.DB.Model(&models.User{}).Where("tenant_id = ? AND permission_group_id = ?", g.TenantID, g.ID).Pluck("id", &members)
	h.NotificationManager.Reconnect(members...)
	return c.JSON(fiber.Map{"data": h.permissionGroupUse(g)})
}

// CreatePermissionGroup adds a group.
func (h *Handler) CreatePermissionGroup(c *fiber.Ctx) error {
	return h.savePermissionGroup(c, &models.PermissionGroup{TenantID: middleware.GetTenantID(c)})
}

// UpdatePermissionGroup changes a group; its members have the new access
// from their next request.
func (h *Handler) UpdatePermissionGroup(c *fiber.Ctx) error {
	g, err := h.permissionGroup(c)
	if err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Permission group not found"})
	}
	return h.savePermissionGroup(c, g)
}

// DeletePermissionGroup removes a group nobody is in. Its members would
// otherwise have to end up with full access or none.
func (h *Handler) DeletePermissionGroup(c *fiber.Ctx) error {
	g, err := h.permissionGroup(c)
	if err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Permission group not found"})
	}
	if use := h.permissionGroupUse(g); use.Users+use.Providers > 0 {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "This group is in use. Give its users another group, or full access, first"})
	}
	if err := h.DB.Transaction(func(tx *gorm.DB) error {
		// Deleted accounts that were in it
		if err := tx.Unscoped().Model(&models.User{}).Where("tenant_id = ? AND permission_group_id = ? AND deleted_at IS NOT NULL", g.TenantID, g.ID).
			Update("permission_group_id", nil).Error; err != nil {
			return err
		}
		return tx.Delete(g).Error
	}); err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't delete the permission group"})
	}
	return c.JSON(fiber.Map{"message": "Permission group deleted"})
}

// checkPermissionGroup says what's wrong with a tenant's use of a group, or "".
func (h *Handler) checkPermissionGroup(tenantID, groupID *uint) string {
	if groupID == nil {
		return ""
	}
	var n int64
	if tenantID != nil {
		h.DB.Model(&models.PermissionGroup{}).Where("id = ? AND tenant_id = ?", *groupID, *tenantID).Count(&n)
	}
	if n == 0 {
		return "That permission group doesn't exist in this tenant"
	}
	return ""
}

// adminAccess is what a signed-in admin's pages show; nil for others.
func (h *Handler) adminAccess(u *models.User) *models.AdminAccess {
	if u.Role != models.RoleSystemAdmin && (u.Role != models.RoleTenantAdmin || u.TenantID == nil) {
		return nil
	}
	var tid uint
	if u.TenantID != nil {
		tid = *u.TenantID
	}
	return models.AccessOfUser(h.DB, u, tid)
}
