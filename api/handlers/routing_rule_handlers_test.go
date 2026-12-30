package handlers

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"callsign/models"
)

func TestTenantRoutingRules(t *testing.T) {
	db, app := newIVRFixture(t)
	if err := db.AutoMigrate(&models.DefaultOutboundRoute{}, &models.Gateway{}, &models.Tenant{}, &models.RoutingGrant{}, &models.NumberList{}, &models.CallBlock{}, &models.FeatureCode{},
		&models.CallFlow{}, &models.Conference{}, &models.Bridge{}, &models.ClassOfService{}, &models.ExtensionProfile{}, &models.AccountCode{}, &models.AccountCodeCheck{}, &models.Connector{}, &models.TimeCondition{}, &models.HolidayList{}, &models.Destination{}, &models.RingGroup{}, &models.Queue{}, &models.VoicemailBox{}); err != nil {
		t.Fatal(err)
	}
	h := &Handler{DB: db}
	app.Get("/rules", h.ListRoutingRulesOfTenant)
	app.Post("/rules", h.CreateRoutingRuleOfTenant)
	app.Post("/rules/test", h.TryRoutingRules)
	app.Put("/rules/order", h.ReorderRoutingRulesOfTenant)
	app.Put("/rules/:id", h.UpdateRoutingRuleOfTenant)
	app.Put("/rules/:id/enabled", h.SwitchRoutingRuleOfTenant)
	app.Delete("/rules/:id", h.DeleteRoutingRuleOfTenant)
	app.Get("/tenants/:id/routing", h.GetTenantRouting)
	app.Put("/tenants/:id/routing", h.SetTenantRouting)
	app.Get("/routes", h.ListSystemOutboundRoutes)
	app.Post("/routes", h.CreateSystemOutboundRoute)
	app.Put("/routes/:id", h.UpdateSystemOutboundRoute)
	app.Delete("/routes/:id", h.DeleteSystemOutboundRoute)

	two := uint(2)
	gw, theirs := models.Gateway{GatewayName: "carrier", Enabled: true}, models.Gateway{GatewayName: "secret", Enabled: true, TenantID: &two}
	db.Create(&gw)
	db.Create(&theirs)
	world := models.DefaultOutboundRoute{Name: "World", GatewayID: gw.ID, DigitPrefix: "+", DigitMin: 7, DigitMax: 15, Enabled: true}
	db.Create(&world)
	other := models.DefaultOutboundRoute{Name: "Not yours", TenantID: &two, Action: models.RouteRefuse, DigitPrefix: "1", DigitMin: 1, DigitMax: 9, Enabled: true}
	db.Create(&other)

	type m = map[string]interface{}
	rule := func(extra m) m {
		out := m{"name": "Branch", "match_on": "dialled", "digit_prefix": "7", "digit_min": 4, "digit_max": 4, "action": "trunk", "gateway_id": gw.ID}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	// Not allowed anything yet.
	for _, bad := range []m{rule(nil), rule(m{"gateway_id": theirs.ID}), rule(m{"action": "global", "global_route_id": world.ID}), rule(m{"action": "sip"})} {
		if st, body := ivrRequest(t, app, "POST", "/rules", bad); st != 400 {
			t.Errorf("%v: %d %s", bad, st, body)
		}
	}
	if _, body := ivrRequest(t, app, "GET", "/rules", nil); strings.Contains(body, "carrier") || strings.Contains(body, "Not yours") || strings.Contains(body, "World") {
		t.Errorf("shown before it's allowed: %s", body)
	}

	// The provider allows a trunk and a route; another tenant's trunk can't be.
	if st, _ := ivrRequest(t, app, "PUT", "/tenants/1/routing", m{"trunks": []uint{theirs.ID}, "global_routes": []uint{}}); st != 400 {
		t.Errorf("another tenant's trunk: %d", st)
	}
	if st, _ := ivrRequest(t, app, "PUT", "/tenants/1/routing", m{"trunks": []uint{gw.ID}}); st != 400 {
		t.Errorf("half a request: %d", st)
	}
	if st, _ := ivrRequest(t, app, "PUT", "/tenants/99/routing", m{"trunks": []uint{}, "global_routes": []uint{}}); st != 404 {
		t.Errorf("no tenant: %d", st)
	}
	if st, body := ivrRequest(t, app, "PUT", "/tenants/1/routing", m{"trunks": []uint{gw.ID, gw.ID}, "global_routes": []uint{world.ID}}); st != 200 || strings.Contains(body, "secret") {
		t.Fatalf("allow: %d %s", st, body)
	}

	ids := []uint{}
	for _, r := range []m{rule(nil), rule(m{"name": "Via", "action": "global", "global_route_id": world.ID, "digit_prefix": "9", "digit_max": 20, "strip_digits": 1}),
		{"name": "No", "action": "refuse", "dial_string": "^555.*$", "match_on": "dialled", "gateway_id": gw.ID, "prepend_digits": "9", "toll_allow": "emergency", "enabled": false}} {
		st, body := ivrRequest(t, app, "POST", "/rules", r)
		var out struct{ Data models.DefaultOutboundRoute }
		json.Unmarshal([]byte(body), &out)
		if st != 201 || out.Data.TenantID == nil || *out.Data.TenantID != 1 {
			t.Fatalf("create: %d %s", st, body)
		}
		ids = append(ids, out.Data.ID)
	}
	var no models.DefaultOutboundRoute
	db.First(&no, ids[2])
	if no.Enabled || no.GatewayID != 0 || no.PrependDigits != "" || no.TollAllow == models.TollEmergency || no.Order != 3 {
		t.Errorf("refuse rule: %+v", no)
	}

	// Another tenant's rule, or the provider's, can't be touched here, and
	// tenants' rules aren't carrier routes.
	for _, id := range []uint{other.ID, world.ID} {
		for _, r := range [][2]string{{"PUT", ""}, {"PUT", "/enabled"}, {"DELETE", ""}} {
			if st, _ := ivrRequest(t, app, r[0], fmt.Sprintf("/rules/%d%s", id, r[1]), rule(m{"enabled": false})); st != 404 {
				t.Errorf("%v on %d: %d", r, id, st)
			}
		}
	}
	for _, method := range []string{"PUT", "DELETE"} {
		if st, _ := ivrRequest(t, app, method, fmt.Sprintf("/routes/%d", ids[0]), rule(nil)); st != 404 {
			t.Errorf("%s as a carrier route: %d", method, st)
		}
	}
	if _, body := ivrRequest(t, app, "GET", "/routes", nil); strings.Contains(body, "Branch") || !strings.Contains(body, "World") {
		t.Errorf("carrier routes: %s", body)
	}
	if st, body := ivrRequest(t, app, "POST", "/routes", m{"name": "x", "gateway_id": theirs.ID, "digit_min": 7, "digit_max": 11}); st != 400 {
		t.Errorf("a global route on a tenant's trunk: %d %s", st, body)
	}

	// The order is the whole table's.
	for _, bad := range [][]uint{{ids[0]}, {ids[0], ids[1], other.ID}, {ids[0], ids[0], ids[1]}, {ids[0], ids[1], ids[2], ids[2]}} {
		if st, _ := ivrRequest(t, app, "PUT", "/rules/order", m{"ids": bad}); st != 409 {
			t.Errorf("order %v: %d", bad, st)
		}
	}
	if st, body := ivrRequest(t, app, "PUT", "/rules/order", m{"ids": []uint{ids[2], ids[0], ids[1]}}); st != 200 {
		t.Fatalf("order: %d %s", st, body)
	}
	db.First(&no, ids[2])
	if no.Order != 1 {
		t.Errorf("order stored: %d", no.Order)
	}

	if st, body := ivrRequest(t, app, "POST", "/rules/test", m{"number": "9 (415) 555-0100", "extension": "1001"}); st != 200 || !strings.Contains(body, `"rule":"Via"`) || !strings.Contains(body, `"sent":"+14155550100"`) {
		t.Errorf("try: %d %s", st, body)
	}
	for _, bad := range []m{{"number": ""}, {"number": "sofia/x"}, {"number": "7123", "extension": "4444"}} {
		if st, _ := ivrRequest(t, app, "POST", "/rules/test", bad); st != 400 {
			t.Errorf("try %v: %d", bad, st)
		}
	}

	// Taken away again: the rule says why it's passed over, and can still
	// be turned off.
	ivrRequest(t, app, "PUT", "/tenants/1/routing", m{"trunks": []uint{}, "global_routes": []uint{world.ID}})
	if _, body := ivrRequest(t, app, "GET", "/rules", nil); !strings.Contains(body, `"problem":"its trunk isn't available to this tenant"`) {
		t.Errorf("problem not shown: %s", body)
	}
	if st, _ := ivrRequest(t, app, "PUT", fmt.Sprintf("/rules/%d/enabled", ids[0]), m{"enabled": false}); st != 200 {
		t.Errorf("turn off: %d", st)
	}
	if st, _ := ivrRequest(t, app, "DELETE", fmt.Sprintf("/routes/%d", world.ID), nil); st != 200 {
		t.Errorf("delete route: %d", st)
	}
	var grants int64
	if db.Model(&models.RoutingGrant{}).Count(&grants); grants != 0 {
		t.Errorf("%d grants left", grants)
	}
}

func TestRoutingRuleConditions(t *testing.T) {
	db, app := newIVRFixture(t)
	if err := db.AutoMigrate(&models.DefaultOutboundRoute{}, &models.Gateway{}, &models.Tenant{}, &models.RoutingGrant{}, &models.NumberList{}, &models.CallBlock{}, &models.FeatureCode{},
		&models.CallFlow{}, &models.Conference{}, &models.Bridge{}, &models.ClassOfService{}, &models.ExtensionProfile{}, &models.AccountCode{}, &models.AccountCodeCheck{}, &models.Connector{}, &models.TimeCondition{}, &models.HolidayList{},
		&models.Destination{}, &models.RingGroup{}, &models.Queue{}, &models.VoicemailBox{}); err != nil {
		t.Fatal(err)
	}
	h := &Handler{DB: db}
	app.Get("/rules", h.ListRoutingRulesOfTenant)
	app.Post("/rules", h.CreateRoutingRuleOfTenant)
	app.Post("/rules/test", h.TryRoutingRules)
	app.Delete("/time/:id", h.DeleteTimeCondition)

	one, two := uint(1), uint(2)
	gw := models.Gateway{GatewayName: "carrier", Enabled: true, TenantID: &one}
	db.Create(&gw)
	mine, theirs := models.TimeCondition{TenantID: 1, Name: "Office", Enabled: true}, models.TimeCondition{TenantID: 2, Name: "Theirs", Enabled: true}
	db.Create(&mine)
	db.Create(&theirs)
	db.Create(&models.Destination{TenantID: 1, DestinationNumber: "+14155550111", Enabled: true})
	db.Create(&models.Destination{TenantID: two, DestinationNumber: "+14155550222", Enabled: true})
	db.Create(&models.RingGroup{TenantID: 1, Name: "Desk", Extension: "6123", Enabled: true})
	db.Create(&models.RingGroup{TenantID: two, Name: "Theirs", Extension: "6999", Enabled: true})

	type m = map[string]interface{}
	rule := func(extra m) m {
		out := m{"name": "R", "digit_prefix": "+1", "digit_min": 11, "digit_max": 11, "action": "trunk", "gateway_id": gw.ID}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	for _, bad := range []m{
		{"tags": []string{"no/slash"}},
		{"time_condition_id": theirs.ID},
		{"caller_id_number": "+14155550222"},
		{"caller_id_number": "+14155550111", "caller_id_name": "${system(x)}"},
		{"action": "inside"},
		{"action": "inside", "dest_type": "ring_group", "dest_target": "6999"},
		{"action": "inside", "dest_type": "external", "dest_target": "+14155550100"},
		{"action": "inside", "dest_type": "custom", "dest_target": "system x"},
	} {
		if st, body := ivrRequest(t, app, "POST", "/rules", rule(bad)); st != 400 {
			t.Errorf("%v: %d %s", bad, st, body)
		}
	}
	for _, good := range []m{
		{"name": "Sales", "tags": []string{" Sales "}, "others_refused": true, "time_condition_id": mine.ID, "outside_hours": true,
			"caller_id_number": "+14155550111", "caller_id_name": "Main"},
		{"name": "Desk", "action": "inside", "dest_type": "ring_group", "dest_target": "6123", "digit_prefix": "+44", "digit_max": 15,
			"caller_id_number": "+14155550111", "strip_digits": 2},
	} {
		if st, body := ivrRequest(t, app, "POST", "/rules", rule(good)); st != 201 {
			t.Fatalf("%v: %d %s", good, st, body)
		}
	}
	var saved []models.DefaultOutboundRoute
	db.Order("id").Find(&saved)
	if r := saved[0]; len(r.Tags) != 1 || r.Tags[0] != "sales" || !r.OthersRefused || r.TimeConditionID == nil || !r.OutsideHours || r.CallerIDName != "Main" {
		t.Errorf("saved: %+v", r)
	}
	if r := saved[1]; r.DestTarget != "6123" || r.CallerIDNumber != "" || r.StripDigits != 0 || r.GatewayID != 0 {
		t.Errorf("inside: %+v", r)
	}
	_, body := ivrRequest(t, app, "GET", "/rules", nil)
	for _, want := range []string{`"destination":"Ring group Desk (6123)"`, `"numbers":["+14155550111"]`, `"name":"Office"`} {
		if !strings.Contains(body, want) {
			t.Errorf("list: no %s in %s", want, body)
		}
	}
	if strings.Contains(body, "Theirs") {
		t.Errorf("another tenant's: %s", body)
	}
	if _, body = ivrRequest(t, app, "POST", "/rules/test", m{"number": "+442071234567"}); !strings.Contains(body, `"outcome":"inside"`) || !strings.Contains(body, `"rule":"Desk"`) {
		t.Errorf("try: %s", body)
	}
	if st, body := ivrRequest(t, app, "DELETE", fmt.Sprintf("/time/%d", mine.ID), nil); st != 409 || !strings.Contains(body, "Sales") {
		t.Errorf("hours in use: %d %s", st, body)
	}
}
