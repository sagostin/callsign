package handlers

import (
	"callsign/handlers/freeswitch"
	"callsign/middleware"
	"callsign/models"
	"callsign/services/events"
	"callsign/services/messaging"
	"callsign/services/security"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// =====================
// Tenants
// =====================

func (h *Handler) ListTenants(c *fiber.Ctx) error {
	var tenants []models.Tenant
	if err := h.DB.Preload("Profile").Find(&tenants).Error; err != nil {
		h.logError("TENANT", "ListTenants: failed to retrieve tenants", h.reqFields(c, map[string]interface{}{"error": err.Error()}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to retrieve tenants"})
	}
	return c.JSON(fiber.Map{"data": tenants})
}

func (h *Handler) CreateTenant(c *fiber.Ctx) error {
	var input struct {
		Name        string `json:"name"`
		Domain      string `json:"domain"`
		Description string `json:"description"`
		Enabled     bool   `json:"enabled"`
		ProfileID   *uint  `json:"profile_id"`
		AdminEmail  string `json:"admin_email"`
		Settings    string `json:"settings"`
	}
	if err := c.BodyParser(&input); err != nil {
		h.logWarn("TENANT", "CreateTenant: invalid request payload", h.reqFields(c, map[string]interface{}{"error": err.Error()}))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	tenant := models.Tenant{
		Name:        input.Name,
		Domain:      input.Domain,
		Description: input.Description,
		Enabled:     input.Enabled,
		ProfileID:   input.ProfileID,
		Settings:    input.Settings,
	}

	if err := h.DB.Create(&tenant).Error; err != nil {
		h.logError("TENANT", "CreateTenant: failed to create tenant", h.reqFields(c, map[string]interface{}{"error": err.Error(), "name": input.Name, "domain": input.Domain}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create tenant"})
	}

	// Provision FreeSWITCH resources (feature codes, park slots, dialplans)
	if err := models.ProvisionTenant(h.DB, &tenant); err != nil {
		h.logWarn("TENANT", "CreateTenant: tenant created but provisioning failed", h.reqFields(c, map[string]interface{}{"error": err.Error(), "tenant_id": tenant.ID}))
		log.WithError(err).WithField("tenant_id", tenant.ID).Warn("Tenant created but provisioning failed")
	}

	// Reload FreeSWITCH so new dialplan context is available
	h.reloadXML()
	h.refreshDomainAliases()

	h.logInfo("TENANT", "CreateTenant: tenant created successfully", h.reqFields(c, map[string]interface{}{"tenant_id": tenant.ID, "name": tenant.Name, "domain": tenant.Domain}))
	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": tenant})
}

func (h *Handler) GetTenant(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		h.logWarn("TENANT", "GetTenant: invalid tenant ID", h.reqFields(c, map[string]interface{}{"raw_id": c.Params("id")}))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid tenant ID"})
	}

	var tenant models.Tenant
	if err := h.DB.Preload("Profile").First(&tenant, id).Error; err != nil {
		h.logWarn("TENANT", "GetTenant: tenant not found", h.reqFields(c, map[string]interface{}{"tenant_id": id}))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Tenant not found"})
	}

	return c.JSON(tenant)
}

func (h *Handler) UpdateTenant(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		h.logWarn("TENANT", "UpdateTenant: invalid tenant ID", h.reqFields(c, map[string]interface{}{"raw_id": c.Params("id")}))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid tenant ID"})
	}

	var tenant models.Tenant
	if err := h.DB.First(&tenant, id).Error; err != nil {
		h.logWarn("TENANT", "UpdateTenant: tenant not found", h.reqFields(c, map[string]interface{}{"tenant_id": id}))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Tenant not found"})
	}

	if err := bindRecord(c, &tenant); err != nil {
		h.logWarn("TENANT", "UpdateTenant: invalid request payload", h.reqFields(c, map[string]interface{}{"error": err.Error(), "tenant_id": id}))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	tenant.ID = uint(id)
	oldDomain, oldEnabled := "", false
	var prev models.Tenant
	if h.DB.Select("domain", "enabled").First(&prev, id).Error == nil {
		oldDomain, oldEnabled = prev.Domain, prev.Enabled
	}
	if err := h.DB.Save(&tenant).Error; err != nil {
		h.logError("TENANT", "UpdateTenant: failed to save tenant", h.reqFields(c, map[string]interface{}{"error": err.Error(), "tenant_id": id}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update tenant"})
	}

	if tenant.Domain != oldDomain || tenant.Enabled != oldEnabled {
		h.refreshDomainAliases()
	}
	if oldEnabled && !tenant.Enabled {
		models.RevokeTenantSessions(h.DB, tenant.ID, models.RevokedTenantOff)
	}
	h.logInfo("TENANT", "UpdateTenant: tenant updated successfully", h.reqFields(c, map[string]interface{}{"tenant_id": id, "name": tenant.Name}))
	return c.JSON(tenant)
}

func (h *Handler) DeleteTenant(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		h.logWarn("TENANT", "DeleteTenant: invalid tenant ID", h.reqFields(c, map[string]interface{}{"raw_id": c.Params("id")}))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid tenant ID"})
	}

	// Verify the tenant exists before proceeding
	var tenant models.Tenant
	if err := h.DB.First(&tenant, id).Error; err != nil {
		h.logWarn("TENANT", "DeleteTenant: tenant not found", h.reqFields(c, map[string]interface{}{"tenant_id": id}))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Tenant not found"})
	}

	// Deprovision all tenant resources before deleting tenant
	if err := models.DeprovisionTenant(h.DB, uint(id)); err != nil {
		h.logWarn("TENANT", "DeleteTenant: deprovisioning failed", h.reqFields(c, map[string]interface{}{"error": err.Error(), "tenant_id": id}))
		log.WithError(err).WithField("tenant_id", id).Warn("Tenant deprovisioning failed")
	}

	models.RevokeTenantSessions(h.DB, uint(id), models.RevokedAccountDeleted)
	// Hard-delete the tenant (not soft-delete) since all data is gone
	if err := h.DB.Unscoped().Delete(&models.Tenant{}, id).Error; err != nil {
		h.logError("TENANT", "DeleteTenant: failed to delete tenant", h.reqFields(c, map[string]interface{}{"error": err.Error(), "tenant_id": id, "name": tenant.Name}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete tenant"})
	}

	// Reload FreeSWITCH so removed dialplans/directory entries are cleared
	h.reloadXML()

	h.logInfo("TENANT", "DeleteTenant: tenant deleted successfully", h.reqFields(c, map[string]interface{}{"tenant_id": id, "name": tenant.Name}))
	return c.JSON(fiber.Map{"message": "Tenant deleted successfully"})
}

// PreviewTenantDeletion returns a summary of all resources belonging to a tenant
// that would be destroyed if the tenant were deleted.
func (h *Handler) PreviewTenantDeletion(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid tenant ID"})
	}

	// Verify the tenant exists
	var tenant models.Tenant
	if err := h.DB.First(&tenant, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Tenant not found"})
	}

	preview := models.PreviewTenantDeletion(h.DB, uint(id))
	return c.JSON(fiber.Map{
		"data":        preview,
		"tenant_name": tenant.Name,
		"tenant_id":   tenant.ID,
	})
}

// =====================
// Tenant Profiles
// =====================

func (h *Handler) ListTenantProfiles(c *fiber.Ctx) error {
	var profiles []models.TenantProfile
	if err := h.DB.Find(&profiles).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to retrieve tenant profiles"})
	}

	// Compute tenant count for each profile
	type ProfileWithCount struct {
		models.TenantProfile
		TenantCount int64 `json:"tenant_count"`
	}

	var result []ProfileWithCount
	for _, p := range profiles {
		var count int64
		h.DB.Model(&models.Tenant{}).Where("profile_id = ?", p.ID).Count(&count)
		result = append(result, ProfileWithCount{
			TenantProfile: p,
			TenantCount:   count,
		})
	}

	return c.JSON(fiber.Map{"data": result})
}

func (h *Handler) CreateTenantProfile(c *fiber.Ctx) error {
	var profile models.TenantProfile
	if err := c.BodyParser(&profile); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	want := profile
	if err := h.DB.Create(&profile).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create tenant profile"})
	}
	// Create swaps a zero value for the column default (-1 = unlimited, or
	// true for the flags), so a limit of 0 or a false flag sent in the body
	// would be lost. Write the fields the body named as given.
	var sent map[string]json.RawMessage
	_ = json.Unmarshal(c.Body(), &sent)
	var cols []string
	for _, key := range []string{"max_extensions", "max_devices", "max_queues", "max_conferences",
		"max_ring_groups", "max_ivr_menus", "max_voicemail_boxes", "max_fax_servers", "max_users",
		"max_texts_minute", "max_texts_day", "max_texts_month",
		"recording_enabled", "fax_enabled", "sms_enabled", "conferencing_enabled", "call_broadcast_enabled",
		"recording_storage_gb", "recording_retention_days"} {
		if _, ok := sent[key]; ok {
			cols = append(cols, profileColumn(key))
		}
	}
	if len(cols) > 0 {
		want.ID = profile.ID
		h.DB.Model(&want).Select(cols).Updates(&want)
		h.DB.First(&profile, profile.ID)
	}

	return c.Status(http.StatusCreated).JSON(profile)
}

// profileColumn maps a TenantProfile JSON key to its column where they differ.
func profileColumn(key string) string {
	switch key {
	case "recording_storage_gb":
		return "recording_storage"
	case "recording_retention_days":
		return "recording_retention"
	}
	return key
}

func (h *Handler) GetTenantProfile(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid profile ID"})
	}

	var profile models.TenantProfile
	if err := h.DB.First(&profile, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Profile not found"})
	}

	return c.JSON(profile)
}

func (h *Handler) UpdateTenantProfile(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid profile ID"})
	}

	var profile models.TenantProfile
	if err := h.DB.First(&profile, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Profile not found"})
	}

	if err := bindRecord(c, &profile); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	profile.ID = uint(id)
	if err := h.DB.Save(&profile).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update profile"})
	}

	return c.JSON(profile)
}

func (h *Handler) DeleteTenantProfile(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid profile ID"})
	}

	if err := h.DB.Delete(&models.TenantProfile{}, id).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete profile"})
	}

	return c.JSON(fiber.Map{"message": "Profile deleted successfully"})
}

// =====================
// Users (System Admin)
// =====================

func (h *Handler) ListUsers(c *fiber.Ctx) error {
	tenantID := middleware.GetScopedTenantID(c)

	var users []models.User
	query := h.DB
	if tenantID > 0 {
		query = query.Where("tenant_id = ?", tenantID)
	}
	if err := query.Find(&users).Error; err != nil {
		h.logError("USER", "ListUsers: failed to retrieve users", h.reqFields(c, map[string]interface{}{"error": err.Error()}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to retrieve users"})
	}
	return c.JSON(fiber.Map{"data": users})
}

// userInput is what the users API accepts. Identity, tenant and role are
// decided by userScope, never copied straight from the body.
type userInput struct {
	Username    *string          `json:"username"`
	Email       *string          `json:"email"`
	Password    *string          `json:"password"`
	FirstName   *string          `json:"first_name"`
	LastName    *string          `json:"last_name"`
	PhoneNumber *string          `json:"phone_number"`
	Extension   *string          `json:"extension"`
	ExtensionID *uint            `json:"extension_id"`
	Role        *models.UserRole `json:"role"`
	TenantID    *uint            `json:"tenant_id"`
	Permissions *string          `json:"permissions"`
	// Enabled off stops the account signing in and ends its sessions.
	Enabled *bool `json:"enabled"`
}

// userScope returns the tenant the caller manages users in (nil for an
// unscoped system admin, who can manage every user) and whether the caller
// is a system admin.
func userScope(c *fiber.Ctx) (tenant *uint, sysAdmin bool) {
	sysAdmin = middleware.GetRole(c) == models.RoleSystemAdmin
	if id := middleware.GetScopedTenantID(c); id > 0 {
		return &id, sysAdmin
	}
	if sysAdmin {
		return nil, true
	}
	zero := uint(0) // a tenant admin without a tenant manages nobody
	return &zero, false
}

// findManagedUser loads a user the caller may manage: one in the caller's
// tenant, and never a system admin unless the caller is one.
func (h *Handler) findManagedUser(c *fiber.Ctx, id int) (*models.User, error) {
	tenant, sysAdmin := userScope(c)
	q := h.DB.Where("id = ?", id)
	if tenant != nil {
		q = q.Where("tenant_id = ?", *tenant)
	}
	if !sysAdmin {
		q = q.Where("role <> ?", models.RoleSystemAdmin)
	}
	var user models.User
	if err := q.First(&user).Error; err != nil {
		return nil, err
	}
	return &user, nil
}

// applyUserInput copies the allowed fields onto user and enforces who may
// grant which role and tenant.
func applyUserInput(c *fiber.Ctx, user *models.User, in *userInput) error {
	tenant, sysAdmin := userScope(c)
	if in.Username != nil {
		user.Username = strings.TrimSpace(*in.Username)
	}
	if in.Email != nil {
		user.Email = strings.TrimSpace(*in.Email)
	}
	if in.FirstName != nil {
		user.FirstName = *in.FirstName
	}
	if in.LastName != nil {
		user.LastName = *in.LastName
	}
	if in.PhoneNumber != nil {
		user.PhoneNumber = *in.PhoneNumber
	}
	if in.Extension != nil {
		user.Extension = *in.Extension
	}
	if in.ExtensionID != nil {
		user.ExtensionID = in.ExtensionID
	}
	if in.Role != nil {
		switch *in.Role {
		case models.RoleUser, models.RoleTenantAdmin:
		case models.RoleSystemAdmin:
			if !sysAdmin {
				return fmt.Errorf("only a system admin can grant the system admin role")
			}
		default:
			return fmt.Errorf("unknown role %q", *in.Role)
		}
		user.Role = *in.Role
	}
	if in.Permissions != nil {
		if !sysAdmin {
			return fmt.Errorf("only a system admin can set permissions")
		}
		user.Permissions = *in.Permissions
	}
	switch {
	case tenant != nil:
		user.TenantID = tenant
	case in.TenantID != nil:
		user.TenantID = in.TenantID
	}
	if user.Role == models.RoleSystemAdmin {
		user.TenantID = nil
	} else if user.TenantID == nil || *user.TenantID == 0 {
		return fmt.Errorf("a tenant is required for this role")
	}
	if in.Enabled != nil {
		if !*in.Enabled && user.ID != 0 && user.ID == middleware.GetUserID(c) {
			return fmt.Errorf("you can't turn off your own account")
		}
		user.Enabled = *in.Enabled
	}
	if in.Password != nil && *in.Password != "" {
		if len(*in.Password) < 8 {
			return fmt.Errorf("password must be at least 8 characters")
		}
		if err := user.SetPassword(*in.Password); err != nil {
			return fmt.Errorf("failed to set password")
		}
	}
	return nil
}

func (h *Handler) CreateUser(c *fiber.Ctx) error {
	var in userInput
	if err := c.BodyParser(&in); err != nil {
		h.logWarn("USER", "CreateUser: invalid request payload", h.reqFields(c, map[string]interface{}{"error": err.Error()}))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	if in.Username == nil || in.Email == nil || in.Password == nil || *in.Password == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "username, email and password are required"})
	}

	user := models.User{Role: models.RoleUser, Enabled: true}
	if err := applyUserInput(c, &user, &in); err != nil {
		h.logWarn("USER", "CreateUser: rejected", h.reqFields(c, map[string]interface{}{"error": err.Error()}))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if user.TenantID != nil {
		if resp, blocked := enforceLimit(c, h.DB, *user.TenantID, models.LimitUsers, 1); blocked {
			return resp
		}
	}

	if err := h.DB.Create(&user).Error; err != nil {
		h.logError("USER", "CreateUser: failed to create user", h.reqFields(c, map[string]interface{}{"error": err.Error(), "username": user.Username}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create user"})
	}
	if in.Enabled != nil && !*in.Enabled {
		// The column's default fills in a false bool on create.
		h.DB.Model(&user).Update("enabled", false)
	}

	h.logInfo("USER", "CreateUser: user created successfully", h.reqFields(c, map[string]interface{}{"user_id": user.ID, "username": user.Username, "role": user.Role}))
	return c.Status(http.StatusCreated).JSON(user)
}

func (h *Handler) GetUser(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		h.logWarn("USER", "GetUser: invalid user ID", h.reqFields(c, map[string]interface{}{"raw_id": c.Params("id")}))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid user ID"})
	}

	user, err := h.findManagedUser(c, id)
	if err != nil {
		h.logWarn("USER", "GetUser: user not found", h.reqFields(c, map[string]interface{}{"user_id": id}))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "User not found"})
	}

	return c.JSON(user)
}

