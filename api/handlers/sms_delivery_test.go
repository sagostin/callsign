package handlers

import (
	"strings"
	"testing"

	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

func TestSMSDeliverySettings(t *testing.T) {
	db := newTestDB(t, &models.Destination{}, &models.MessagingProvider{})
	h := &SMSNumberHandler{DB: db}
	app := func(tenant uint) *fiber.App {
		a := fiber.New()
		a.Use(func(c *fiber.Ctx) error {
			c.Locals("tenant_id", tenant)
			c.Locals("role", models.RoleTenantAdmin)
			return c.Next()
		})
		a.Put("/numbers/:id/sms", h.ConfigureSMSNumber)
		return a
	}
	admin, other := app(1), app(2)
	dest := models.Destination{TenantID: 1, DestinationNumber: "+15125550100", SMSEnabled: true, SMSMode: "shared"}
	db.Create(&dest)
	path := "/numbers/" + idText(dest.ID) + "/sms"

	for _, bad := range []string{`{"sms_delivery":"pigeon"}`, `{"sms_email_to":"not-an-address"}`} {
		if st, raw := doJSON(t, admin, "PUT", path, bad); st != 400 {
			t.Errorf("%s: %d %s", bad, st, raw)
		}
	}
	if st, _ := doJSON(t, other, "PUT", path, `{"sms_delivery":"webhook"}`); st != 404 {
		t.Fatal("another tenant changed it")
	}
	st, raw := doJSON(t, admin, "PUT", path, `{"sms_delivery":"webhook","sms_email_to":"desk@x.test; night@x.test"}`)
	if st != 200 || !strings.Contains(string(raw), `"sms_delivery":"webhook"`) || !strings.Contains(string(raw), `"sms_email_to":"desk@x.test, night@x.test"`) {
		t.Fatalf("save: %d %s", st, raw)
	}
	// "both" is stored as inbox; an empty list turns email off; other
	// settings are left alone.
	doJSON(t, admin, "PUT", path, `{"sms_delivery":"both","sms_email_to":""}`)
	var got models.Destination
	db.First(&got, dest.ID)
	if got.SMSDelivery != "inbox" || got.SMSEmailTo != "" || got.SMSMode != "shared" {
		t.Fatalf("after: %+v", got)
	}
}
