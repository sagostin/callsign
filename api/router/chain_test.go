package router

import (
	"net/http/httptest"
	"testing"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// withRole stands in for RequireAuth: it puts claims for role on the request.
func withRole(role models.UserRole) fiber.Handler {
	return func(c *fiber.Ctx) error {
		c.Locals("claims", &middleware.Claims{Role: role})
		c.Locals("role", role)
		return c.Next()
	}
}

func status(t *testing.T, app *fiber.App, method, path string) int {
	t.Helper()
	resp, err := app.Test(httptest.NewRequest(method, path, nil))
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode
}

func ok(c *fiber.Ctx) error { return c.SendStatus(200) }

// A group's middleware must not leak onto routes registered later through
// other groups or the app (the bug that blocked the webhooks and portal).
func TestGroupMiddlewareStaysInGroup(t *testing.T) {
	app := fiber.New()
	api := app.Group("/api")
	deny := func(c *fiber.Ctx) error { return c.SendStatus(401) }

	protected := newGroup(api, deny)
	protected.Get("/secret", ok)

	app.Post("/api/webhooks/inbound", ok)
	open := newGroup(api)
	open.Get("/user/devices", ok)

	if got := status(t, app, "GET", "/api/secret"); got != 401 {
		t.Fatalf("protected route: got %d, want 401", got)
	}
	if got := status(t, app, "POST", "/api/webhooks/inbound"); got != 200 {
		t.Fatalf("webhook caught by another group's middleware: %d", got)
	}
	if got := status(t, app, "GET", "/api/user/devices"); got != 200 {
		t.Fatalf("portal route caught by another group's middleware: %d", got)
	}
}

func TestTenantRoutesAdminOnlyUnlessListed(t *testing.T) {
	auth := &middleware.AuthMiddleware{}
	allowed := []string{"GET /api/recordings", "GET /api/recordings/:id"}
	build := func(role models.UserRole) *fiber.App {
		app := fiber.New()
		g := newGroup(app.Group("/api"), withRole(role), auth.RequireTenantAdminExcept(allowed))
		rec := g.Group("/recordings")
		rec.Get("/", ok)
		rec.Get("/:id", ok)
		rec.Delete("/:id", ok)
		g.Group("/extensions").Post("/", ok)
		return app
	}

	user := build(models.RoleUser)
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{"GET", "/api/recordings", 200},
		{"GET", "/api/recordings/5", 200},
		{"DELETE", "/api/recordings/5", 403},
		{"POST", "/api/extensions", 403},
	} {
		if got := status(t, user, tc.method, tc.path); got != tc.want {
			t.Errorf("user %s %s: got %d, want %d", tc.method, tc.path, got, tc.want)
		}
	}

	admin := build(models.RoleTenantAdmin)
	if got := status(t, admin, "POST", "/api/extensions"); got != 200 {
		t.Errorf("tenant admin POST /api/extensions: got %d", got)
	}
}