func (h *Handler) UpdateUser(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		h.logWarn("USER", "UpdateUser: invalid user ID", h.reqFields(c, map[string]interface{}{"raw_id": c.Params("id")}))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid user ID"})
	}

	user, err := h.findManagedUser(c, id)
	if err != nil {
		h.logWarn("USER", "UpdateUser: user not found", h.reqFields(c, map[string]interface{}{"user_id": id}))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "User not found"})
	}

	var prevTenant uint
	if user.TenantID != nil {
		prevTenant = *user.TenantID
	}
	before := *user

	var in userInput
	if err := c.BodyParser(&in); err != nil {
		h.logWarn("USER", "UpdateUser: invalid request payload", h.reqFields(c, map[string]interface{}{"error": err.Error(), "user_id": id}))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	if err := applyUserInput(c, user, &in); err != nil {
		h.logWarn("USER", "UpdateUser: rejected", h.reqFields(c, map[string]interface{}{"error": err.Error(), "user_id": id}))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	// Moving a user into another tenant counts against that tenant's plan.
	if user.TenantID != nil && *user.TenantID != prevTenant {
		if resp, blocked := enforceLimit(c, h.DB, *user.TenantID, models.LimitUsers, 1); blocked {
			return resp
		}
	}

	if err := h.DB.Omit(clause.Associations).Save(user).Error; err != nil {
		h.logError("USER", "UpdateUser: failed to update user", h.reqFields(c, map[string]interface{}{"error": err.Error(), "user_id": id}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update user"})
	}

	// Sessions carry the account as it was: end them when what they grant
	// changes, or the account is turned off.
	if reason := sessionEndingChange(&before, user); reason != "" {
		models.RevokeUserSessions(h.DB, user.ID, "", reason)
	}

	h.logInfo("USER", "UpdateUser: user updated successfully", h.reqFields(c, map[string]interface{}{"user_id": id, "username": user.Username}))
	return c.JSON(user)
}

func (h *Handler) DeleteUser(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		h.logWarn("USER", "DeleteUser: invalid user ID", h.reqFields(c, map[string]interface{}{"raw_id": c.Params("id")}))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid user ID"})
	}

	user, err := h.findManagedUser(c, id)
	if err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "User not found"})
	}
	if user.ID == middleware.GetUserID(c) {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "You cannot delete your own account"})
	}
	if err := h.DB.Delete(user).Error; err != nil {
		h.logError("USER", "DeleteUser: failed to delete user", h.reqFields(c, map[string]interface{}{"error": err.Error(), "user_id": id}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete user"})
	}
	models.RevokeUserSessions(h.DB, user.ID, "", models.RevokedAccountDeleted)

	h.logInfo("USER", "DeleteUser: user deleted successfully", h.reqFields(c, map[string]interface{}{"user_id": id}))
	return c.JSON(fiber.Map{"message": "User deleted successfully"})
}

// =====================
// Gateways
// =====================

func (h *Handler) ListGateways(c *fiber.Ctx) error {
	tenantID := middleware.GetScopedTenantID(c)

	var gateways []models.Gateway
	query := h.DB
	if tenantID > 0 {
		// Tenant admin sees their gateways + system-wide gateways
		query = query.Where("tenant_id = ? OR tenant_id IS NULL", tenantID)
	}
	// System admin sees all gateways

	if err := query.Order("gateway_name").Find(&gateways).Error; err != nil {
		h.logError("GATEWAY", "ListGateways: failed to retrieve gateways", h.reqFields(c, map[string]interface{}{"error": err.Error()}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to retrieve gateways"})
	}
	return c.JSON(fiber.Map{"data": gateways})
}

func (h *Handler) CreateGateway(c *fiber.Ctx) error {
	var gateway models.Gateway
	if err := c.BodyParser(&gateway); err != nil {
		h.logWarn("GATEWAY", "CreateGateway: invalid request payload", h.reqFields(c, map[string]interface{}{"error": err.Error()}))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	// Password has json:"-" so BodyParser skips it. Extract manually.
	var raw map[string]interface{}
	if err := json.Unmarshal(c.Body(), &raw); err == nil {
		if pw, ok := raw["password"].(string); ok && pw != "" {
			gateway.Password = pw
		}
	}
	if !jsonHasKey(c.Body(), "enabled") {
		gateway.Enabled = true
	}

	if err := validSofiaName("gateway", gateway.GatewayName); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if gateway.ProfileName != "" {
		if err := validSofiaName("profile", gateway.ProfileName); err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
		}
	}

	// If tenant admin, scope to their tenant
	tenantID := middleware.GetScopedTenantID(c)
	if tenantID > 0 {
		gateway.TenantID = &tenantID
	}

	if err := h.DB.Create(&gateway).Error; err != nil {
		h.logError("GATEWAY", "CreateGateway: failed to create gateway", h.reqFields(c, map[string]interface{}{"error": err.Error(), "gateway_name": gateway.GatewayName}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create gateway"})
	}

	// Load the new gateway: rescan adds gateways that are new in the config
	profileName := profileOrDefault(gateway.ProfileName)
	if gateway.Enabled {
		h.applyGatewayChange(nil, &gatewayRef{Name: gateway.GatewayName, Profile: profileName})
	} else {
		h.flushXMLCache()
	}
	h.logInfo("GATEWAY", "CreateGateway: gateway created successfully", h.reqFields(c, map[string]interface{}{"gateway_id": gateway.ID, "gateway_name": gateway.GatewayName, "profile": profileName}))
	return c.Status(http.StatusCreated).JSON(gateway)
}

func (h *Handler) GetGateway(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid gateway ID"})
	}

	tenantID := middleware.GetScopedTenantID(c)

	var gateway models.Gateway
	query := h.DB
	if tenantID > 0 {
		query = query.Where("(tenant_id = ? OR tenant_id IS NULL)", tenantID)
	}

	if err := query.First(&gateway, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Gateway not found"})
	}

	return c.JSON(gateway)
}

func (h *Handler) UpdateGateway(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		h.logWarn("GATEWAY", "UpdateGateway: invalid gateway ID", h.reqFields(c, map[string]interface{}{"raw_id": c.Params("id")}))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid gateway ID"})
	}

	tenantID := middleware.GetScopedTenantID(c)

	var gateway models.Gateway
	query := h.DB
	if tenantID > 0 {
		// Tenant admins can only update their own gateways, not system-wide ones
		query = query.Where("tenant_id = ?", tenantID)
	}

	if err := query.First(&gateway, id).Error; err != nil {
		h.logWarn("GATEWAY", "UpdateGateway: gateway not found", h.reqFields(c, map[string]interface{}{"gateway_id": id}))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Gateway not found"})
	}

	// Stash existing password before BodyParser overwrites (Password has json:"-")
	existingPassword := gateway.Password
	// Remember what FreeSWITCH has loaded now, to tear it down before reloading
	var before *gatewayRef
	if gateway.Enabled {
		before = &gatewayRef{Name: gateway.GatewayName, Profile: profileOrDefault(gateway.ProfileName)}
	}

	if err := bindRecord(c, &gateway); err != nil {
		h.logWarn("GATEWAY", "UpdateGateway: invalid request payload", h.reqFields(c, map[string]interface{}{"error": err.Error(), "gateway_id": id}))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	// Password has json:"-" so BodyParser skips it. Extract manually from raw body.
	var raw map[string]interface{}
	if err := json.Unmarshal(c.Body(), &raw); err == nil {
		if pw, ok := raw["password"].(string); ok && pw != "" {
			gateway.Password = pw
		} else {
			gateway.Password = existingPassword // Preserve existing password
		}
	} else {
		gateway.Password = existingPassword
	}

	gateway.ID = uint(id)
	if tenantID > 0 {
		gateway.TenantID = &tenantID // Preserve tenant ownership
	}
	if err := validSofiaName("gateway", gateway.GatewayName); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if gateway.ProfileName != "" {
		if err := validSofiaName("profile", gateway.ProfileName); err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
		}
	}

	if err := h.DB.Save(&gateway).Error; err != nil {
		h.logError("GATEWAY", "UpdateGateway: failed to update gateway", h.reqFields(c, map[string]interface{}{"error": err.Error(), "gateway_id": id, "gateway_name": gateway.GatewayName}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update gateway"})
	}

	// rescan alone does not change a loaded gateway: kill the old one
	// (old name/profile), then rescan so it loads with the new settings
	var after *gatewayRef
	if gateway.Enabled {
		after = &gatewayRef{Name: gateway.GatewayName, Profile: profileOrDefault(gateway.ProfileName)}
	}
	h.applyGatewayChange(before, after)
	h.logInfo("GATEWAY", "UpdateGateway: gateway updated successfully", h.reqFields(c, map[string]interface{}{"gateway_id": id, "gateway_name": gateway.GatewayName}))
	return c.JSON(gateway)
}

func (h *Handler) DeleteGateway(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		h.logWarn("GATEWAY", "DeleteGateway: invalid gateway ID", h.reqFields(c, map[string]interface{}{"raw_id": c.Params("id")}))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid gateway ID"})
	}

	tenantID := middleware.GetScopedTenantID(c)

	var gateway models.Gateway
	query := h.DB
	if tenantID > 0 {
		// Tenant admins can only delete their own gateways
		query = query.Where("tenant_id = ?", tenantID)
	}

	if err := query.First(&gateway, id).Error; err != nil {
		h.logWarn("GATEWAY", "DeleteGateway: gateway not found", h.reqFields(c, map[string]interface{}{"gateway_id": id}))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Gateway not found"})
	}

	if err := h.DB.Delete(&gateway).Error; err != nil {
		h.logError("GATEWAY", "DeleteGateway: failed to delete gateway", h.reqFields(c, map[string]interface{}{"error": err.Error(), "gateway_id": id, "gateway_name": gateway.GatewayName}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete gateway"})
	}

	// rescan does not remove gateways: kill it
	h.applyGatewayChange(&gatewayRef{Name: gateway.GatewayName, Profile: profileOrDefault(gateway.ProfileName)}, nil)
	h.logInfo("GATEWAY", "DeleteGateway: gateway deleted successfully", h.reqFields(c, map[string]interface{}{"gateway_id": id, "gateway_name": gateway.GatewayName}))
	return c.JSON(fiber.Map{"message": "Gateway deleted successfully"})
}

// GetGatewayStatus returns live gateway status from FreeSWITCH
// RestartGateway drops a gateway's registration and calls, then loads it
// again from the current settings: killgw, then a rescan of its profile.
func (h *Handler) RestartGateway(c *fiber.Ctx) error {
	var gw models.Gateway
	if err := h.DB.First(&gw, c.Params("id")).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Gateway not found"})
	}
	ref := &gatewayRef{Name: gw.GatewayName, Profile: profileOrDefault(gw.ProfileName)}
	if err := validSofiaName("gateway", ref.Name); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if err := validSofiaName("profile", ref.Profile); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if !fsConnected(h) {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "FreeSWITCH ESL not connected"})
	}
	if !gw.Enabled {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "The gateway is turned off; turn it on to load it"})
	}
	h.applyGatewayChange(ref, ref)
	return c.JSON(fiber.Map{"message": "Gateway restarting", "data": fiber.Map{"gateway": ref.Name, "profile": ref.Profile}})
}

func (h *Handler) GetGatewayStatus(c *fiber.Ctx) error {
	// Get all gateways from the database
	var gateways []models.Gateway
	if err := h.DB.Find(&gateways).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to retrieve gateways"})
	}

	if !fsConnected(h) {
		// Return basic status from database if ESL not available
		statusMap := make(map[string]interface{})
		for _, gw := range gateways {
			statusMap[gw.GatewayName] = map[string]interface{}{
				"state":   "UNKNOWN",
				"enabled": gw.Enabled,
			}
		}
		return c.JSON(fiber.Map{"data": statusMap, "esl_connected": false})
	}

	// Query FreeSWITCH for real-time gateway status
	statusMap := make(map[string]interface{})
	for _, gw := range gateways {
		gwResult := map[string]interface{}{
			"state":    "UNKNOWN",
			"enabled":  gw.Enabled,
			"register": gw.Register,
		}

		if h.ESLManager != nil && h.ESLManager.IsConnected() {
			result, err := h.ESLManager.API(fmt.Sprintf("sofia status gateway %s", gw.GatewayName))
			if err == nil && !strings.Contains(result, "-ERR") {
				// Parse state from output
				for _, line := range strings.Split(result, "\n") {
					line = strings.TrimSpace(line)
					if strings.HasPrefix(line, "State") {
						parts := strings.Fields(line)
						if len(parts) >= 2 {
							gwResult["state"] = parts[len(parts)-1]
						}
					}
					if strings.HasPrefix(line, "Status") {
						parts := strings.Fields(line)
						if len(parts) >= 2 {
							gwResult["status_detail"] = strings.Join(parts[1:], " ")
						}
					}
					if strings.HasPrefix(line, "Ping-Time") {
						parts := strings.Fields(line)
						if len(parts) >= 2 {
							gwResult["ping_time"] = parts[len(parts)-1]
						}
					}
				}
			}
		} else {
			// Fallback to DB-based heuristic
			if !gw.Enabled {
				gwResult["state"] = "DISABLED"
			} else if gw.Register {
				gwResult["state"] = "TRYING"
			} else {
				gwResult["state"] = "ACTIVE"
			}
		}

		statusMap[gw.GatewayName] = gwResult
	}

	eslConnected := h.ESLManager != nil && h.ESLManager.IsConnected()
	return c.JSON(fiber.Map{"data": statusMap, "esl_connected": eslConnected})
}

