package middleware

import (
	"callsign/models"
	"net/http"
	"strings"

	"github.com/gofiber/fiber/v2"
)

// AdminRule is what a tenant route asks of an admin with a permission
// group. Any one of Areas, at Level, is enough.
type AdminRule struct {
	Areas []models.AdminArea
	Level string
	// Any: every admin of the tenant may use it, whatever their group.
	Any bool
	// FullOnly: only admins with full access may.
	FullOnly bool
}

// LimitAdmins holds tenant admins to their permission group. rule names
// what a request needs; ok false is a route nobody has placed, which only
// admins with full access may use.
//
// An admin who also has an extension keeps their own portal: on a route
// listed in portal, outside their areas, they are served as the plain user
// they are there, and so see their own calls and messages only.
//
// It goes after the check for an admin role and after RequireTenant.
func (a *AuthMiddleware) LimitAdmins(rule func(c *fiber.Ctx) (r AdminRule, ok bool), portal []string) fiber.Handler {
	open := make(map[string]bool, len(portal))
	for _, r := range portal {
		open[strings.TrimRight(r, "/")] = true
	}
	return func(c *fiber.Ctx) error {
		claims := GetClaims(c)
		if claims == nil || claims.Role != models.RoleTenantAdmin {
			return c.Next()
		}
		access := models.AccessOfAdmin(a.DB, claims.UserID, GetTenantID(c))
		c.Locals("admin_access", access)
		if access.Full {
			return c.Next()
		}
		r, ok := rule(c)
		if ok && r.Any {
			return c.Next()
		}
		if ok && !r.FullOnly {
			for _, area := range r.Areas {
				if access.Can(area, r.Level) {
					return c.Next()
				}
			}
		}
		if access.Extension != "" && open[c.Method()+" "+strings.TrimRight(c.Route().Path, "/")] {
			own := *claims
			own.Role = models.RoleUser
			c.Locals("claims", &own)
			c.Locals("role", models.RoleUser)
			return c.Next()
		}
		return NoAccess(c, access, r)
	}
}

// AccessOf is the access of a signed-in tenant admin, for what isn't a
// request (live updates).
func (a *AuthMiddleware) AccessOf(claims *Claims) *models.AdminAccess {
	if claims.TenantID == nil {
		return &models.AdminAccess{Full: claims.Role == models.RoleSystemAdmin}
	}
	return models.AccessOfAdmin(a.DB, claims.UserID, *claims.TenantID)
}

// NoAccess answers a request outside the admin's permission group.
func NoAccess(c *fiber.Ctx, access *models.AdminAccess, r AdminRule) error {
	msg, area := "Only admins with full access can do this", models.AdminArea("")
	if !r.FullOnly && len(r.Areas) > 0 {
		area = r.Areas[0]
		label := models.AreaLabel(area)
		msg = "Your account doesn't have access to " + label
		for _, a := range r.Areas {
			if access.Can(a, models.AccessView) {
				msg = "Your account can see " + models.AreaLabel(a) + " but not change anything there"
				break
			}
		}
	}
	return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": msg, "code": "no_access", "area": area})
}

// CanAdmin reports whether an admin request may see or manage an area, for
// a handler that answers with less when it may not. LimitAdmins has run on
// every tenant route; without it (system routes) an admin has full access.
func CanAdmin(c *fiber.Ctx, area models.AdminArea, level string) bool {
	if role := GetRole(c); role != models.RoleSystemAdmin && role != models.RoleTenantAdmin {
		return false
	}
	access, limited := c.Locals("admin_access").(*models.AdminAccess)
	return !limited || access.Can(area, level)
}

// FullAdmin reports whether the caller is an admin no group limits.
func FullAdmin(c *fiber.Ctx) bool {
	if role := GetRole(c); role != models.RoleSystemAdmin && role != models.RoleTenantAdmin {
		return false
	}
	access, limited := c.Locals("admin_access").(*models.AdminAccess)
	return !limited || access.Full
}
