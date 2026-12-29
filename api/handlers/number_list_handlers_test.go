package handlers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"callsign/models"
	"callsign/utils/egress"
)

func TestNumberLists(t *testing.T) {
	egress.SetAllowedCIDRs([]string{"127.0.0.0/8"})
	t.Cleanup(func() { egress.SetAllowedCIDRs(nil) })
	db, app := newIVRFixture(t)
	if err := db.AutoMigrate(&models.NumberList{}, &models.NumberListEntry{}, &models.DefaultOutboundRoute{}, &models.Gateway{}, &models.Tenant{}, &models.RoutingGrant{}, &models.EmergencyRoute{}, &models.TimeCondition{}); err != nil {
		t.Fatal(err)
	}
	h := &Handler{DB: db}
	for _, at := range []string{"/lists", "/provider"} {
		g := app.Group(at)
		if at == "/provider" {
			g.Use(h.ProviderLists)
		}
		g.Get("/", h.ListNumberLists)
		g.Post("/", h.CreateNumberList)
		g.Put("/:id", h.UpdateNumberList)
		g.Delete("/:id", h.DeleteNumberList)
		g.Get("/:id/numbers", h.NumbersOnList)
		g.Post("/:id/refresh", h.RefreshNumberList)
	}
	app.Post("/rules", h.CreateRoutingRuleOfTenant)
	app.Put("/tenants/:id/routing", h.SetTenantRouting)
	app.Post("/routes", h.CreateSystemOutboundRoute)
	type m = map[string]interface{}
	do := func(method, path string, body interface{}, want int, has string) {
		t.Helper()
		if st, resp := ivrRequest(t, app, method, path, body); st != want || !strings.Contains(resp, has) {
			t.Errorf("%s %s: %d %s, want %d %s", method, path, st, resp, want, has)
		}
	}
	body, key := "604200\n604201\n", ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key = r.Header.Get("X-Key")
		fmt.Fprint(w, body)
	}))
	defer srv.Close()
	db.Create(&models.Gateway{GatewayName: "carrier", Enabled: true})

	do("POST", "/lists", m{"name": "Local"}, 400, "Add the list's numbers")
	do("POST", "/lists", m{"name": "Local", "numbers": "604\nfoo"}, 400, "Line 2")
	do("POST", "/lists", m{"name": "Local", "numbers": "604200XXXX,carrier;other"}, 201, `"unknown_trunks":["carrier","other"]`)
	do("POST", "/lists", m{"name": "local", "numbers": "604"}, 409, "already")
	do("PUT", "/lists/1", m{"name": "Local", "description": "d"}, 200, `"entries":1`)
	do("GET", "/lists/1/numbers?q=6042005555", nil, 200, `"match":{"prefix":"+1604200"`)
	do("GET", "/lists/1/numbers?q=6042015555", nil, 200, `"match":null`)
	do("POST", "/lists/1/refresh", nil, 400, "no address")

	// Fetched, with a header whose value is never shown and doesn't follow
	// a change of address.
	do("POST", "/lists", m{"name": "Web", "source_url": "http://10.0.0.1/", "every_minutes": 60}, 400, "address")
	do("POST", "/lists", m{"name": "Web", "source_url": srv.URL, "every_minutes": 1}, 400, "every")
	web := m{"name": "Web", "source_url": srv.URL, "every_minutes": 60, "header_name": "X-Key", "header_value": "hunter2"}
	do("POST", "/lists", web, 201, `"entries":2`)
	if key != "hunter2" {
		t.Error("the header wasn't sent")
	}
	if _, resp := ivrRequest(t, app, "GET", "/lists", nil); strings.Contains(resp, "hunter2") || !strings.Contains(resp, `"has_secret":true`) {
		t.Errorf("list: %s", resp)
	}
	web["header_value"] = ""
	do("PUT", "/lists/2", web, 200, `"has_secret":true`)
	web["source_url"] = srv.URL + "/other"
	do("PUT", "/lists/2", web, 400, "value again")
	body = "sorry"
	do("POST", "/lists/2/refresh", nil, 200, `"last_error":"`)
	do("GET", "/lists/2/numbers", nil, 200, `+1604201`)

	// The provider's lists are its own, and a tenant's rule can use one
	// once it's allowed.
	do("POST", "/provider", m{"name": "Toll-free", "country": "US", "numbers": "800\n888"}, 201, `"entries":2`)
	do("GET", "/provider/1/numbers", nil, 404, "")
	do("GET", "/lists/3/numbers", nil, 404, "")
	do("PUT", "/lists/3", m{"name": "mine"}, 404, "")
	do("DELETE", "/lists/3", nil, 404, "")
	do("POST", "/lists/3/refresh", nil, 404, "")
	other := uint(2)
	db.Create(&models.NumberList{Name: "Theirs", TenantID: &other})
	do("GET", "/lists/4/numbers", nil, 404, "")
	do("DELETE", "/provider/4", nil, 404, "")

	rule := m{"name": "r", "action": "refuse", "digit_min": 7, "digit_max": 15, "number_list_id": 3}
	do("POST", "/rules", rule, 400, "number list you can use")
	do("PUT", "/tenants/1/routing", m{"trunks": []uint{}, "global_routes": []uint{}, "lists": []uint{1}}, 400, "belongs to a tenant")
	do("PUT", "/tenants/1/routing", m{"trunks": []uint{1}, "global_routes": []uint{}, "lists": []uint{3}}, 200, `"lists":[{"id":3`)
	do("PUT", "/tenants/1/routing", m{"trunks": []uint{1}, "global_routes": []uint{}}, 200, `"id":3,"name":"Toll-free","enabled":true,"allowed":true`)
	do("POST", "/rules", rule, 201, `"number_list_id":3`)
	rule["number_list_id"] = 4
	do("POST", "/rules", rule, 400, "number list you can use")
	rule["number_list_id"], rule["action"], rule["gateway_id"], rule["list_trunks"] = 1, "trunk", 1, true
	do("POST", "/rules", rule, 201, `"list_trunks":true`)
	rule["not_on_list"] = true
	do("POST", "/rules", rule, 201, `"list_trunks":false`)
	do("DELETE", "/lists/1", nil, 409, "Take it off")
	do("DELETE", "/provider/3", nil, 409, "Take it off")
	do("DELETE", "/lists/2", nil, 200, "")
	do("GET", "/provider", nil, 200, `"tenant_rules":1`)

	route := m{"name": "p", "digit_min": 7, "digit_max": 15, "gateway_id": 1, "number_list_id": 1}
	do("POST", "/routes", route, 400, "number list you can use")
	route["number_list_id"] = 3
	do("POST", "/routes", route, 201, `"number_list_id":3`)
	route["toll_allow"] = "emergency"
	do("POST", "/routes", route, 400, "Emergency calls")
}