// =====================
// Bridges
// =====================

func (h *Handler) ListBridges(c *fiber.Ctx) error {
	tenantID := middleware.GetScopedTenantID(c)

	var bridges []models.Bridge
	query := h.DB
	if tenantID > 0 {
		query = query.Where("tenant_id = ? OR tenant_id IS NULL", tenantID)
	}

	if err := query.Order("name").Find(&bridges).Error; err != nil {
		h.logError("BRIDGE", "ListBridges: failed to retrieve bridges", h.reqFields(c, map[string]interface{}{"error": err.Error()}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to retrieve bridges"})
	}
	return c.JSON(fiber.Map{"data": bridges})
}

func (h *Handler) CreateBridge(c *fiber.Ctx) error {
	var bridge models.Bridge
	if err := c.BodyParser(&bridge); err != nil {
		h.logWarn("BRIDGE", "CreateBridge: invalid request payload", h.reqFields(c, map[string]interface{}{"error": err.Error()}))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	var raw map[string]interface{}
	if err := json.Unmarshal(c.Body(), &raw); err == nil {
		if pw, ok := raw["password"].(string); ok && pw != "" {
			bridge.Password = pw
		}
	}

	tenantID := middleware.GetScopedTenantID(c)
	if tenantID > 0 {
		bridge.TenantID = &tenantID
	}

	if err := h.DB.Create(&bridge).Error; err != nil {
		h.logError("BRIDGE", "CreateBridge: failed to create bridge", h.reqFields(c, map[string]interface{}{"error": err.Error(), "name": bridge.Name}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create bridge"})
	}

	h.reloadXML()
	h.logInfo("BRIDGE", "CreateBridge: bridge created successfully", h.reqFields(c, map[string]interface{}{"bridge_id": bridge.ID, "name": bridge.Name}))
	return c.Status(http.StatusCreated).JSON(bridge)
}

func (h *Handler) GetBridge(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid bridge ID"})
	}

	tenantID := middleware.GetScopedTenantID(c)

	var bridge models.Bridge
	query := h.DB
	if tenantID > 0 {
		query = query.Where("(tenant_id = ? OR tenant_id IS NULL)", tenantID)
	}

	if err := query.First(&bridge, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Bridge not found"})
	}

	return c.JSON(bridge)
}

func (h *Handler) UpdateBridge(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		h.logWarn("BRIDGE", "UpdateBridge: invalid bridge ID", h.reqFields(c, map[string]interface{}{"raw_id": c.Params("id")}))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid bridge ID"})
	}

	tenantID := middleware.GetScopedTenantID(c)

	var bridge models.Bridge
	query := h.DB
	if tenantID > 0 {
		query = query.Where("tenant_id = ?", tenantID)
	}

	if err := query.First(&bridge, id).Error; err != nil {
		h.logWarn("BRIDGE", "UpdateBridge: bridge not found", h.reqFields(c, map[string]interface{}{"bridge_id": id}))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Bridge not found"})
	}

	existingPassword := bridge.Password

	if err := bindRecord(c, &bridge); err != nil {
		h.logWarn("BRIDGE", "UpdateBridge: invalid request payload", h.reqFields(c, map[string]interface{}{"error": err.Error(), "bridge_id": id}))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	var raw map[string]interface{}
	if err := json.Unmarshal(c.Body(), &raw); err == nil {
		if pw, ok := raw["password"].(string); ok && pw != "" {
			bridge.Password = pw
		} else {
			bridge.Password = existingPassword
		}
	} else {
		bridge.Password = existingPassword
	}

	bridge.ID = uint(id)
	if tenantID > 0 {
		bridge.TenantID = &tenantID
	}

	if err := h.DB.Save(&bridge).Error; err != nil {
		h.logError("BRIDGE", "UpdateBridge: failed to update bridge", h.reqFields(c, map[string]interface{}{"error": err.Error(), "bridge_id": id, "name": bridge.Name}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update bridge"})
	}

	h.reloadXML()
	h.logInfo("BRIDGE", "UpdateBridge: bridge updated successfully", h.reqFields(c, map[string]interface{}{"bridge_id": id, "name": bridge.Name}))
	return c.JSON(bridge)
}

func (h *Handler) DeleteBridge(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		h.logWarn("BRIDGE", "DeleteBridge: invalid bridge ID", h.reqFields(c, map[string]interface{}{"raw_id": c.Params("id")}))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid bridge ID"})
	}

	tenantID := middleware.GetScopedTenantID(c)

	var bridge models.Bridge
	query := h.DB
	if tenantID > 0 {
		query = query.Where("tenant_id = ?", tenantID)
	}

	if err := query.First(&bridge, id).Error; err != nil {
		h.logWarn("BRIDGE", "DeleteBridge: bridge not found", h.reqFields(c, map[string]interface{}{"bridge_id": id}))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Bridge not found"})
	}

	if err := h.DB.Delete(&bridge).Error; err != nil {
		h.logError("BRIDGE", "DeleteBridge: failed to delete bridge", h.reqFields(c, map[string]interface{}{"error": err.Error(), "bridge_id": id, "name": bridge.Name}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete bridge"})
	}

	h.reloadXML()
	h.logInfo("BRIDGE", "DeleteBridge: bridge deleted successfully", h.reqFields(c, map[string]interface{}{"bridge_id": id, "name": bridge.Name}))
	return c.JSON(fiber.Map{"message": "Bridge deleted successfully"})
}

// =====================
// SIP Profiles
// =====================
// SIP profiles MUST be written to disk as XML files because:
// - Sofia loads them via X-PRE-PROCESS from the sip_profiles directory
// - Gateways are served dynamically via directory (purpose=gateways)
//   when profiles have parse=true on their domain definitions

// purgeDeletedSIPProfile permanently removes a soft-deleted profile (and its
// settings and domains) so its name can be reused: the unique index on
// profile_name still counts soft-deleted rows.
func (h *Handler) purgeDeletedSIPProfile(name string) {
	var old models.SIPProfile
	if err := h.DB.Unscoped().Where("profile_name = ? AND deleted_at IS NOT NULL", name).First(&old).Error; err != nil {
		return
	}
	h.DB.Unscoped().Where("sip_profile_uuid = ?", old.UUID).Delete(&models.SIPProfileSetting{})
	h.DB.Unscoped().Where("sip_profile_uuid = ?", old.UUID).Delete(&models.SIPProfileDomain{})
	h.DB.Unscoped().Delete(&old)
}

func profileApplyMessage(restartRequired bool) string {
	if restartRequired {
		return "Saved. Restart the profile to apply its settings (this drops its calls and registrations)."
	}
	return "Saved and applied."
}

// writeSIPProfileToDisk writes a SIP profile XML file to the sip_profiles
// directory. Disabled profiles have no file, so FreeSWITCH does not load them.
func (h *Handler) writeSIPProfileToDisk(profile *models.SIPProfile) error {
	writer := freeswitch.NewProfileWriter(h.Config.SIPProfilesPath)
	if !profile.Enabled {
		return writer.RemoveProfileFile(profile.ProfileName)
	}

	// If settings/domains are not loaded, fetch them
	var settings []models.SIPProfileSetting
	var domains []models.SIPProfileDomain

	if len(profile.Settings) > 0 {
		settings = profile.Settings
	} else {
		h.DB.Where("sip_profile_uuid = ?", profile.UUID).Find(&settings)
	}

	if len(profile.Domains) > 0 {
		domains = profile.Domains
	} else {
		h.DB.Where("sip_profile_uuid = ?", profile.UUID).Find(&domains)
	}

	return writer.WriteProfile(profile, settings, domains)
}

func (h *Handler) ListSIPProfiles(c *fiber.Ctx) error {
	// Dedup cleanup: remove duplicate settings (same profile + setting_name)
	// This fixes any historical duplication from GORM auto-cascade creates
	h.DB.Exec(`
		DELETE FROM sip_profile_settings
		WHERE id NOT IN (
			SELECT MIN(id) FROM sip_profile_settings
			GROUP BY sip_profile_uuid, setting_name
		)
	`)

	var profiles []models.SIPProfile
	if err := h.DB.Preload("Settings").Preload("Domains").Order("profile_name").Find(&profiles).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to retrieve SIP profiles"})
	}
	return c.JSON(fiber.Map{"data": profiles})
}

// SyncSIPProfiles ensures default profiles exist in the DB and syncs all profiles to disk.
// DB is the source of truth — profiles are seeded from built-in defaults, not imported from disk.
func (h *Handler) SyncSIPProfiles(c *fiber.Ctx) error {
	// Ensure default profiles exist
	if err := models.EnsureDefaultProfiles(h.DB); err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to ensure default profiles: " + err.Error()})
	}

	profilesPath := h.Config.SIPProfilesPath
	if profilesPath == "" {
		profilesPath = "/etc/freeswitch/sip_profiles"
	}

	// Sync DB profiles to disk
	syncer := freeswitch.NewProfileSyncer(profilesPath, h.DB)
	if err := syncer.SyncProfilesToFiles(); err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to sync profiles to disk: " + err.Error()})
	}

	// Return updated list
	var profiles []models.SIPProfile
	h.DB.Preload("Settings").Preload("Domains").Order("profile_name").Find(&profiles)

	return c.JSON(fiber.Map{
		"message": fmt.Sprintf("Sync complete. Found %d profiles in database.", len(profiles)),
		"data":    profiles,
		"path":    profilesPath,
	})
}

func (h *Handler) CreateSIPProfile(c *fiber.Ctx) error {
	var input models.SIPProfile
	if err := c.BodyParser(&input); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	if !jsonHasKey(c.Body(), "enabled") {
		input.Enabled = true
	}

	if err := validSofiaName("profile", input.ProfileName); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	// Stash settings/domains from payload before creating profile
	incomingSettings := input.Settings
	incomingDomains := input.Domains
	input.Settings = nil
	input.Domains = nil

	// A soft-deleted profile still holds the unique name
	h.purgeDeletedSIPProfile(input.ProfileName)

	// Create profile WITHOUT associations (prevents GORM auto-cascade duplication)
	if err := h.DB.Omit("Settings", "Domains").Create(&input).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create SIP profile"})
	}

	// Create settings explicitly
	if len(incomingSettings) > 0 {
		for i := range incomingSettings {
			incomingSettings[i].SIPProfileUUID = input.UUID
			incomingSettings[i].ID = 0
		}
		h.DB.Create(&incomingSettings)
		input.Settings = incomingSettings
	} else {
		// Add defaults if no settings provided
		var defaultSettings []models.SIPProfileSetting
		if input.ProfileName == "external" {
			defaultSettings = models.DefaultExternalProfileSettings()
		} else {
			defaultSettings = models.DefaultInternalProfileSettings()
		}
		for i := range defaultSettings {
			defaultSettings[i].SIPProfileUUID = input.UUID
		}
		if len(defaultSettings) > 0 {
			h.DB.Create(&defaultSettings)
			input.Settings = defaultSettings
		}
	}

	// Create domains explicitly
	if len(incomingDomains) > 0 {
		for i := range incomingDomains {
			incomingDomains[i].SIPProfileUUID = input.UUID
			incomingDomains[i].ID = 0
		}
		h.DB.Create(&incomingDomains)
		input.Domains = incomingDomains
	}

	// Write profile XML to disk (required for Sofia X-PRE-PROCESS)
	if err := h.writeSIPProfileToDisk(&input); err != nil {
		log.Printf("Failed to write SIP profile to disk: %v", err)
	}

	// A new profile has to be started; rescan only works on running ones
	h.applyProfileChange(nil, &profileRef{Name: input.ProfileName, Enabled: input.Enabled})

	return c.Status(http.StatusCreated).JSON(input)
}

func (h *Handler) GetSIPProfile(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid profile ID"})
	}

	var profile models.SIPProfile
	if err := h.DB.Preload("Settings").Preload("Domains").First(&profile, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "SIP profile not found"})
	}

	return c.JSON(profile)
}

