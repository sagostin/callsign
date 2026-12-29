package handlers

import (
	"strings"
	"testing"

	"callsign/models"
)

func TestEmergencyRouteAPI(t *testing.T) {
	db, app := newIVRFixture(t)
	if err := db.AutoMigrate(&models.DefaultOutboundRoute{}, &models.Gateway{}, &models.Tenant{}, &models.RoutingGrant{}, &models.EmergencyRoute{}, &models.CallBlock{},
		&models.CallFlow{}, &models.Conference{}, &models.Bridge{}, &models.TimeCondition{}, &models.RingGroup{}, &models.Queue{}, &models.Location{}, &models.SystemNumber{}); err != nil {
		t.Fatal(err)
	}
	h := &Handler{DB: db}
	app.Get("/er", h.ListEmergencyRoutes)
	app.Get("/er/check", h.CheckEmergencyRoutes)
	app.Post("/er", h.SaveEmergencyRoute)
	app.Put("/er/:id", h.SaveEmergencyRoute)
	app.Delete("/er/:id", h.DeleteEmergencyRoute)
	app.Get("/mine", h.GetEmergencyRouting)
	app.Delete("/gateways/:id", h.DeleteGateway)
	app.Delete("/locations/:id", h.DeleteLocation)

	var tenants []models.Tenant
	db.Find(&tenants)
	if len(tenants) < 2 {
		db.Create(&models.Tenant{Name: "Other", Domain: "other.test", Enabled: true})
	}
	one := uint(1)
	db.Create(&models.Gateway{GatewayName: "shared", Enabled: true})                  // 1
	db.Create(&models.Gateway{GatewayName: "private", Enabled: true, TenantID: &one}) // 2
	here, there := models.Location{TenantID: 1, Name: "Office", IsDefault: true}, models.Location{TenantID: 2, Name: "Theirs"}
	db.Create(&here)
	db.Create(&there)

	type m = map[string]interface{}
	do := func(method, path string, body interface{}, want int) string {
		t.Helper()
		st, resp := ivrRequest(t, app, method, path, body)
		if st != want {
			t.Errorf("%s %s %v: %d %s", method, path, body, st, resp)
		}
		return resp
	}
	if body := do("GET", "/mine", nil, 200); !strings.Contains(body, `"works":false`) {
		t.Error("no route yet:", body)
	}
	for _, bad := range []m{
		{}, {"gateway_ids": []uint{}}, {"gateway_ids": []uint{0}}, {"gateway_ids": []uint{99}}, {"gateway_ids": []uint{1, 1}},
		{"gateway_ids": []uint{2}},                                          // one tenant's trunk, for everyone
		{"gateway_ids": []uint{2}, "country": "US"},                         // or a country
		{"gateway_ids": []uint{2}, "tenant_id": 2},                          // or another tenant
		{"gateway_ids": []uint{1}, "tenant_id": 1, "location_id": there.ID}, // another tenant's location
		{"gateway_ids": []uint{1}, "location_id": here.ID},
		{"gateway_ids": []uint{1}, "tenant_id": 999},
		{"gateway_ids": []uint{1}, "country": "XX"},
	} {
		do("POST", "/er", bad, 400)
	}
	do("POST", "/er", m{"gateway_ids": []uint{1}}, 201)
	do("POST", "/er", m{"gateway_ids": []uint{1}}, 409)
	do("POST", "/er", m{"gateway_ids": []uint{1}, "country": "gb"}, 201)
	do("POST", "/er", m{"gateway_ids": []uint{2, 1}, "tenant_id": 1}, 201)
	do("POST", "/er", m{"gateway_ids": []uint{2}, "tenant_id": 1, "location_id": here.ID}, 201)
	do("PUT", "/er/2", m{"gateway_ids": []uint{1}}, 409)
	do("PUT", "/er/2", m{"gateway_ids": []uint{1}, "country": "AU"}, 200)
	do("PUT", "/er/99", m{"gateway_ids": []uint{1}}, 404)

	// The tenant sees that it works, not how.
	if body := do("GET", "/mine", nil, 200); !strings.Contains(body, `"works":true`) || strings.Contains(body, "shared") || strings.Contains(body, "private") || strings.Contains(body, "Emergency") {
		t.Error("tenant's view:", body)
	}
	if body := do("GET", "/er/check", nil, 200); !strings.Contains(body, `"trunks":["private","shared"]`) {
		t.Error("check:", body)
	}
	if body := do("GET", "/er", nil, 200); !strings.Contains(body, `"scope":"country:AU"`) || !strings.Contains(body, `"countries"`) {
		t.Error("list:", body)
	}

	do("DELETE", "/gateways/2", nil, 409)
	do("DELETE", "/locations/1", nil, 200) // takes its route with it
	var n int64
	if db.Model(&models.EmergencyRoute{}).Where("location_id IS NOT NULL").Count(&n); n != 0 {
		t.Error("a deleted location keeps its route")
	}
	do("DELETE", "/er/1", nil, 200)
	do("DELETE", "/er/1", nil, 404)
}
