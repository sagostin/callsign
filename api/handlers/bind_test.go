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

func TestBindRecordReplacesMaps(t *testing.T) {
	app := fiber.New()
	var got models.FeatureCode
	app.Put("/", func(c *fiber.Ctx) error {
		got = models.FeatureCode{Name: "old", Params: models.FeatureParams{"mailbox": "from_digits", "greeting": "skip"}}
		return bindRecord(c, &got)
	})
	send := func(body string) {
		req := httptest.NewRequest("PUT", "/", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if _, err := app.Test(req); err != nil {
			t.Fatal(err)
		}
	}
	send(`{"params":{"mailbox":"fixed"}}`)
	if len(got.Params) != 1 || got.Params["mailbox"] != "fixed" {
		t.Fatalf("params merged instead of replaced: %v", got.Params)
	}
	send(`{"name":"new"}`)
	if got.Params["greeting"] != "skip" || got.Name != "new" {
		t.Fatalf("params not in the body should be kept: %v", got.Params)
	}
}

// A list in the body replaces the stored one, item by item too.
func TestBindRecordReplacesLists(t *testing.T) {
	app := fiber.New()
	var got models.Destination
	app.Put("/", func(c *fiber.Ctx) error {
		got = models.Destination{CallerRules: []models.CallerRule{{Name: "a", AlertInfo: "vip"}, {Name: "b"}}}
		return bindRecord(c, &got)
	})
	send := func(body string) {
		req := httptest.NewRequest("PUT", "/", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if _, err := app.Test(req); err != nil {
			t.Fatal(err)
		}
	}
	send(`{"caller_rules":[{"name":"c"}]}`)
	if len(got.CallerRules) != 1 || got.CallerRules[0].Name != "c" || got.CallerRules[0].AlertInfo != "" {
		t.Fatalf("%+v", got.CallerRules)
	}
	send(`{"description":"x"}`)
	if len(got.CallerRules) != 2 {
		t.Fatalf("lost: %+v", got.CallerRules)
	}
}