func (h *Handler) UpdateSIPProfile(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid profile ID"})
	}

	var profile models.SIPProfile
	if err := h.DB.First(&profile, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "SIP profile not found"})
	}

	var input models.SIPProfile
	if err := c.BodyParser(&input); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	if err := validSofiaName("profile", input.ProfileName); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if input.ProfileName != profile.ProfileName && freeswitch.IsSystemProfile(profile.ProfileName) {
		return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "Cannot rename system profile: " + profile.ProfileName})
	}
	before := &profileRef{Name: profile.ProfileName, Enabled: profile.Enabled}
	if input.ProfileName != profile.ProfileName {
		var taken int64
		h.DB.Model(&models.SIPProfile{}).Where("profile_name = ?", input.ProfileName).Count(&taken)
		if taken > 0 {
			return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "A SIP profile named " + input.ProfileName + " already exists"})
		}
		// A soft-deleted profile still holds the unique name
		h.purgeDeletedSIPProfile(input.ProfileName)
	}

	// Use a transaction to ensure atomicity
	err = h.DB.Transaction(func(tx *gorm.DB) error {
		input.ID = uint(id)
		input.UUID = profile.UUID // Ensure UUID doesn't change

		// Update profile fields ONLY, ignoring associations to prevent auto-save duplication
		if err := tx.Omit("Settings", "Domains").Save(&input).Error; err != nil {
			return err
		}

		// Update settings if provided
		// Note: We always replace all settings if the list is present
		if input.Settings != nil {
			// Delete existing settings using struct for correct column name resolution
			if err := tx.Where(&models.SIPProfileSetting{SIPProfileUUID: profile.UUID}).Delete(&models.SIPProfileSetting{}).Error; err != nil {
				return err
			}

			// Create new settings
			if len(input.Settings) > 0 {
				for i := range input.Settings {
					input.Settings[i].SIPProfileUUID = profile.UUID
					// Ensure ID is zero to force create
					input.Settings[i].ID = 0
				}
				if err := tx.Create(&input.Settings).Error; err != nil {
					return err
				}
			}
		}

		// Update domains if provided
		if input.Domains != nil {
			// Delete existing domains using struct for correct column name resolution
			if err := tx.Where(&models.SIPProfileDomain{SIPProfileUUID: profile.UUID}).Delete(&models.SIPProfileDomain{}).Error; err != nil {
				return err
			}

			// Create new domains
			if len(input.Domains) > 0 {
				for i := range input.Domains {
					input.Domains[i].SIPProfileUUID = profile.UUID
					input.Domains[i].ID = 0
				}
				if err := tx.Create(&input.Domains).Error; err != nil {
					return err
				}
			}
		}

		// Update the profile object with the new associations for response
		profile = input
		return nil
	})

	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update SIP profile: " + err.Error()})
	}

	// Re-read the saved profile: `profile` still holds the values from
	// before the update (old name, old fields)
	var updated models.SIPProfile
	if err := h.DB.Preload("Settings").Preload("Domains").First(&updated, id).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to reload SIP profile"})
	}

	// A renamed profile leaves its old file behind
	if updated.ProfileName != before.Name {
		if err := freeswitch.NewProfileWriter(h.Config.SIPProfilesPath).RemoveProfileFile(before.Name); err != nil {
			log.Printf("Failed to remove old SIP profile file: %v", err)
		}
	}

	// Write updated profile XML to disk (required for Sofia X-PRE-PROCESS)
	if err := h.writeSIPProfileToDisk(&updated); err != nil {
		log.Printf("Failed to write SIP profile to disk: %v", err)
	}

	restartRequired := h.applyProfileChange(before, &profileRef{Name: updated.ProfileName, Enabled: updated.Enabled})

	return c.JSON(fiber.Map{
		"data":             updated,
		"restart_required": restartRequired,
		"message":          profileApplyMessage(restartRequired),
	})
}

func (h *Handler) DeleteSIPProfile(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid profile ID"})
	}

	var profile models.SIPProfile
	if err := h.DB.First(&profile, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "SIP profile not found"})
	}

	// Prevent deletion of system profiles (internal/external)
	if freeswitch.IsSystemProfile(profile.ProfileName) {
		return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "Cannot delete system profile: " + profile.ProfileName})
	}

	// Check for associated gateways
	var gatewayCount int64
	h.DB.Model(&models.Gateway{}).Where("profile_name = ?", profile.ProfileName).Count(&gatewayCount)
	if gatewayCount > 0 {
		return c.Status(http.StatusConflict).JSON(fiber.Map{
			"error":   "Cannot delete profile",
			"message": fmt.Sprintf("Profile has %d associated gateway(s). Remove them first.", gatewayCount),
		})
	}

	// Delete the profile's settings and domain entries
	h.DB.Where("sip_profile_uuid = ?", profile.UUID).Delete(&models.SIPProfileSetting{})
	h.DB.Where("sip_profile_uuid = ?", profile.UUID).Delete(&models.SIPProfileDomain{})

	if err := h.DB.Delete(&profile).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete SIP profile"})
	}

	// Delete profile XML file from disk
	writer := freeswitch.NewProfileWriter(h.Config.SIPProfilesPath)
	if err := writer.DeleteProfile(profile.ProfileName); err != nil {
		log.Printf("Failed to delete SIP profile from disk: %v", err)
	}

	// Removing the file does not stop a running profile
	h.applyProfileChange(&profileRef{Name: profile.ProfileName, Enabled: profile.Enabled}, nil)

	return c.JSON(fiber.Map{"message": "SIP profile deleted successfully"})
}

// =====================
// Sofia Control Commands
// =====================

// GetSofiaStatus returns the status of all Sofia profiles from FreeSWITCH
func (h *Handler) GetSofiaStatus(c *fiber.Ctx) error {
	if h.ESLManager == nil || !h.ESLManager.IsConnected() {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "FreeSWITCH ESL not connected"})
	}

	result, err := h.ESLManager.API("sofia status")
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to get sofia status: " + err.Error()})
	}

	return c.JSON(fiber.Map{"data": result})
}

// GetSofiaProfileStatus returns the status of a specific Sofia profile
func (h *Handler) GetSofiaProfileStatus(c *fiber.Ctx) error {
	profileName := c.Params("name")
	if profileName == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Profile name required"})
	}

	if h.ESLManager == nil || !h.ESLManager.IsConnected() {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "FreeSWITCH ESL not connected"})
	}

	result, err := h.ESLManager.API("sofia status profile " + profileName)
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to get profile status: " + err.Error()})
	}

	return c.JSON(fiber.Map{"data": result, "profile": profileName})
}

// GetSofiaProfileRegistrations returns the registrations for a specific Sofia profile
func (h *Handler) GetSofiaProfileRegistrations(c *fiber.Ctx) error {
	profileName := c.Params("name")
	if profileName == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Profile name required"})
	}

	if h.ESLManager == nil || !h.ESLManager.IsConnected() {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "FreeSWITCH ESL not connected"})
	}

	result, err := h.ESLManager.API("sofia status profile " + profileName + " reg")
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to get registrations: " + err.Error()})
	}

	return c.JSON(fiber.Map{"data": result, "profile": profileName})
}

// GetSofiaGatewayStatus returns gateway status for a profile
func (h *Handler) GetSofiaGatewayStatus(c *fiber.Ctx) error {
	profileName := c.Params("name")
	if profileName == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Profile name required"})
	}

	if h.ESLManager == nil || !h.ESLManager.IsConnected() {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "FreeSWITCH ESL not connected"})
	}

	result, err := h.ESLManager.API("sofia status gateway")
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to get gateway status: " + err.Error()})
	}

	return c.JSON(fiber.Map{"data": result})
}

// profileRestarts holds the profiles being restarted, so a second click
// waits for the first instead of stopping the profile mid-start.
var profileRestarts sync.Map

// RestartSofiaProfile stops a Sofia profile, waits for it to go, starts it
// and checks it stays up, then says how that went. It can take up to about
// a minute when the profile started moments ago or its ports are slow to
// close.
func (h *Handler) RestartSofiaProfile(c *fiber.Ctx) error {
	profileName := c.Params("name")
	if profileName == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Profile name required"})
	}
	if err := validSofiaName("profile", profileName); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	// A restart drops every call and registration on the profile
	if c.Query("confirm") != "true" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Restarting a profile drops its calls and registrations; repeat with ?confirm=true"})
	}

	if !fsConnected(h) {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "FreeSWITCH ESL not connected"})
	}
	if _, busy := profileRestarts.LoadOrStore(profileName, true); busy {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "Profile " + profileName + " is already restarting"})
	}
	defer profileRestarts.Delete(profileName)

	h.flushXMLCache()
	if err := h.restartProfile(profileName); err != nil {
		log.WithError(err).WithField("profile", profileName).Error("SIP profile restart failed")
		return c.Status(http.StatusBadGateway).JSON(fiber.Map{"error": "Restart failed: " + err.Error(), "profile": profileName})
	}
	return c.JSON(fiber.Map{"message": "Profile " + profileName + " restarted", "profile": profileName, "data": "Profile " + profileName + " is running"})
}

// StartSofiaProfile starts a stopped Sofia profile
// Uses BgAPI to avoid blocking — sofia start can take several seconds.
func (h *Handler) StartSofiaProfile(c *fiber.Ctx) error {
	profileName := c.Params("name")
	if profileName == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Profile name required"})
	}

	if h.ESLManager == nil || !h.ESLManager.IsConnected() {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "FreeSWITCH ESL not connected"})
	}

	jobUUID, err := h.ESLManager.BgAPI("sofia profile " + profileName + " start")
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to start profile: " + err.Error()})
	}

	return c.JSON(fiber.Map{
		"message":  "Profile start command sent",
		"data":     "Start command queued (background job: " + jobUUID + ")",
		"profile":  profileName,
		"job_uuid": jobUUID,
	})
}

// StopSofiaProfile stops a running Sofia profile
// Uses BgAPI to avoid blocking — sofia stop can take several seconds.
func (h *Handler) StopSofiaProfile(c *fiber.Ctx) error {
	profileName := c.Params("name")
	if profileName == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Profile name required"})
	}

	if h.ESLManager == nil || !h.ESLManager.IsConnected() {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "FreeSWITCH ESL not connected"})
	}

	jobUUID, err := h.ESLManager.BgAPI("sofia profile " + profileName + " stop")
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to stop profile: " + err.Error()})
	}

	return c.JSON(fiber.Map{
		"message":  "Profile stop command sent",
		"data":     "Stop command queued (background job: " + jobUUID + ")",
		"profile":  profileName,
		"job_uuid": jobUUID,
	})
}

// ReloadSofiaXML reloads FreeSWITCH XML configuration
func (h *Handler) ReloadSofiaXML(c *fiber.Ctx) error {
	if h.ESLManager == nil || !h.ESLManager.IsConnected() {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "FreeSWITCH ESL not connected"})
	}

	result, err := h.ESLManager.API("reloadxml")
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to reload XML: " + err.Error()})
	}

	return c.JSON(fiber.Map{"message": "XML configuration reloaded", "data": result})
}

// =====================
// System Settings & Status
// =====================

func (h *Handler) GetSystemSettings(c *fiber.Ctx) error {
	return c.JSON(fiber.Map{
		"server_host":     h.Config.ServerHost,
		"server_port":     h.Config.ServerPort,
		"db_host":         h.Config.DBHost,
		"freeswitch_host": h.Config.FreeSwitchHost,
	})
}

func (h *Handler) UpdateSystemSettings(c *fiber.Ctx) error {
	return c.Status(http.StatusNotImplemented).JSON(fiber.Map{"error": "Not implemented"})
}

func (h *Handler) GetSystemLogs(c *fiber.Ctx) error {
	return c.JSON(fiber.Map{"data": []interface{}{}, "message": "Not implemented"})
}

func (h *Handler) GetSystemStatus(c *fiber.Ctx) error {
	status := fiber.Map{
		"status":   "operational",
		"database": "connected",
	}

	// Add FreeSWITCH status if ESL manager is available
	if h.ESLManager != nil {
		status["freeswitch"] = h.ESLManager.FreeSwitchStatus()
	} else {
		status["freeswitch"] = fiber.Map{
			"esl_connected": false,
			"esl_running":   false,
			"message":       "ESL manager not initialized",
		}
	}

	return c.JSON(status)
}

