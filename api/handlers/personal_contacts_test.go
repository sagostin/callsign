package handlers

import (
	"testing"

	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

// An extension's own contacts are its alone; the tenant's shared contacts
// show read-only beside them.
func TestPersonalContacts(t *testing.T) {
	app, h := signInAppWith(t, func(h *Handler, api fiber.Router) {
		api.Post("/auth/extension/login", h.ExtensionLogin)
	}, func(h *Handler, p fiber.Router) {
		p.Get("/extension/portal/contacts", h.GetExtensionContacts)
		p.Post("/extension/portal/contacts", h.CreateExtensionContact)
		p.Put("/extension/portal/contacts/:id", h.UpdateExtensionContact)
		p.Delete("/extension/portal/contacts/:id", h.DeleteExtensionContact)
	})
	if err := h.DB.AutoMigrate(&models.ClientRegistration{}, &models.ModuleState{}, &models.TenantProfile{},
		&models.PersonalContact{}, &models.Contact{}); err != nil {
		t.Fatal(err)
	}
	tokens := map[string]string{}
	for _, n := range []string{"1001", "1002"} {
		ext := models.Extension{TenantID: 1, Extension: n, Enabled: true}
		ext.SetWebPassword("portal pass")
		if err := h.DB.Create(&ext).Error; err != nil {
			t.Fatal(err)
		}
		code, out := call(t, app, "POST", "/api/auth/extension/login", "", `{"extension":"`+n+`@acme.test","password":"portal pass"}`)
		if code != 200 {
			t.Fatalf("sign in %s: %d %v", n, code, out)
		}
		tokens[n] = out["token"].(string)
	}
	shared := models.Contact{UUID: uuid.New(), TenantID: 1, FirstName: "Pat", LastName: "Supplier", Phone: "+16045550199"}
	if err := h.DB.Create(&shared).Error; err != nil {
		t.Fatal(err)
	}
	list := func(ext string) []interface{} {
		code, out := call(t, app, "GET", "/api/extension/portal/contacts", tokens[ext], "")
		if code != 200 {
			t.Fatalf("list %s: %d %v", ext, code, out)
		}
		return out["data"].([]interface{})
	}

	// Bad input is refused, saying why.
	for body, why := range map[string]string{
		`{"phone":"6045550100"}`:                      "Give the contact a name",
		`{"name":"Plumber"}`:                          "Add a phone number or an email address",
		`{"name":"Plumber","phone":"call me"}`:        "The phone number can only have digits, +, *, #, spaces, dashes and brackets",
		`{"name":"Plumber","email":"not an address"}`: "That email address doesn't look right",
	} {
		if code, out := call(t, app, "POST", "/api/extension/portal/contacts", tokens["1001"], body); code != 400 || out["error"] != why {
			t.Fatalf("%s: %d %v", body, code, out)
		}
	}
	// A contact is saved with its name; fields a person doesn't type are ignored.
	code, out := call(t, app, "POST", "/api/extension/portal/contacts", tokens["1001"],
		`{"name":" Test Plumber ","phone":"(604) 555-0100","webhook_url":"http://169.254.169.254/","tenant_id":2}`)
	c, _ := out["data"].(map[string]interface{})
	if code != 201 || c["name"] != "Test Plumber" || c["phone"] != "(604) 555-0100" {
		t.Fatalf("create: %d %v", code, out)
	}
	id := uitoa(uint(c["id"].(float64)))
	var saved models.PersonalContact
	h.DB.First(&saved, c["id"])
	if saved.TenantID != 1 {
		t.Fatalf("tenant = %d", saved.TenantID)
	}

	// 1001 sees its own, then the shared one; 1002 only the shared one.
	mine := list("1001")
	if len(mine) != 2 || mine[0].(map[string]interface{})["shared"] != false ||
		mine[1].(map[string]interface{})["name"] != "Pat Supplier" || mine[1].(map[string]interface{})["shared"] != true {
		t.Fatalf("1001's list: %v", mine)
	}
	if theirs := list("1002"); len(theirs) != 1 {
		t.Fatalf("1002's list: %v", theirs)
	}

	// 1002 can't change or delete 1001's contact, nor the shared one.
	for _, path := range []string{"/api/extension/portal/contacts/" + id, "/api/extension/portal/contacts/" + uitoa(shared.ID)} {
		if code, _ := call(t, app, "PUT", path, tokens["1002"], `{"name":"Mine now","phone":"1"}`); code != 404 {
			t.Fatalf("1002 edits %s: %d", path, code)
		}
		if code, _ := call(t, app, "DELETE", path, tokens["1002"], ""); code != 404 {
			t.Fatalf("1002 deletes %s: %d", path, code)
		}
	}
	// 1001 edits and deletes its own.
	if code, out := call(t, app, "PUT", "/api/extension/portal/contacts/"+id, tokens["1001"], `{"name":"Plumber (emergency)","phone":"6045550100","notes":"After hours"}`); code != 200 ||
		out["data"].(map[string]interface{})["notes"] != "After hours" {
		t.Fatalf("edit: %d %v", code, out)
	}
	if code, _ := call(t, app, "DELETE", "/api/extension/portal/contacts/"+id, tokens["1001"], ""); code != 200 {
		t.Fatalf("delete: %d", code)
	}
	if got := list("1001"); len(got) != 1 {
		t.Fatalf("after delete: %v", got)
	}
}
