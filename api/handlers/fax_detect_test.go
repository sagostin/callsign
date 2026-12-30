package handlers

import (
	"encoding/json"
	"strconv"
	"testing"

	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// Fax detection must point at an enabled fax box of the tenant; it is
// dropped for a number that already goes to a fax box, and null clears it.
func TestNumberFaxDetect(t *testing.T) {
	db := numbersDB(t, &models.FaxBox{})
	db.Create(&models.RoutingGrant{TenantID: 1, Kind: models.GrantNumbers, TargetID: 1})
	db.Create(&models.Extension{TenantID: 1, Extension: "1001", Enabled: true})
	box := models.FaxBox{TenantID: 1, Name: "Office", DID: "1", Enabled: true}
	theirs := models.FaxBox{TenantID: 2, Name: "Theirs", DID: "2", Enabled: true}
	db.Create(&box)
	db.Create(&theirs)

	h := &Handler{DB: db}
	a := fiber.New()
	a.Use(func(c *fiber.Ctx) error {
		c.Locals("role", models.RoleTenantAdmin)
		c.Locals("tenant_id", uint(1))
		return c.Next()
	})
	a.Post("/numbers", h.CreateNumber)
	a.Put("/numbers/:id", h.UpdateNumber)
	id := strconv.Itoa(int(box.ID))

	st, raw := doJSON(t, a, "POST", "/numbers",
		`{"destination_number":"5550001000","destination_type":"extension","destination_target":"1001","fax_detect_box_id":`+id+`}`)
	var n models.Destination
	json.Unmarshal(raw, &n)
	if st != 201 || n.FaxDetectBoxID == nil || *n.FaxDetectBoxID != box.ID {
		t.Fatalf("create: %d %s", st, raw)
	}
	path := "/numbers/" + strconv.Itoa(int(n.ID))
	if st, raw := doJSON(t, a, "PUT", path, `{"fax_detect_box_id":`+strconv.Itoa(int(theirs.ID))+`}`); st != 400 {
		t.Fatalf("another tenant's box: %d %s", st, raw)
	}
	get := func() models.Destination {
		var d models.Destination
		db.First(&d, n.ID)
		return d
	}
	if st, raw := doJSON(t, a, "PUT", path, `{"fax_detect_box_id":null}`); st != 200 || get().FaxDetectBoxID != nil {
		t.Fatalf("clear: %d %s", st, raw)
	}
	if st, raw := doJSON(t, a, "PUT", path, `{"destination_type":"fax_box","destination_target":"`+id+`","fax_detect_box_id":`+id+`}`); st != 200 || get().FaxDetectBoxID != nil {
		t.Fatalf("a fax box number keeps no detection: %d %s", st, raw)
	}
}