func (h *Handler) GetSystemStats(c *fiber.Ctx) error {
	// Get database counts
	var tenantCount, userCount, extensionCount, gatewayCount int64
	h.DB.Model(&models.Tenant{}).Count(&tenantCount)
	h.DB.Model(&models.User{}).Count(&userCount)
	h.DB.Model(&models.Extension{}).Count(&extensionCount)
	h.DB.Model(&models.Gateway{}).Count(&gatewayCount)

	// Live stats from FreeSWITCH ESL
	activeChannels := int64(0)
	eslConnected := h.ESLManager != nil && h.ESLManager.IsConnected()

	// Registration counters
	totalRegs := int64(0)
	trunkOnline := int64(0)
	trunkTotal := gatewayCount

	if eslConnected {
		// Get active channel count
		if result, err := h.ESLManager.API("show channels count"); err == nil {
			// Output: "N total." — parse the number
			resultStr := strings.TrimSpace(result)
			lines := strings.Split(resultStr, "\n")
			for _, line := range lines {
				line = strings.TrimSpace(line)
				if strings.Contains(line, "total") {
					parts := strings.Fields(line)
					if len(parts) > 0 {
						if n, err := strconv.ParseInt(parts[0], 10, 64); err == nil {
							activeChannels = n
						}
					}
				}
			}
		}

		// Get registration counts from sofia status
		if result, err := h.ESLManager.API("sofia status"); err == nil {
			lines := strings.Split(result, "\n")
			for _, line := range lines {
				// Sofia status lines contain RUNNING and registration count
				if strings.Contains(line, "RUNNING") {
					fields := strings.Fields(line)
					// Typical line: "internal-ipv4  sip:mod_sofia@... RUNNING (0)"
					// The last field in parens is the registration count
					for _, f := range fields {
						if strings.HasPrefix(f, "(") && strings.HasSuffix(f, ")") {
							numStr := strings.Trim(f, "()")
							if n, err := strconv.ParseInt(numStr, 10, 64); err == nil {
								totalRegs += n
							}
						}
					}
				}
			}
		}

		// Get gateway status
		if result, err := h.ESLManager.API("sofia status gateway"); err == nil {
			lines := strings.Split(result, "\n")
			for _, line := range lines {
				line = strings.TrimSpace(line)
				if strings.Contains(line, "REGED") || strings.Contains(line, "NOREG") {
					if strings.Contains(line, "REGED") {
						trunkOnline++
					}
				}
			}
		}
	}

	// Count devices from DB (registered client registrations)
	var deskPhones, softphones, mobileApps int64
	h.DB.Model(&models.ClientRegistration{}).Where("endpoint_type = ? AND enabled = true", "desk_phone").Count(&deskPhones)
	h.DB.Model(&models.ClientRegistration{}).Where("endpoint_type = ? AND enabled = true", "web_client").Count(&softphones)
	h.DB.Model(&models.ClientRegistration{}).Where("endpoint_type = ? AND enabled = true", "mobile_app").Count(&mobileApps)

	deviceStats := fiber.Map{
		"desk_phones": fiber.Map{"total": deskPhones, "online": 0},
		"softphones":  fiber.Map{"total": softphones, "online": 0},
		"mobile":      fiber.Map{"total": mobileApps, "online": 0},
		"trunks":      fiber.Map{"total": trunkTotal, "online": trunkOnline},
	}

	// If ESL connected, set online counts from total registrations (best-effort split)
	if eslConnected && totalRegs > 0 {
		totalDevices := deskPhones + softphones + mobileApps
		if totalDevices > 0 {
			// Proportional split of actual registrations across device types
			deviceStats["desk_phones"] = fiber.Map{"total": deskPhones, "online": totalRegs * deskPhones / totalDevices}
			deviceStats["softphones"] = fiber.Map{"total": softphones, "online": totalRegs * softphones / totalDevices}
			deviceStats["mobile"] = fiber.Map{"total": mobileApps, "online": totalRegs * mobileApps / totalDevices}
		}
	}

	// System alerts — count recent error-level log entries
	var alertCount int64
	h.DB.Model(&models.AuditLog{}).Where("action = 'error' AND created_at > NOW() - INTERVAL '24 hours'").Count(&alertCount)

	return c.JSON(fiber.Map{
		"tenants":         tenantCount,
		"users":           userCount,
		"extensions":      extensionCount,
		"active_channels": activeChannels,
		"alerts":          alertCount,
		"gateways":        gatewayCount,
		"devices":         deviceStats,
		"esl_connected":   eslConnected,
		"registrations":   totalRegs,
	})
}

// =====================
// Messaging connectors (system)
// =====================

// connectorView is a connector as admins see it: no credentials, just
// whether they're set, plus its webhook URLs and whether it can send.
type connectorView struct {
	models.MessagingProvider
	HasAPIKey     bool   `json:"has_api_key"`
	HasWebhookKey bool   `json:"has_webhook_key"`
	HasAuthToken  bool   `json:"has_auth_token"`
	InboundURL    string `json:"inbound_url"`
	StatusURL     string `json:"status_url"`
	IsDefault     bool   `json:"is_default"`
	Ready         bool   `json:"ready"`
	Problem       string `json:"problem,omitempty"`
	Numbers       int64  `json:"numbers"`
	// SigningSecret is shown once: when CallSign made a new one.
	SigningSecret string `json:"signing_secret,omitempty"`
}

func (h *Handler) connectorView(c *models.MessagingProvider, defaultID uint) connectorView {
	base := ""
	if h.Config != nil {
		base = h.Config.PublicURL
	}
	path := "/api/webhooks/messaging/" + c.UUID.String()
	v := connectorView{
		MessagingProvider: *c,
		HasAPIKey:         c.APIKeyEncrypted != "",
		HasAuthToken:      c.APISecretEncrypted != "",
		InboundURL:        base + path + "/inbound",
		StatusURL:         base + path + "/status",
		IsDefault:         c.ID == defaultID,
	}
	if h.MsgManager != nil {
		v.HasWebhookKey = h.MsgManager.WebhookKey(c) != ""
	} else {
		v.HasWebhookKey = c.WebhookSecret != ""
	}
	if err := messaging.ConnectorReady(c, h.Config); err != nil {
		v.Problem = err.Error()
	} else if !v.HasWebhookKey {
		v.Problem = "no webhook key: inbound messages and delivery reports are refused"
	} else {
		v.Ready = true
	}
	var n1, n2 int64
	h.DB.Model(&models.MessagingNumber{}).Where("provider_id = ?", c.ID).Count(&n1)
	h.DB.Model(&models.Destination{}).Where("sms_provider_id = ?", c.ID).Count(&n2)
	v.Numbers = n1
	if n2 > n1 {
		v.Numbers = n2
	}
	return v
}

func (h *Handler) reloadMessaging() {
	if h.MsgManager != nil {
		h.MsgManager.Reload()
	}
}

func defaultConnectorID(db *gorm.DB) uint {
	if c := messaging.DefaultConnector(db); c != nil {
		return c.ID
	}
	return 0
}

func (h *Handler) ListMessagingProviders(c *fiber.Ctx) error {
	var providers []models.MessagingProvider
	if err := h.DB.Where("tenant_id IS NULL").Order("priority, id").Find(&providers).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to retrieve messaging connectors"})
	}
	def := defaultConnectorID(h.DB)
	out := make([]connectorView, len(providers))
	for i := range providers {
		out[i] = h.connectorView(&providers[i], def)
	}
	return c.JSON(fiber.Map{"data": out, "types": messaging.AdapterTypes()})
}

// connectorInput is what an admin sends. Credentials left out (or
// empty) keep what's saved; clear_* removes them.
type connectorInput struct {
	Name               *string `json:"name"`
	Type               *string `json:"type"`
	Priority           *int    `json:"priority"`
	Enabled            *bool   `json:"enabled"`
	SupportsMMS        *bool   `json:"supports_mms"`
	HandlesOptOut      *bool   `json:"handles_opt_out"`
	BaseURL            *string `json:"base_url"`
	MessagingProfileID *string `json:"messaging_profile_id"`
	AccountSID         *string `json:"account_sid"`
	AuthToken          string  `json:"auth_token"`
	APIKey             string  `json:"api_key"`
	WebhookKey         string  `json:"webhook_key"`
	ClearAPIKey        bool    `json:"clear_api_key"`
	ClearWebhookKey    bool    `json:"clear_webhook_key"`
	// NewSigningSecret makes a new signing secret (HTTP connectors).
	NewSigningSecret bool `json:"new_signing_secret"`

	madeSecret string // the secret made by apply, to show once
}

func (in *connectorInput) apply(p *models.MessagingProvider, creating bool) error {
	if in.Name != nil {
		p.Name = strings.TrimSpace(*in.Name)
	}
	if p.Name == "" {
		return errors.New("Give the connector a name")
	}
	if in.Type != nil && (creating || *in.Type != p.Type) {
		ok := false
		for _, t := range messaging.AdapterTypes() {
			ok = ok || t == *in.Type
		}
		if !ok {
			return fmt.Errorf("%q connectors aren't supported", *in.Type)
		}
		p.Type = *in.Type
	}
	if p.Type == "" {
		return errors.New("Choose the connector type")
	}
	if in.Priority != nil {
		p.Priority = *in.Priority
	}
	if in.Enabled != nil {
		p.Enabled = *in.Enabled
	}
	if in.HandlesOptOut != nil {
		p.HandlesOptOut = *in.HandlesOptOut
	}
	if in.SupportsMMS != nil {
		p.SupportsMMS = *in.SupportsMMS
	}
	if in.BaseURL != nil {
		u := strings.TrimRight(strings.TrimSpace(*in.BaseURL), "/")
		if u != "" && !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
			return errors.New("The API address must start with https://")
		}
		p.BaseURL = u
	}
	if in.MessagingProfileID != nil {
		p.MessagingProfileID = strings.TrimSpace(*in.MessagingProfileID)
	}
	if in.AccountSID != nil {
		p.AccountSID = strings.TrimSpace(*in.AccountSID)
	}
	if k := strings.TrimSpace(in.AuthToken); k != "" {
		p.APISecretEncrypted = models.SealSecret(k)
	}
	if in.ClearAPIKey {
		p.APIKeyEncrypted = ""
	}
	if k := strings.TrimSpace(in.APIKey); k != "" {
		p.APIKeyEncrypted = models.SealSecret(k)
	}
	if in.ClearWebhookKey {
		p.WebhookSecret = ""
	}
	if k := strings.TrimSpace(in.WebhookKey); k != "" {
		if err := messaging.CheckWebhookKey(p.Type, k); err != nil {
			return err
		}
		p.WebhookSecret = models.SealSecret(k)
	}
	// An HTTP connector signs both ways with its secret: make one when it
	// has none, or when asked to.
	if p.Type == models.ProviderCallSignHTTP && (in.NewSigningSecret || p.WebhookSecret == "") {
		in.madeSecret = events.NewSigningSecret()
		p.WebhookSecret = models.SealSecret(in.madeSecret)
	}
	return nil
}

func (h *Handler) CreateMessagingProvider(c *fiber.Ctx) error {
	var in connectorInput
	if err := json.Unmarshal(c.Body(), &in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	p := models.MessagingProvider{Enabled: true, SupportsSMS: true, VerifySignature: true, Priority: 10}
	if err := in.apply(&p, true); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	p.TenantID = nil
	if err := h.DB.Create(&p).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create messaging connector"})
	}
	if !p.Enabled { // the column defaults to true
		h.DB.Model(&p).Update("enabled", false)
	}
	h.reloadMessaging()
	v := h.connectorView(&p, defaultConnectorID(h.DB))
	v.SigningSecret = in.madeSecret
	return c.Status(http.StatusCreated).JSON(v)
}

func (h *Handler) systemConnector(c *fiber.Ctx) (*models.MessagingProvider, error) {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return nil, c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid connector ID"})
	}
	var p models.MessagingProvider
	if err := h.DB.Where("tenant_id IS NULL").First(&p, id).Error; err != nil {
		return nil, c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Messaging connector not found"})
	}
	return &p, nil
}

func (h *Handler) GetMessagingProvider(c *fiber.Ctx) error {
	p, err := h.systemConnector(c)
	if p == nil {
		return err
	}
	return c.JSON(h.connectorView(p, defaultConnectorID(h.DB)))
}

func (h *Handler) UpdateMessagingProvider(c *fiber.Ctx) error {
	p, err := h.systemConnector(c)
	if p == nil {
		return err
	}
	var in connectorInput
	if err := json.Unmarshal(c.Body(), &in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	if err := in.apply(p, false); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if err := h.DB.Select("*").Omit("id", "uuid", "created_at", "tenant_id").Save(p).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update messaging connector"})
	}
	h.reloadMessaging()
	v := h.connectorView(p, defaultConnectorID(h.DB))
	v.SigningSecret = in.madeSecret
	return c.JSON(v)
}

// MessagingProviderRequests lists a connector's last 100 requests:
// sends, and inbound and status webhooks.
// GET /system/messaging-providers/:id/requests
func (h *Handler) MessagingProviderRequests(c *fiber.Ctx) error {
	p, err := h.systemConnector(c)
	if p == nil {
		return err
	}
	var rows []models.MessagingConnectorLog
	q := h.DB.Where("connector_id = ?", p.ID)
	if k := c.Query("kind"); k != "" {
		q = q.Where("kind = ?", k)
	}
	q.Order("id DESC").Limit(100).Find(&rows)
	return c.JSON(fiber.Map{"data": rows})
}

// MakeDefaultMessagingProvider makes a connector the system default:
// it sorts first, ahead of every other system connector.
func (h *Handler) MakeDefaultMessagingProvider(c *fiber.Ctx) error {
	p, err := h.systemConnector(c)
	if p == nil {
		return err
	}
	err = h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.MessagingProvider{}).Where("tenant_id IS NULL AND id <> ? AND priority <= 0", p.ID).
			Update("priority", 1).Error; err != nil {
			return err
		}
		return tx.Model(p).Update("priority", 0).Error
	})
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to change the default connector"})
	}
	h.DB.First(p, p.ID)
	return c.JSON(h.connectorView(p, defaultConnectorID(h.DB)))
}

func (h *Handler) DeleteMessagingProvider(c *fiber.Ctx) error {
	p, err := h.systemConnector(c)
	if p == nil {
		return err
	}
	var n1, n2 int64
	h.DB.Model(&models.MessagingNumber{}).Where("provider_id = ?", p.ID).Count(&n1)
	h.DB.Model(&models.Destination{}).Where("sms_provider_id = ?", p.ID).Count(&n2)
	if n1+n2 > 0 {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "Numbers still use this connector: move them to another connector first"})
	}
	if err := h.DB.Delete(p).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete messaging connector"})
	}
	h.reloadMessaging()
	c.Status(http.StatusNoContent)
	return nil
}

