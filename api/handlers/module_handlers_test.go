package handlers

import (
	"strings"
	"testing"

	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

func TestTenantModulesByID(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.TenantProfile{}, &models.ModuleState{})
	plan := models.TenantProfile{Name: "No fax"}
	db.Create(&plan)
	db.Model(&plan).Update("fax_enabled", false)
	db.Create(&models.Tenant{ID: 51, Name: "A", Domain: "a51.test", Enabled: true, ProfileID: &plan.ID})
	db.Create(&models.Tenant{ID: 52, Name: "B", Domain: "b52.test", Enabled: true})
	h := &Handler{DB: db}
	app := fiber.New()
	app.Get("/tenants/:id/modules", h.ListTenantModulesByID)
	app.Put("/tenants/:id/modules/:key", h.SetTenantModuleByID)
	app.Get("/inbox", func(c *fiber.Ctx) error { c.Locals("tenant_id", uint(51)); return c.Next() },
		h.RequireModule(models.ModuleTexting), func(c *fiber.Ctx) error { return c.SendString("ok") })

	if st, raw := doJSON(t, app, "GET", "/inbox", ""); st != 200 {
		t.Fatalf("texting must start on: %d %s", st, raw)
	}
	if st, raw := doJSON(t, app, "PUT", "/tenants/51/modules/texting", `{"enabled":false}`); st != 200 || !strings.Contains(string(raw), `"key":"texting"`) {
		t.Fatalf("%d %s", st, raw)
	}
	if st, raw := doJSON(t, app, "GET", "/inbox", ""); st != 403 || !strings.Contains(string(raw), "Texting is turned off") {
		t.Errorf("%d %s", st, raw)
	}
	if !models.ModuleEnabled(db, 52, models.ModuleTexting) {
		t.Error("another tenant's texting changed")
	}
	for path, want := range map[string]int{"/tenants/51/modules/fax": 403, "/tenants/51/modules/nope": 404, "/tenants/999/modules/texting": 404, "/tenants/x/modules/texting": 400} {
		if st, raw := doJSON(t, app, "PUT", path, `{"enabled":true}`); st != want {
			t.Errorf("%s: %d %s, want %d", path, st, raw, want)
		}
	}
	if st, _ := doJSON(t, app, "GET", "/tenants/52/modules", ""); st != 200 {
		t.Error(st)
	}
}
