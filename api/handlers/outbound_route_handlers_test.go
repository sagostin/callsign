package handlers

import (
	"fmt"
	"strings"
	"testing"

	"callsign/models"
)

func TestSystemOutboundRoutes(t *testing.T) {
	db, app := newIVRFixture(t)
	if err := db.AutoMigrate(&models.DefaultOutboundRoute{}, &models.Gateway{}); err != nil {
		t.Fatal(err)
	}
	h := &Handler{DB: db}
	app.Get("/routes", h.ListSystemOutboundRoutes)
	app.Post("/routes", h.CreateSystemOutboundRoute)
	app.Put("/routes/:id", h.UpdateSystemOutboundRoute)
	app.Delete("/routes/:id", h.DeleteSystemOutboundRoute)
	gw := models.Gateway{GatewayName: "carrier", Enabled: true}
	gw2 := models.Gateway{GatewayName: "backup", Enabled: true}
	db.Create(&gw)
	db.Create(&gw2)

	for _, bad := range []map[string]interface{}{
		{"name": "", "gateway_id": gw.ID, "digit_min": 7, "digit_max": 11},
		{"name": "x", "digit_min": 7, "digit_max": 11},
		{"name": "x", "gateway_id": gw.ID, "digit_min": 11, "digit_max": 7},
		{"name": "x", "gateway_id": gw.ID, "digit_prefix": "1a", "digit_min": 7, "digit_max": 11},
		{"name": "x", "gateway_id": gw.ID, "dial_string": "^911$"},
		{"name": "x", "gateway_id": gw.ID, "digit_min": 7, "digit_max": 11, "gateway_2_id": gw.ID},
		{"name": "x", "gateway_id": gw.ID, "digit_min": 7, "digit_max": 11, "toll_allow": "free"},
	} {
		if st, body := ivrRequest(t, app, "POST", "/routes", bad); st != 400 {
			t.Errorf("%v: %d %s", bad, st, body)
		}
	}

	st, body := ivrRequest(t, app, "POST", "/routes", map[string]interface{}{
		"name": "International", "gateway_id": gw.ID, "gateway_2_id": gw2.ID, "digit_prefix": "011", "digit_min": 10, "digit_max": 20,
		"enabled": false,
	})
	if st != 201 {
		t.Fatalf("create: %d %s", st, body)
	}
	var r models.DefaultOutboundRoute
	db.Where("name = ?", "International").First(&r)
	if r.TollAllow != models.TollInternational || r.Enabled || r.Gateway2ID == nil {
		t.Fatalf("stored: class=%q enabled=%v gw2=%v", r.TollAllow, r.Enabled, r.Gateway2ID)
	}

	st, body = ivrRequest(t, app, "PUT", fmt.Sprintf("/routes/%d", r.ID), map[string]interface{}{
		"name": "International", "gateway_id": gw.ID, "gateway_2_id": nil, "digit_prefix": "011", "digit_min": 10, "digit_max": 20,
		"strip_digits": 3, "prepend_digits": "+", "toll_allow": "premium", "enabled": true,
	})
	if st != 200 {
		t.Fatalf("update: %d %s", st, body)
	}
	db.First(&r, r.ID)
	if r.Gateway2ID != nil || r.StripDigits != 3 || r.PrependDigits != "+" || r.TollAllow != "premium" || !r.Enabled {
		t.Fatalf("update not stored: %+v", r)
	}
	if st, body = ivrRequest(t, app, "GET", "/routes", nil); st != 200 || !strings.Contains(body, `"classes"`) {
		t.Fatalf("list: %d %s", st, body)
	}
	if st, _ = ivrRequest(t, app, "DELETE", fmt.Sprintf("/routes/%d", r.ID), nil); st != 200 {
		t.Fatalf("delete: %d", st)
	}
}