// =====================
// Messaging numbers (system inventory)
// =====================

func (h *Handler) ListMessagingNumbers(c *fiber.Ctx) error {
	var numbers []models.MessagingNumber
	query := h.DB.Preload("Provider").Order("phone_number ASC")
	if providerID := c.Query("provider_id"); providerID != "" {
		query = query.Where("provider_id = ?", providerID)
	}
	if err := query.Find(&numbers).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to retrieve messaging numbers"})
	}
	return c.JSON(fiber.Map{"data": numbers})
}

// checkMessagingNumber normalises and checks a number before saving.
func (h *Handler) checkMessagingNumber(n *models.MessagingNumber) error {
	e164, err := messaging.SystemE164(n.PhoneNumber)
	if err != nil {
		return err
	}
	n.PhoneNumber = e164
	var p models.MessagingProvider
	if err := h.DB.Where("tenant_id IS NULL").First(&p, n.ProviderID).Error; err != nil {
		return errors.New("Choose a system connector")
	}
	if n.TenantID != nil {
		if *n.TenantID == 0 {
			n.TenantID = nil
		} else {
			var t models.Tenant
			if err := h.DB.First(&t, *n.TenantID).Error; err != nil {
				return errors.New("Tenant not found")
			}
		}
	}
	n.ExtensionID = nil // assignment to people is the tenant's (SMS number assignments)
	if err := messaging.CheckNumber(h.DB, n); err != nil {
		return errors.New("Another tenant already has this number as a DID")
	}
	var dup int64
	h.DB.Model(&models.MessagingNumber{}).Where("phone_number = ? AND id <> ?", n.PhoneNumber, n.ID).Count(&dup)
	if dup > 0 {
		return errors.New("That number is already in the list")
	}
	return nil
}

func (h *Handler) CreateMessagingNumber(c *fiber.Ctx) error {
	number := models.MessagingNumber{SMSEnabled: true, Enabled: true}
	if err := c.BodyParser(&number); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	if err := h.checkMessagingNumber(&number); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&number).Error; err != nil {
			return err
		}
		// Booleans that default to true in the column need writing when off.
		if err := tx.Model(&number).Select("sms_enabled", "mms_enabled", "enabled").Updates(&number).Error; err != nil {
			return err
		}
		return messaging.SyncNumber(tx, nil, &number)
	})
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create messaging number"})
	}
	return c.Status(http.StatusCreated).JSON(number)
}

func (h *Handler) UpdateMessagingNumber(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid number ID"})
	}
	var number models.MessagingNumber
	if err := h.DB.First(&number, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Messaging number not found"})
	}
	before := number
	if err := bindRecord(c, &number); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	number.Provider = nil
	if err := h.checkMessagingNumber(&number); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	err = h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Select("*").Omit("id", "uuid", "created_at").Save(&number).Error; err != nil {
			return err
		}
		return messaging.SyncNumber(tx, &before, &number)
	})
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update messaging number"})
	}
	return c.JSON(number)
}

func (h *Handler) DeleteMessagingNumber(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid number ID"})
	}
	var number models.MessagingNumber
	if err := h.DB.First(&number, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Messaging number not found"})
	}
	err = h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Delete(&number).Error; err != nil {
			return err
		}
		return messaging.SyncNumber(tx, &number, nil)
	})
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete messaging number"})
	}
	c.Status(http.StatusNoContent)
	return nil
}

func (h *Handler) ListGlobalDialplans(c *fiber.Ctx) error {
	var dialplans []models.Dialplan
	// Only get global dialplans (tenant_id is null)
	if err := h.DB.Where("tenant_id IS NULL").Preload("Details").Order("dialplan_order ASC").Find(&dialplans).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to retrieve dial plans"})
	}
	return c.JSON(fiber.Map{"data": dialplans})
}

func (h *Handler) CreateGlobalDialplan(c *fiber.Ctx) error {
	var dialplan models.Dialplan
	if err := c.BodyParser(&dialplan); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	// Ensure it's a global dialplan
	dialplan.TenantID = nil

	if err := h.DB.Create(&dialplan).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create dial plan"})
	}

	return c.Status(http.StatusCreated).JSON(dialplan)
}

func (h *Handler) GetGlobalDialplan(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid dial plan ID"})
	}

	var dialplan models.Dialplan
	if err := h.DB.Where("tenant_id IS NULL").Preload("Details").First(&dialplan, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Dial plan not found"})
	}

	return c.JSON(dialplan)
}

func (h *Handler) UpdateGlobalDialplan(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid dial plan ID"})
	}

	var dialplan models.Dialplan
	if err := h.DB.Where("tenant_id IS NULL").First(&dialplan, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Dial plan not found"})
	}

	var input models.Dialplan
	if err := c.BodyParser(&input); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	err = h.DB.Transaction(func(tx *gorm.DB) error {
		input.ID = uint(id)
		input.UUID = dialplan.UUID
		input.TenantID = nil // Keep as global dialplan

		// Update dialplan fields only, skip associations to prevent auto-save duplication
		if err := tx.Omit("Details").Save(&input).Error; err != nil {
			return err
		}

		// Replace details if provided (delete old + create new)
		if input.Details != nil {
			if err := tx.Where("dialplan_uuid = ?", dialplan.UUID).Delete(&models.DialplanDetail{}).Error; err != nil {
				return err
			}
			if len(input.Details) > 0 {
				for i := range input.Details {
					input.Details[i].DialplanUUID = dialplan.UUID
					input.Details[i].ID = 0 // Force create
				}
				if err := tx.Create(&input.Details).Error; err != nil {
					return err
				}
			}
		}

		dialplan = input
		return nil
	})

	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update dial plan: " + err.Error()})
	}

	// Reload FreeSWITCH so updated dialplan is active
	h.reloadXML()

	return c.JSON(dialplan)
}

func (h *Handler) DeleteGlobalDialplan(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid dial plan ID"})
	}

	var dialplan models.Dialplan
	if err := h.DB.Where("tenant_id IS NULL").First(&dialplan, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Dial plan not found"})
	}

	// Also delete related details
	h.DB.Where("dialplan_uuid = ?", dialplan.UUID).Delete(&models.DialplanDetail{})

	if err := h.DB.Delete(&dialplan).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete dial plan"})
	}

	c.Status(http.StatusNoContent)
	return nil
}

// =====================
// Access Control Lists (ACLs)
// =====================

func (h *Handler) ListACLs(c *fiber.Ctx) error {
	var acls []models.ACL
	if err := h.DB.Preload("Nodes", func(db *gorm.DB) *gorm.DB {
		return db.Order("priority ASC")
	}).Find(&acls).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to retrieve ACLs"})
	}
	return c.JSON(fiber.Map{"data": acls})
}

func (h *Handler) CreateACL(c *fiber.Ctx) error {
	var acl models.ACL
	if err := c.BodyParser(&acl); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	// Stash nodes before creating to prevent GORM auto-cascade
	incomingNodes := acl.Nodes
	acl.Nodes = nil

	if err := h.DB.Omit("Nodes").Create(&acl).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create ACL"})
	}

	// Create nodes explicitly
	if len(incomingNodes) > 0 {
		for i := range incomingNodes {
			incomingNodes[i].ACLUUID = acl.UUID
			incomingNodes[i].ID = 0
		}
		h.DB.Create(&incomingNodes)
		acl.Nodes = incomingNodes
	}

	h.reloadACL()
	return c.Status(http.StatusCreated).JSON(acl)
}

func (h *Handler) GetACL(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid ACL ID"})
	}

	var acl models.ACL
	if err := h.DB.Preload("Nodes", func(db *gorm.DB) *gorm.DB {
		return db.Order("priority ASC")
	}).First(&acl, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "ACL not found"})
	}

	return c.JSON(acl)
}

func (h *Handler) UpdateACL(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid ACL ID"})
	}

	var acl models.ACL
	if err := h.DB.First(&acl, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "ACL not found"})
	}

	var input models.ACL
	if err := c.BodyParser(&input); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	err = h.DB.Transaction(func(tx *gorm.DB) error {
		// Update ACL fields only, omit nodes to prevent cascade
		input.ID = uint(id)
		input.UUID = acl.UUID // Preserve UUID
		if err := tx.Omit("Nodes").Save(&input).Error; err != nil {
			return err
		}

		// Replace nodes if provided in payload
		if input.Nodes != nil {
			// Delete existing nodes
			if err := tx.Where("acl_uuid = ?", acl.UUID).Delete(&models.ACLNode{}).Error; err != nil {
				return err
			}
			// Create new nodes
			if len(input.Nodes) > 0 {
				for i := range input.Nodes {
					input.Nodes[i].ACLUUID = acl.UUID
					input.Nodes[i].ID = 0
				}
				if err := tx.Create(&input.Nodes).Error; err != nil {
					return err
				}
			}
		}

		acl = input
		return nil
	})

	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update ACL: " + err.Error()})
	}

	h.reloadACL()
	return c.JSON(acl)
}

func (h *Handler) DeleteACL(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid ACL ID"})
	}

	var acl models.ACL
	if err := h.DB.First(&acl, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "ACL not found"})
	}

	// Delete associated nodes
	h.DB.Where("acl_uuid = ?", acl.UUID).Delete(&models.ACLNode{})

	if err := h.DB.Delete(&acl).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete ACL"})
	}

	h.reloadACL()
	return c.JSON(fiber.Map{"message": "ACL deleted successfully"})
}

func (h *Handler) CreateACLNode(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid ACL ID"})
	}

	var acl models.ACL
	if err := h.DB.First(&acl, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "ACL not found"})
	}

	var node models.ACLNode
	if err := c.BodyParser(&node); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	node.ACLUUID = acl.UUID

	if err := h.DB.Create(&node).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create ACL node"})
	}

	return c.Status(http.StatusCreated).JSON(node)
}

func (h *Handler) UpdateACLNode(c *fiber.Ctx) error {
	nodeId, err := strconv.Atoi(c.Params("nodeId"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid node ID"})
	}

	var node models.ACLNode
	if err := h.DB.First(&node, nodeId).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "ACL node not found"})
	}

	if err := bindRecord(c, &node); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	if err := h.DB.Save(&node).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update ACL node"})
	}

	return c.JSON(node)
}

func (h *Handler) DeleteACLNode(c *fiber.Ctx) error {
	nodeId, err := strconv.Atoi(c.Params("nodeId"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid node ID"})
	}

	var node models.ACLNode
	if err := h.DB.First(&node, nodeId).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "ACL node not found"})
	}

	if err := h.DB.Delete(&node).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete ACL node"})
	}

	return c.JSON(fiber.Map{"message": "ACL node deleted successfully"})
}

// =====================
// System Numbers (All Tenants)
// =====================

func (h *Handler) ListAllNumbers(c *fiber.Ctx) error {
	var numbers []models.Destination

	// Get all numbers across all tenants with tenant info
	if err := h.DB.Preload("Tenant").Order("destination_number ASC").Find(&numbers).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to retrieve numbers"})
	}

	return c.JSON(fiber.Map{"data": numbers})
}

// =====================
// Security - Banned IPs
// =====================

type BannedIPRequest struct {
	IP       string `json:"ip"`
	Jail     string `json:"jail"`
	Failures int    `json:"failures"`
	BannedAt string `json:"banned_at"`
	Action   string `json:"action"` // "ban" or "unban"
}

// ReportBannedIP receives reports from fail2ban (internal API) when it bans
// or unbans an IP on the host. fail2ban enforces these bans itself; CallSign
// only records them so they show in the admin UI.
func (h *Handler) ReportBannedIP(c *fiber.Ctx) error {
	var req BannedIPRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if net.ParseIP(strings.TrimSpace(req.IP)) == nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "invalid ip"})
	}
	jail := req.Jail
	if jail == "" || jail == security.SourceSentry || jail == security.SourceManual {
		jail = "fail2ban"
	}

	if req.Action == "unban" {
		now := time.Now()
		h.DB.Model(&models.BannedIP{}).
			Where("ip = ? AND status = ? AND source = ?", req.IP, "banned", jail).
			Updates(map[string]interface{}{"status": "unbanned", "unbanned_at": now, "unban_reason": "fail2ban"})
		return c.JSON(fiber.Map{"message": "IP unbanned", "ip": req.IP})
	}

	bannedIP := models.BannedIP{
		IP:         req.IP,
		Source:     jail,
		Reason:     "SIP brute force attempt (fail2ban)",
		Failures:   req.Failures,
		Status:     "banned",
		TargetType: "sip",
	}
	if err := h.DB.Create(&bannedIP).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to record ban"})
	}
	return c.Status(http.StatusCreated).JSON(fiber.Map{"message": "IP banned", "data": bannedIP})
}

// actorName returns the logged-in user's name for audit text
func actorName(c *fiber.Ctx) string {
	if claims := middleware.GetClaims(c); claims != nil {
		return claims.Username
	}
	return ""
}

// GetSecurityStatus returns the IP sentry's settings and counters
func (h *Handler) GetSecurityStatus(c *fiber.Ctx) error {
	if h.Sentry == nil {
		return c.JSON(fiber.Map{"data": fiber.Map{"enabled": false}})
	}
	return c.JSON(fiber.Map{"data": h.Sentry.Metrics()})
}

// ListBannedIPs returns banned IPs (?status=banned|unbanned|all)
func (h *Handler) ListBannedIPs(c *fiber.Ctx) error {
	var bannedIPs []models.BannedIP

	query := h.DB.Order("banned_at DESC")
	status := c.Query("status", "banned")
	if status != "all" {
		query = query.Where("status = ?", status)
	}
	if err := query.Limit(1000).Find(&bannedIPs).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to retrieve banned IPs"})
	}
	return c.JSON(fiber.Map{"data": bannedIPs})
}

