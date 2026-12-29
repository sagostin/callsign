package handlers

import (
	"fmt"
	"strings"
	"testing"

	"callsign/models"
)

func TestGlobalDialplans(t *testing.T) {
	h := &Handler{DB: newTestDB(t, &models.Tenant{}, &models.Dialplan{}, &models.DialplanDetail{})}
	app := tenantApp(0)
	app.Get("/p", h.ListGlobalDialplans)
	app.Post("/p", h.CreateGlobalDialplan)
	app.Put("/p/order", h.ReorderGlobalDialplans)
	app.Put("/p/:id", h.UpdateGlobalDialplan)
	do := func(method, path, body string, want int) {
		t.Helper()
		if st, raw := doJSON(t, app, method, path, body); st != want {
			t.Errorf("%s %s: %d %s, want %d", method, path, st, raw, want)
		}
	}
	rows := `"details":[{"detail_type":"condition","condition_field":"destination_number","condition_expression":"^77$","detail_order":10},{"detail_type":"action","action_application":"hangup","detail_order":20}]`
	order := func() string {
		var out []string
		var plans []models.Dialplan
		h.DB.Where("tenant_id IS NULL").Order("dialplan_order").Find(&plans)
		for _, p := range plans {
			out = append(out, fmt.Sprintf("%s:%d", p.DialplanName, p.DialplanOrder))
		}
		return strings.Join(out, " ")
	}

	do("POST", "/p", `{"dialplan_name":"a","description":"keep","dialplan_order":100,`+rows+`}`, 201)
	do("POST", "/p", `{"dialplan_name":"b","dialplan_context":"public","dialplan_order":100,"enabled":false,`+rows+`}`, 201)
	do("POST", "/p", `{"dialplan_name":"c","dialplan_context":"global","dialplan_order":300,`+rows+`}`, 201)
	do("POST", "/p", `{"dialplan_name":"",`+rows+`}`, 400)
	do("POST", "/p", `{"dialplan_name":"no rows"}`, 400)

	// The switch leaves everything else alone.
	do("PUT", "/p/1", `{"enabled":false}`, 200)
	var a, b models.Dialplan
	h.DB.Preload("Details").First(&a, 1)
	h.DB.First(&b, 2)
	if a.Enabled || a.DialplanName != "a" || a.Description != "keep" || a.DialplanContext != "${domain_name}" || a.DialplanOrder != 100 || len(a.Details) != 2 || a.CreatedAt.IsZero() {
		t.Errorf("after turning it off: %+v", a)
	}
	if b.Enabled {
		t.Error("made turned off, but it is on")
	}

	tenant := uint(7)
	h.DB.Create(&models.Dialplan{TenantID: &tenant, DialplanName: "theirs", DialplanOrder: 5})
	do("PUT", "/p/order", `{"ids":[3,1,2]}`, 200)
	if got := order(); got != "c:100 a:101 b:300" {
		t.Errorf("order: %s", got)
	}
	for _, ids := range []string{"3,1", "3,1,1", "3,1,4", "3,1,2,4"} {
		do("PUT", "/p/order", `{"ids":[`+ids+`]}`, 409)
	}
	if got := order(); got != "c:100 a:101 b:300" {
		t.Errorf("a refused order changed it: %s", got)
	}
	do("PUT", "/p/4", `{"enabled":false}`, 404)
}
