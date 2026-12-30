package handlers

import (
	"net/http"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// SSO only (step S5 of SIGN_IN_SECURITY_DESIGN.md). A tenant can turn
// password sign-in off for its admins, apart from emergency access admins,
// who keep their passwords for when the identity provider is down. Turning
// it on needs a provider that's on and an emergency access admin, so
// someone can always get in.

const ssoOnlyMessage = "Your organization signs in with single sign-on. Use the sign-in button for it."

// passwordRefused answers a password sign-in that SSO only rules out.
func (h *Handler) passwordRefused(c *fiber.Ctx, user *models.User) error {
	models.CreateAuditLog(h.DB, tenantOf(user), user.ID, user.Username, string(user.Role), c.IP(), string(c.Request().Header.UserAgent()),
		models.AuditActionLogin, "sign_in", "", false, nil, map[string]interface{}{"method": models.SessionPassword, "event": "refused: SSO only"})
	return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": ssoOnlyMessage, "code": "sso_only"})
}

type policyAdmin struct {
	ID         uint   `json:"id"`
	Username   string `json:"username"`
	Email      string `json:"email"`
	Name       string `json:"name"`
	Enabled    bool   `json:"enabled"`
	BreakGlass bool   `json:"break_glass"`
	LinkedSSO  bool   `json:"linked_sso"`
	FullAccess bool   `json:"full_access"`
}

func (h *Handler) tenantAdmins(tenantID uint) []policyAdmin {
	var users []models.User
	h.DB.Where("tenant_id = ? AND role = ?", tenantID, models.RoleTenantAdmin).Order("username").Find(&users)
	out := make([]policyAdmin, 0, len(users))
	for _, u := range users {
		var linked int64
		h.DB.Model(&models.UserIdentity{}).Where("user_id = ?", u.ID).Count(&linked)
		name := u.FirstName
		if u.LastName != "" {
			name += " " + u.LastName
		}
		out = append(out, policyAdmin{ID: u.ID, Username: u.Username, Email: u.Email, Name: name,
			Enabled: u.Enabled, BreakGlass: u.BreakGlass, LinkedSSO: linked > 0, FullAccess: u.PermissionGroupID == nil})
	}
	return out
}

// GetSignInPolicy is the tenant's password sign-in mode and its admins.
func (h *Handler) GetSignInPolicy(c *fiber.Ctx) error {
	tid := middleware.GetTenantID(c)
	var t models.Tenant
	if h.DB.First(&t, tid).Error != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Tenant not found"})
	}
	var providers int64
	h.DB.Model(&models.IdentityProvider{}).Where("tenant_id = ? AND enabled = ?", tid, true).Count(&providers)
	mode := t.PasswordSignIn
	if mode == "" {
		mode = models.PasswordSignInAllowed
	}
	return c.JSON(fiber.Map{"data": fiber.Map{
		"password_sign_in": mode,
		"has_provider":     providers > 0,
		// SSO only takes effect while a provider is on.
		"in_effect": mode == models.PasswordSignInSSOOnly && providers > 0,
		"admins":    h.tenantAdmins(tid),
	}})
}

// UpdateSignInPolicy sets the mode and the emergency access admins together.
func (h *Handler) UpdateSignInPolicy(c *fiber.Ctx) error {
	tid := middleware.GetTenantID(c)
	var req struct {
		PasswordSignIn string `json:"password_sign_in"`
		BreakGlass     []uint `json:"break_glass_user_ids"`
	}
	if err := c.BodyParser(&req); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	if req.PasswordSignIn != models.PasswordSignInAllowed && req.PasswordSignIn != models.PasswordSignInSSOOnly {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Password sign-in is allowed or sso_only"})
	}
	ids := map[uint]bool{}
	for _, id := range req.BreakGlass {
		ids[id] = true
	}
	admins := h.tenantAdmins(tid)
	usable := 0
	for id := range ids {
		found := false
		for _, a := range admins {
			if a.ID == id {
				found = true
				// One who could turn the policy off again
				if a.Enabled && a.FullAccess {
					usable++
				}
			}
		}
		if !found {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Emergency access admins must be this tenant's admins"})
		}
	}
	if req.PasswordSignIn == models.PasswordSignInSSOOnly {
		var providers int64
		h.DB.Model(&models.IdentityProvider{}).Where("tenant_id = ? AND enabled = ?", tid, true).Count(&providers)
		if providers == 0 {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Set up a single sign-on provider, and turn it on, first"})
		}
		if usable == 0 {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Choose at least one emergency access admin with full access whose account is on, so someone can sign in and change this if the provider is down"})
		}
	}

	var t models.Tenant
	h.DB.Select("id", "password_sign_in").First(&t, tid)
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.Tenant{}).Where("id = ?", tid).Update("password_sign_in", req.PasswordSignIn).Error; err != nil {
			return err
		}
		if err := tx.Model(&models.User{}).Where("tenant_id = ? AND role = ?", tid, models.RoleTenantAdmin).
			Update("break_glass", false).Error; err != nil {
			return err
		}
		if len(ids) > 0 {
			list := make([]uint, 0, len(ids))
			for id := range ids {
				list = append(list, id)
			}
			return tx.Model(&models.User{}).Where("id IN ? AND tenant_id = ?", list, tid).Update("break_glass", true).Error
		}
		return nil
	})
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't save the sign-in policy"})
	}

	// Password sign-ins that are no longer allowed end now, apart from the
	// one making the change: its next sign-in goes through the provider.
	claims := middleware.GetClaims(c)
	keep := ""
	if claims != nil {
		keep = claims.SessionID
	}
	ended := 0
	if models.SSOOnly(h.DB, tid) {
		ended = models.RevokeSessions(h.DB, func(q *gorm.DB) *gorm.DB {
			return q.Where("method LIKE ? AND key <> ? AND user_id IN (?)", "password%", keep,
				h.DB.Model(&models.User{}).Select("id").Where("tenant_id = ? AND role <> ? AND break_glass = ?", tid, models.RoleSystemAdmin, false))
		}, models.RevokedSSOOnly)
	}

	name, role := "", ""
	if claims != nil {
		name, role = claims.Username, string(claims.Role)
	}
	models.CreateAuditLog(h.DB, tid, middleware.GetUserID(c), name, role, c.IP(), string(c.Request().Header.UserAgent()),
		models.AuditActionUpdate, "sign_in_policy", "", true,
		map[string]interface{}{"password_sign_in": t.PasswordSignIn},
		map[string]interface{}{"password_sign_in": req.PasswordSignIn, "break_glass_user_ids": req.BreakGlass, "sessions_ended": ended})
	return c.JSON(fiber.Map{"message": "Sign-in policy saved", "sessions_ended": ended})
}