type manualBanRequest struct {
	IP       string `json:"ip"`
	Reason   string `json:"reason"`
	Duration string `json:"duration"` // Go duration such as "24h"; empty = permanent
}

// BanIP bans an IP manually through the IP sentry
func (h *Handler) BanIP(c *fiber.Ctx) error {
	if h.Sentry == nil {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "IP sentry is disabled (SENTRY_ENABLED=false)"})
	}
	var req manualBanRequest
	if err := c.BodyParser(&req); err != nil || strings.TrimSpace(req.IP) == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "ip is required"})
	}
	var dur *time.Duration
	if req.Duration != "" {
		d, err := time.ParseDuration(req.Duration)
		if err != nil || d <= 0 {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "invalid duration (e.g. \"24h\"; empty = permanent)"})
		}
		dur = &d
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		reason = "manual ban"
	}
	if user := actorName(c); user != "" {
		reason += " (by " + user + ")"
	}
	if err := h.Sentry.BanManual(req.IP, reason, dur); err != nil {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": err.Error()})
	}
	return c.Status(http.StatusCreated).JSON(fiber.Map{"message": "IP banned", "ip": req.IP})
}

// UnbanIP lifts a ban. Sentry and manual bans are removed from the firewall;
// fail2ban bans must be lifted with fail2ban on the host, which then reports
// the unban back.
func (h *Handler) UnbanIP(c *fiber.Ctx) error {
	ip := c.Params("ip")

	if h.Sentry != nil {
		reason := "manual unban"
		if user := actorName(c); user != "" {
			reason += " by " + user
		}
		err := h.Sentry.Unban(ip, reason)
		if err == nil {
			return c.JSON(fiber.Map{"message": "IP unbanned", "ip": ip})
		}
		if !errors.Is(err, security.ErrNotBanned) {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
		}
	}

	var f2b models.BannedIP
	if err := h.DB.Where("ip = ? AND status = ? AND source NOT IN ?", ip, "banned",
		[]string{security.SourceSentry, security.SourceManual}).First(&f2b).Error; err == nil {
		return c.Status(http.StatusConflict).JSON(fiber.Map{
			"error": "This IP is banned by fail2ban on the host. Run: fail2ban-client set " + f2b.Source + " unbanip " + ip,
		})
	}
	return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "IP not found or already unbanned"})
}

// =====================
// System Device Templates
// =====================

// ListSystemDeviceTemplates returns all system (global) device templates
func (h *Handler) ListSystemDeviceTemplates(c *fiber.Ctx) error {
	var templates []models.DeviceTemplate

	query := h.DB.Where("tenant_id IS NULL")

	// Filter by manufacturer
	if manufacturer := c.Query("manufacturer"); manufacturer != "" {
		query = query.Where("manufacturer = ?", manufacturer)
	}

	query.Order("manufacturer, model, name").Find(&templates)

	// Add device counts
	for i := range templates {
		h.DB.Model(&models.Device{}).Where("template_id = ?", templates[i].ID).Count(&templates[i].DeviceCount)
	}
	models.AnnotateDeviceTemplates(h.DB, templates)

	return c.JSON(fiber.Map{"data": templates})
}

// CreateSystemDeviceTemplate creates a new system template
func (h *Handler) CreateSystemDeviceTemplate(c *fiber.Ctx) error {
	var tmpl models.DeviceTemplate
	if err := c.BodyParser(&tmpl); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}

	// System templates have no tenant; nested parent/firmware objects are
	// not saved.
	tmpl.ID = 0
	tmpl.TenantID = nil
	tmpl.Parent = nil
	tmpl.Firmware = nil
	tmpl.IsSystem = true
	tmpl.SourceKey, tmpl.SourceVersion, tmpl.SourceHash = "", 0, ""
	if err := validateDeviceTemplate(&tmpl); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	if err := h.DB.Omit(clause.Associations).Create(&tmpl).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create template"})
	}

	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": tmpl, "message": "System template created"})
}

// GetSystemDeviceTemplate returns a single system template
func (h *Handler) GetSystemDeviceTemplate(c *fiber.Ctx) error {
	id := c.Params("id")

	var tmpl models.DeviceTemplate
	if err := h.DB.Where("id = ? AND tenant_id IS NULL", id).
		Preload("Firmware").
		First(&tmpl).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Template not found"})
	}
	list := []models.DeviceTemplate{tmpl}
	models.AnnotateDeviceTemplates(h.DB, list)

	return c.JSON(fiber.Map{"data": list[0]})
}

// UpdateSystemDeviceTemplate updates a system template
func (h *Handler) UpdateSystemDeviceTemplate(c *fiber.Ctx) error {
	id := c.Params("id")

	var tmpl models.DeviceTemplate
	if err := h.DB.Where("id = ? AND tenant_id IS NULL", id).First(&tmpl).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Template not found"})
	}

	var input models.DeviceTemplate
	if err := c.BodyParser(&input); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}

	check := input
	if err := validateDeviceTemplate(&check); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	updates := map[string]interface{}{
		"name":            input.Name,
		"description":     input.Description,
		"manufacturer":    input.Manufacturer,
		"model":           input.Model,
		"family":          input.Family,
		"config_template": input.ConfigTemplate,
		"config_type":     input.ConfigType,
		"firmware_id":     input.FirmwareID,
		"enabled":         input.Enabled,
	}

	h.DB.Model(&tmpl).Updates(updates)

	return c.JSON(fiber.Map{"data": tmpl, "message": "Template updated"})
}

// DeleteSystemDeviceTemplate deletes a system template
func (h *Handler) DeleteSystemDeviceTemplate(c *fiber.Ctx) error {
	id := c.Params("id")

	// Check if any devices are using this template
	var count int64
	h.DB.Model(&models.Device{}).Where("template_id = ?", id).Count(&count)
	if count > 0 {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "Template is in use by devices", "device_count": count})
	}

	result := h.DB.Where("id = ? AND tenant_id IS NULL", id).Delete(&models.DeviceTemplate{})
	if result.RowsAffected == 0 {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Template not found"})
	}

	return c.JSON(fiber.Map{"message": "Template deleted"})
}

// =====================
// Firmware Management
// =====================

// ListFirmware returns all firmware files
func (h *Handler) ListFirmware(c *fiber.Ctx) error {
	var firmware []models.Firmware

	query := h.DB.Where("enabled = ?", true)

	// Filter by manufacturer
	if manufacturer := c.Query("manufacturer"); manufacturer != "" {
		query = query.Where("manufacturer = ?", manufacturer)
	}

	// Filter by model/family
	if model := c.Query("model"); model != "" {
		query = query.Where("model = ? OR family = ?", model, model)
	}

	query.Order("manufacturer, model, version DESC").Find(&firmware)

	return c.JSON(fiber.Map{"data": firmware})
}

// CreateFirmware creates a new firmware entry
func (h *Handler) CreateFirmware(c *fiber.Ctx) error {
	var fw models.Firmware
	if err := c.BodyParser(&fw); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}

	if err := h.DB.Create(&fw).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create firmware entry"})
	}

	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": fw, "message": "Firmware created"})
}

// GetFirmware returns a single firmware entry
func (h *Handler) GetFirmware(c *fiber.Ctx) error {
	id := c.Params("id")

	var fw models.Firmware
	if err := h.DB.First(&fw, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Firmware not found"})
	}

	return c.JSON(fiber.Map{"data": fw})
}

// UpdateFirmware updates a firmware entry
func (h *Handler) UpdateFirmware(c *fiber.Ctx) error {
	id := c.Params("id")

	var fw models.Firmware
	if err := h.DB.First(&fw, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Firmware not found"})
	}

	var input models.Firmware
	if err := c.BodyParser(&input); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}

	updates := map[string]interface{}{
		"manufacturer":  input.Manufacturer,
		"model":         input.Model,
		"family":        input.Family,
		"version":       input.Version,
		"release_date":  input.ReleaseDate,
		"release_notes": input.ReleaseNotes,
		"is_default":    input.IsDefault,
		"enabled":       input.Enabled,
	}

	h.DB.Model(&fw).Updates(updates)

	return c.JSON(fiber.Map{"data": fw, "message": "Firmware updated"})
}

// DeleteFirmware deletes a firmware entry
func (h *Handler) DeleteFirmware(c *fiber.Ctx) error {
	id := c.Params("id")

	// Check if any templates are using this firmware
	var count int64
	h.DB.Model(&models.DeviceTemplate{}).Where("firmware_id = ?", id).Count(&count)
	if count > 0 {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "Firmware is referenced by templates", "template_count": count})
	}

	result := h.DB.Delete(&models.Firmware{}, id)
	if result.RowsAffected == 0 {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Firmware not found"})
	}

	return c.JSON(fiber.Map{"message": "Firmware deleted"})
}

// SetDefaultFirmware sets a firmware as the default for its model
func (h *Handler) SetDefaultFirmware(c *fiber.Ctx) error {
	id := c.Params("id")

	var fw models.Firmware
	if err := h.DB.First(&fw, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Firmware not found"})
	}

	// Clear default flag for same manufacturer/model
	h.DB.Model(&models.Firmware{}).
		Where("manufacturer = ? AND (model = ? OR family = ?)", fw.Manufacturer, fw.Model, fw.Family).
		Update("is_default", false)

	// Set this one as default
	h.DB.Model(&fw).Update("is_default", true)

	return c.JSON(fiber.Map{"message": "Firmware set as default"})
}

// UploadFirmware handles firmware file upload
func (h *Handler) UploadFirmware(c *fiber.Ctx) error {
	// Get firmware ID
	id := c.Params("id")

	var fw models.Firmware
	if err := h.DB.First(&fw, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Firmware not found"})
	}

	// Get file
	header, err := c.FormFile("file")
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "File is required"})
	}
	file, err := header.Open()
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to open file"})
	}
	defer file.Close()

	// Use configured firmware path or default
	firmwareBasePath := h.Config.FirmwarePath
	if firmwareBasePath == "" {
		firmwareBasePath = "/usr/share/freeswitch/firmware"
	}

	// Sanitize manufacturer name for directory
	safeManufacturer := strings.ToLower(strings.ReplaceAll(fw.Manufacturer, " ", "_"))
	safeManufacturer = strings.ReplaceAll(safeManufacturer, "/", "_")

	// Create directory structure: firmware_path/manufacturer/model/
	safeModel := strings.ToLower(strings.ReplaceAll(fw.Model, " ", "_"))
	safeModel = strings.ReplaceAll(safeModel, "/", "_")
	dirPath := filepath.Join(firmwareBasePath, safeManufacturer, safeModel)

	if err := os.MkdirAll(dirPath, 0755); err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create firmware directory"})
	}

	// Sanitize filename
	safeFilename := strings.ReplaceAll(header.Filename, "..", "_")
	fullPath := filepath.Join(dirPath, safeFilename)

	// Create destination file
	dst, err := os.Create(fullPath)
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create file"})
	}
	defer dst.Close()

	// Copy file content
	written, err := io.Copy(dst, file)
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save file"})
	}

	// Relative path for storage (from firmware base)
	relativePath := filepath.Join(safeManufacturer, safeModel, safeFilename)

	// Update firmware record
	h.DB.Model(&fw).Updates(map[string]interface{}{
		"file_path": relativePath,
		"file_name": safeFilename,
		"file_size": written,
	})

	return c.JSON(fiber.Map{
		"message":   "Firmware file uploaded",
		"path":      relativePath,
		"full_path": fullPath,
		"size":      written,
	})
}

// =====================
// System Numbers (centralized pool)
// =====================

func (h *Handler) ListSystemNumbers(c *fiber.Ctx) error {
	var numbers []models.SystemNumber

	query := h.DB.Preload("Tenant").Preload("NumberGroup").Order("phone_number ASC")

	// Optional filters
	if status := c.Query("status"); status != "" {
		query = query.Where("status = ?", status)
	}
	if tenantID := c.Query("tenant_id"); tenantID != "" {
		query = query.Where("tenant_id = ?", tenantID)
	}
	if groupID := c.Query("group_id"); groupID != "" {
		query = query.Where("number_group_id = ?", groupID)
	}

	if err := query.Find(&numbers).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to retrieve system numbers"})
	}

	return c.JSON(fiber.Map{"data": numbers})
}

func (h *Handler) CreateSystemNumber(c *fiber.Ctx) error {
	var number models.SystemNumber
	if err := c.BodyParser(&number); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	// Normalize to E.164
	number.PhoneNumber = normalizeToE164(number.PhoneNumber)

	// Check for duplicates
	var existing models.SystemNumber
	if err := h.DB.Where("phone_number = ?", number.PhoneNumber).First(&existing).Error; err == nil {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "This number already exists in the system"})
	}

	// Set initial status
	if number.TenantID != nil {
		number.Status = models.NumberStatusAssigned
	} else {
		number.Status = models.NumberStatusAvailable
	}

	if err := h.DB.Create(&number).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create system number"})
	}

	// If assigned to a tenant on creation, auto-create Destination
	if number.TenantID != nil {
		dest := models.Destination{
			TenantID:          *number.TenantID,
			DestinationNumber: number.PhoneNumber,
			Description:       number.Description,
			Enabled:           true,
			Context:           "public",
		}
		if err := h.DB.Create(&dest).Error; err == nil {
			h.DB.Model(&number).Update("destination_id", dest.ID)
		}
	}

	// Reload with associations
	h.DB.Preload("Tenant").Preload("NumberGroup").First(&number, number.ID)

	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": number})
}

func (h *Handler) GetSystemNumber(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid number ID"})
	}

	var number models.SystemNumber
	if err := h.DB.Preload("Tenant").Preload("NumberGroup").Preload("Destination").First(&number, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "System number not found"})
	}

	return c.JSON(fiber.Map{"data": number})
}

