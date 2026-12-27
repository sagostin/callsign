package handlers

import (
	"encoding/json"
	"strconv"
	"testing"

	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// The live view lists the tenant's faxes in progress with their box and
// latest call leg; finished faxes and other tenants' stay out.
func TestFaxLiveView(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.FaxBox{}, &models.FaxJob{}, &models.FaxAttempt{})
	box := models.FaxBox{TenantID: 1, Name: "Front desk", DID: "5550001", Enabled: true}
	db.Create(&box)
	sending := models.FaxJob{TenantID: 1, FaxBoxID: &box.ID, Direction: "outbound", CalleeNumber: "5552000",
		Status: models.FaxStatusSending, Phase: "SENDING", Attempts: 2, MaxRetries: 3}
	receiving := models.FaxJob{TenantID: 1, FaxBoxID: &box.ID, Direction: "inbound", CallerNumber: "5553000", Status: "receiving"}
	done := models.FaxJob{TenantID: 1, FaxBoxID: &box.ID, Direction: "inbound", Status: models.FaxStatusComplete}
	other := models.FaxJob{TenantID: 2, Direction: "outbound", Status: models.FaxStatusQueued}
	for _, j := range []*models.FaxJob{&sending, &receiving, &done, &other} {
		db.Create(j)
	}
	db.Create(&models.FaxAttempt{FaxJobID: sending.ID, TenantID: 1, Kind: models.FaxLegTransmission, Attempt: 1, Gateway: "a"})
	db.Create(&models.FaxAttempt{FaxJobID: sending.ID, TenantID: 1, Kind: models.FaxLegTransmission, Attempt: 2, Gateway: "b"})
	db.Create(&models.FaxAttempt{FaxJobID: sending.ID, TenantID: 1, Kind: models.FaxLegNotify})

	fh := &FaxHandler{Handler: &Handler{DB: db}}
	a := fiber.New()
	a.Use(func(c *fiber.Ctx) error {
		c.Locals("role", models.RoleTenantAdmin)
		c.Locals("tenant_id", uint(1))
		return c.Next()
	})
	a.Get("/active", fh.GetActiveFaxes)
	st, raw := doJSON(t, a, "GET", "/active", "")
	var out struct {
		Draining bool      `json:"draining"`
		Faxes    []liveFax `json:"faxes"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || st != 200 {
		t.Fatalf("%d %s", st, raw)
	}
	if out.Draining || len(out.Faxes) != 2 {
		t.Fatalf("got %+v", out)
	}
	byID := map[uint]liveFax{}
	for _, f := range out.Faxes {
		byID[f.ID] = f
	}
	s := byID[sending.ID]
	if s.BoxName != "Front desk" || s.Leg == nil || s.Leg.Gateway != "b" || s.Leg.Attempt != 2 {
		t.Fatalf("sending fax: %+v leg %+v", s, s.Leg)
	}
	if r := byID[receiving.ID]; r.Leg != nil || r.Status != "receiving" {
		t.Fatalf("receiving fax: %+v", r)
	}
}

// Retention can be set to 0 (keep for good), which a struct update would
// skip, and is bounded.
func TestFaxBoxRetention(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.Extension{}, &models.FaxBox{}, &models.TenantProfile{}, &models.SettingValue{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test"})
	box := models.FaxBox{TenantID: 1, Name: "Box", DID: "5550001", Enabled: true}
	db.Create(&box)
	fh := &FaxHandler{Handler: &Handler{DB: db}}
	a := fiber.New()
	a.Use(func(c *fiber.Ctx) error {
		c.Locals("role", models.RoleTenantAdmin)
		c.Locals("tenant_id", uint(1))
		return c.Next()
	})
	a.Put("/boxes/:boxId", fh.UpdateFaxBox)
	path := "/boxes/" + strconv.Itoa(int(box.ID))
	days := func() int { // -1: the tenant's
		var b models.FaxBox
		db.First(&b, box.ID)
		if b.RetentionDays == nil {
			return -1
		}
		return *b.RetentionDays
	}
	if days() != -1 {
		t.Fatalf("default %d", days())
	}
	if st, raw := doJSON(t, a, "PUT", path, `{"retention_days":0}`); st != 200 || days() != 0 {
		t.Fatalf("set 0: %d %s -> %d", st, raw, days())
	}
	if st, _ := doJSON(t, a, "PUT", path, `{"retention_days":30,"name":"Renamed"}`); st != 200 || days() != 30 {
		t.Fatalf("set 30: %d -> %d", st, days())
	}
	if st, _ := doJSON(t, a, "PUT", path, `{"name":"Again"}`); st != 200 || days() != 30 {
		t.Fatal("an update without retention changed it")
	}
	if st, _ := doJSON(t, a, "PUT", path, `{"retention_days":-1}`); st != 400 {
		t.Fatalf("negative: %d", st)
	}
	if st, _ := doJSON(t, a, "PUT", path, `{"retention_days":null}`); st != 200 || days() != -1 {
		t.Fatal("null should go back to the tenant's")
	}
}
