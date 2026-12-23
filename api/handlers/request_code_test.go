package handlers

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"callsign/models"
)

// A request code sends only to its own tenant's connectors, and a
// connector it uses can't be deleted from under it.
func TestRequestCodeConnectors(t *testing.T) {
	db := newTestDB(t, &models.TenantProfile{}, &models.Tenant{}, &models.VoicemailBox{}, &models.Device{}, &models.DeviceLine{},
		&models.Connector{}, &models.EventSubscription{})
	if err := db.AutoMigrate(models.NumberModels()...); err != nil {
		t.Fatal(err)
	}
	db.Create(&models.Tenant{ID: 1, Name: "One", Domain: "one.test"})
	db.Create(&models.Tenant{ID: 2, Name: "Two", Domain: "two.test"})
	mine := models.Connector{TenantID: 1, Name: "PMS", URL: "https://pms.example.com", Enabled: true}
	theirs := models.Connector{TenantID: 2, Name: "Theirs", URL: "https://other.example.com", Enabled: true}
	db.Create(&mine)
	db.Create(&theirs)
	h := &Handler{DB: db}
	app := tenantApp(1)
	app.Post("/feature-codes", h.CreateFeatureCode)
	app.Delete("/connectors/:id", h.DeleteConnector)

	body := func(conn uint) string {
		return fmt.Sprintf(`{"code":"*21","name":"Room status","enabled":true,"code_regex":"^\\*21(\\d)$","function":"integration.request",
			"params":{"connector":"%d","request_key":"room_status","path":"/rooms/${extension}"}}`, conn)
	}
	if st, raw := doJSON(t, app, "POST", "/feature-codes", body(theirs.ID)); st != 400 || !strings.Contains(string(raw), "this tenant's connectors") {
		t.Errorf("another tenant's connector: %d %s", st, raw)
	}
	st, raw := doJSON(t, app, "POST", "/feature-codes", body(mine.ID))
	var fc models.FeatureCode
	json.Unmarshal(raw, &fc)
	if st != 201 || fc.Params["mode"] != "fire_and_forget" || fc.Action != models.FCActionWebhook {
		t.Fatalf("create: %d %s", st, raw)
	}
	if st, raw := doJSON(t, app, "DELETE", fmt.Sprintf("/connectors/%d", mine.ID), ""); st != 409 || !strings.Contains(string(raw), "*21") {
		t.Errorf("delete in use: %d %s", st, raw)
	}
}