func (h *Handler) UpdateSystemNumber(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid number ID"})
	}

	var number models.SystemNumber
	if err := h.DB.First(&number, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "System number not found"})
	}

	if err := bindRecord(c, &number); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	number.ID = uint(id)
	if err := h.DB.Save(&number).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update system number"})
	}

	h.DB.Preload("Tenant").Preload("NumberGroup").First(&number, id)
	return c.JSON(fiber.Map{"data": number})
}

func (h *Handler) DeleteSystemNumber(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid number ID"})
	}

	var number models.SystemNumber
	if err := h.DB.First(&number, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "System number not found"})
	}

	// Clean up associated Destination if exists
	if number.DestinationID != nil {
		h.DB.Delete(&models.Destination{}, *number.DestinationID)
	}

	// Clean up location references
	h.DB.Model(&models.Location{}).Where("system_number_id = ?", number.ID).Update("system_number_id", nil)

	h.DB.Delete(&number)
	return c.JSON(fiber.Map{"message": "System number deleted"})
}

// AssignNumberToTenant assigns a system number to a tenant and creates a Destination
func (h *Handler) AssignNumberToTenant(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid number ID"})
	}

	var input struct {
		TenantID uint `json:"tenant_id"`
	}
	if err := c.BodyParser(&input); err != nil || input.TenantID == 0 {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "tenant_id is required"})
	}

	var number models.SystemNumber
	if err := h.DB.First(&number, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "System number not found"})
	}

	// Verify tenant exists
	var tenant models.Tenant
	if err := h.DB.First(&tenant, input.TenantID).Error; err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Tenant not found"})
	}

	// If already assigned to a different tenant, clean up old Destination
	if number.TenantID != nil && *number.TenantID != input.TenantID && number.DestinationID != nil {
		h.DB.Delete(&models.Destination{}, *number.DestinationID)
	}

	// Create Destination for the tenant
	dest := models.Destination{
		TenantID:          input.TenantID,
		DestinationNumber: number.PhoneNumber,
		Description:       number.Description,
		Enabled:           true,
		Context:           "public",
	}
	if err := h.DB.Create(&dest).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create destination"})
	}

	// Update the system number
	h.DB.Model(&number).Updates(map[string]interface{}{
		"tenant_id":      input.TenantID,
		"destination_id": dest.ID,
		"status":         models.NumberStatusAssigned,
	})

	h.reloadXML()

	h.DB.Preload("Tenant").Preload("NumberGroup").Preload("Destination").First(&number, id)
	return c.JSON(fiber.Map{"data": number, "message": "Number assigned to tenant"})
}

// UnassignNumber removes a system number from a tenant
func (h *Handler) UnassignNumber(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid number ID"})
	}

	var number models.SystemNumber
	if err := h.DB.First(&number, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "System number not found"})
	}

	if number.TenantID == nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Number is not assigned to any tenant"})
	}

	// Remove location references for this number
	h.DB.Model(&models.Location{}).Where("system_number_id = ?", number.ID).Update("system_number_id", nil)

	// Delete the Destination
	if number.DestinationID != nil {
		h.DB.Delete(&models.Destination{}, *number.DestinationID)
	}

	// Clear assignment
	h.DB.Model(&number).Updates(map[string]interface{}{
		"tenant_id":      nil,
		"destination_id": nil,
		"status":         models.NumberStatusAvailable,
	})

	h.reloadXML()

	return c.JSON(fiber.Map{"message": "Number unassigned from tenant"})
}

// =====================
// Number Groups
// =====================

func (h *Handler) ListNumberGroups(c *fiber.Ctx) error {
	var groups []models.NumberGroup
	if err := h.DB.Preload("DefaultGateway").Preload("MessagingProvider").Preload("RoutingRules", func(db *gorm.DB) *gorm.DB {
		return db.Order("priority ASC")
	}).Order("name ASC").Find(&groups).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to retrieve number groups"})
	}

	// Add number count for each group
	type GroupWithCount struct {
		models.NumberGroup
		NumberCount int64 `json:"number_count"`
	}
	var result []GroupWithCount
	for _, g := range groups {
		var count int64
		h.DB.Model(&models.SystemNumber{}).Where("number_group_id = ?", g.ID).Count(&count)
		result = append(result, GroupWithCount{NumberGroup: g, NumberCount: count})
	}

	return c.JSON(fiber.Map{"data": result})
}

func (h *Handler) CreateNumberGroup(c *fiber.Ctx) error {
	var group models.NumberGroup
	if err := c.BodyParser(&group); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	if err := h.DB.Create(&group).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create number group"})
	}

	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": group})
}

func (h *Handler) GetNumberGroup(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid group ID"})
	}

	var group models.NumberGroup
	if err := h.DB.Preload("DefaultGateway").Preload("MessagingProvider").Preload("RoutingRules", func(db *gorm.DB) *gorm.DB {
		return db.Preload("Gateway").Order("priority ASC")
	}).First(&group, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Number group not found"})
	}

	return c.JSON(fiber.Map{"data": group})
}

func (h *Handler) UpdateNumberGroup(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid group ID"})
	}

	var group models.NumberGroup
	if err := h.DB.First(&group, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Number group not found"})
	}

	if err := bindRecord(c, &group); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	group.ID = uint(id)
	if err := h.DB.Save(&group).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update number group"})
	}

	return c.JSON(fiber.Map{"data": group})
}

func (h *Handler) DeleteNumberGroup(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid group ID"})
	}

	// Unlink numbers from this group first
	h.DB.Model(&models.SystemNumber{}).Where("number_group_id = ?", id).Update("number_group_id", nil)

	if err := h.DB.Delete(&models.NumberGroup{}, id).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete number group"})
	}

	return c.JSON(fiber.Map{"message": "Number group deleted"})
}

// ReorderGroupGateways updates the gateway priority list for a number group
func (h *Handler) ReorderGroupGateways(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid group ID"})
	}

	var group models.NumberGroup
	if err := h.DB.First(&group, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Number group not found"})
	}

	var input struct {
		GatewayPriorities models.GatewayPriorityList `json:"gateway_priorities"`
	}
	if err := c.BodyParser(&input); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	h.DB.Model(&group).Update("gateway_priorities", input.GatewayPriorities)

	return c.JSON(fiber.Map{"data": group, "message": "Gateway priorities updated"})
}

// =====================
// Outbound Routing Rules (per Number Group)
// =====================

// ListRoutingRules returns all routing rules for a number group
func (h *Handler) ListRoutingRules(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid group ID"})
	}

	// Verify group exists
	var group models.NumberGroup
	if err := h.DB.First(&group, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Number group not found"})
	}

	var rules []models.OutboundRoutingRule
	if err := h.DB.Where("number_group_id = ?", id).Preload("Gateway").Order("priority ASC").Find(&rules).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to retrieve routing rules"})
	}

	return c.JSON(fiber.Map{"data": rules})
}

// CreateRoutingRule creates a new routing rule for a number group
func (h *Handler) CreateRoutingRule(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid group ID"})
	}

	// Verify group exists
	var group models.NumberGroup
	if err := h.DB.First(&group, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Number group not found"})
	}

	var rule models.OutboundRoutingRule
	if err := c.BodyParser(&rule); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	// Force parent association
	rule.NumberGroupID = uint(id)

	// Validate required fields
	if rule.Name == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Rule name is required"})
	}
	if rule.Pattern == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Pattern is required"})
	}

	// Auto-fill gateway name if ID is provided
	if rule.GatewayID != nil && rule.GatewayName == "" {
		var gw models.Gateway
		if err := h.DB.First(&gw, *rule.GatewayID).Error; err == nil {
			rule.GatewayName = gw.GatewayName
		}
	}

	if err := h.DB.Create(&rule).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create routing rule"})
	}

	// Reload with gateway
	h.DB.Preload("Gateway").First(&rule, rule.ID)

	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": rule})
}

// UpdateRoutingRule updates a routing rule
func (h *Handler) UpdateRoutingRule(c *fiber.Ctx) error {
	groupID, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid group ID"})
	}

	ruleID, err := strconv.Atoi(c.Params("ruleId"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid rule ID"})
	}

	var rule models.OutboundRoutingRule
	if err := h.DB.Where("id = ? AND number_group_id = ?", ruleID, groupID).First(&rule).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Routing rule not found"})
	}

	if err := bindRecord(c, &rule); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	// Preserve identity
	rule.ID = uint(ruleID)
	rule.NumberGroupID = uint(groupID)

	// Auto-fill gateway name if ID changed
	if rule.GatewayID != nil && rule.GatewayName == "" {
		var gw models.Gateway
		if err := h.DB.First(&gw, *rule.GatewayID).Error; err == nil {
			rule.GatewayName = gw.GatewayName
		}
	}

	if err := h.DB.Save(&rule).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update routing rule"})
	}

	h.DB.Preload("Gateway").First(&rule, ruleID)
	return c.JSON(fiber.Map{"data": rule})
}

// DeleteRoutingRule deletes a routing rule
func (h *Handler) DeleteRoutingRule(c *fiber.Ctx) error {
	groupID, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid group ID"})
	}

	ruleID, err := strconv.Atoi(c.Params("ruleId"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid rule ID"})
	}

	result := h.DB.Where("id = ? AND number_group_id = ?", ruleID, groupID).Delete(&models.OutboundRoutingRule{})
	if result.RowsAffected == 0 {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Routing rule not found"})
	}

	return c.JSON(fiber.Map{"message": "Routing rule deleted"})
}

// ReorderRoutingRules bulk-updates priority for routing rules in a number group
func (h *Handler) ReorderRoutingRules(c *fiber.Ctx) error {
	groupID, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid group ID"})
	}

	var items []struct {
		ID       uint `json:"id"`
		Priority int  `json:"priority"`
	}
	if err := c.BodyParser(&items); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	tx := h.DB.Begin()
	for _, item := range items {
		if err := tx.Model(&models.OutboundRoutingRule{}).
			Where("id = ? AND number_group_id = ?", item.ID, groupID).
			Update("priority", item.Priority).Error; err != nil {
			tx.Rollback()
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to reorder rules"})
		}
	}
	tx.Commit()

	return c.JSON(fiber.Map{"message": "Routing rules reordered"})
}

// ReorderGateways bulk-updates gateway priority/weight for trunk ordering
func (h *Handler) ReorderGateways(c *fiber.Ctx) error {
	var items []struct {
		ID       uint `json:"id"`
		Priority int  `json:"priority"`
		Weight   int  `json:"weight"`
	}
	if err := c.BodyParser(&items); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	tx := h.DB.Begin()
	for _, item := range items {
		if err := tx.Model(&models.Gateway{}).Where("id = ?", item.ID).Updates(map[string]interface{}{
			"priority": item.Priority,
			"weight":   item.Weight,
		}).Error; err != nil {
			tx.Rollback()
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to reorder gateways"})
		}
	}
	tx.Commit()

	return c.JSON(fiber.Map{"message": "Gateway order updated"})
}

// AssignNumberToLocation links a tenant's assigned system number to a location for E911
func (h *Handler) AssignNumberToLocation(c *fiber.Ctx) error {
	numID, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid number ID"})
	}

	tenantID := middleware.GetTenantID(c)

	var input struct {
		LocationID uint `json:"location_id"`
	}
	if err := c.BodyParser(&input); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	// Verify the system number is assigned to this tenant
	var number models.SystemNumber
	if err := h.DB.Where("id = ? AND tenant_id = ?", numID, tenantID).First(&number).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Number not found or not assigned to your tenant"})
	}

	// Verify the location belongs to this tenant
	var location models.Location
	if err := h.DB.Where("id = ? AND tenant_id = ?", input.LocationID, tenantID).First(&location).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Location not found"})
	}

	// Link the number to the location
	h.DB.Model(&location).Update("system_number_id", number.ID)

	return c.JSON(fiber.Map{"message": "Number assigned to location", "data": location})
}

// UnassignNumberFromLocation removes the number-location link
func (h *Handler) UnassignNumberFromLocation(c *fiber.Ctx) error {
	numID, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid number ID"})
	}

	tenantID := middleware.GetTenantID(c)

	// Verify the system number is assigned to this tenant
	var number models.SystemNumber
	if err := h.DB.Where("id = ? AND tenant_id = ?", numID, tenantID).First(&number).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Number not found or not assigned to your tenant"})
	}

	// Remove from any locations in this tenant
	h.DB.Model(&models.Location{}).
		Where("system_number_id = ? AND tenant_id = ?", number.ID, tenantID).
		Update("system_number_id", nil)

	return c.JSON(fiber.Map{"message": "Number unassigned from location"})
}

// sessionEndingChange is why an update ends a user's sessions: a new
// password, role, tenant or permissions, or the account turned off ("" for
// none).
func sessionEndingChange(before, after *models.User) string {
	switch {
	case before.Enabled && !after.Enabled:
		return models.RevokedAccountOff
	case before.Password != after.Password:
		return models.RevokedPassword
	case before.Role != after.Role || before.Permissions != after.Permissions ||
		(before.TenantID == nil) != (after.TenantID == nil) ||
		before.TenantID != nil && after.TenantID != nil && *before.TenantID != *after.TenantID:
		return models.RevokedAccountChanged
	}
	return ""
}

// EndUserSessions signs a user out everywhere.
func (h *Handler) EndUserSessions(c *fiber.Ctx) error {
	id, _ := strconv.Atoi(c.Params("id"))
	user, err := h.findManagedUser(c, id)
	if err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "User not found"})
	}
	keep := ""
	if user.ID == middleware.GetUserID(c) {
		keep = middleware.GetSessionID(c) // "everywhere else", for yourself
	}
	n := models.RevokeUserSessions(h.DB, user.ID, keep, models.RevokedByAdmin)
	h.logInfo("USER", "Signed out everywhere", h.reqFields(c, map[string]interface{}{"user_id": user.ID, "sessions": n}))
	return c.JSON(fiber.Map{"message": "Signed out", "ended": n})
}
