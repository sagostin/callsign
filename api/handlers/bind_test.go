package handlers

import (
	"net/http/httptest"
	"strings"
	"testing"

	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

func TestBindRecordKeepsIdentityAndAssociations(t *testing.T) {
	app := fiber.New()
	var got models.IVRMenu
	app.Put("/", func(c *fiber.Ctx) error {
		got = models.IVRMenu{Name: "old"}
		got.ID = 7
		got.TenantID = 1
		if err := bindRecord(c, &got); err != nil {
			return err
		}
		return c.SendStatus(204)
	})
	body := `{"id":99,"tenant_id":2,"name":"new","options":[{"id":5,"digits":"1"}]}`
	req := httptest.NewRequest("PUT", "/", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if _, err := app.Test(req); err != nil {
		t.Fatal(err)
	}
	if got.ID != 7 || got.TenantID != 1 {
		t.Fatalf("identity overwritten: id=%d tenant=%d", got.ID, got.TenantID)
	}
	if got.Name != "new" {
		t.Fatalf("ordinary field not bound: %q", got.Name)
	}
	if len(got.Options) != 0 {
		t.Fatalf("association taken from body: %+v", got.Options)
	}
}
