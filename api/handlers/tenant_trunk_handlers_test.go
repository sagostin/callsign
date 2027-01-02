package handlers

import (
	"fmt"
	"strings"
	"testing"

	"callsign/models"
	"callsign/services/trunks"
)

func TestTenantTrunks(t *testing.T) {
	withFakeFS(t)
	db := newTestDB(t, &models.Tenant{}, &models.Gateway{}, &models.RoutingGrant{}, &models.DefaultOutboundRoute{}, &models.NumberList{},
		&models.EmergencyRoute{}, &models.Location{})
	for i, d := range []string{"a.test", "b.test"} {
		db.Create(&models.Tenant{ID: uint(71 + i), Name: d, Domain: d, Enabled: true})
	}
	h := &Handler{DB: db}
	one, two := tenantApp(71), tenantApp(72)
	one.Get("/trunks", h.ListTenantTrunks)
	one.Post("/trunks", h.CreateTenantTrunk)
	one.Put("/trunks/:id", h.UpdateTenantTrunk)
	one.Delete("/trunks/:id", h.DeleteTenantTrunk)
	one.Put("/tenants/:id/routing", h.SetTenantRouting)
	one.Get("/tenants/:id/routing", h.GetTenantRouting)
	one.Post("/gateways", h.CreateGateway)
	one.Put("/gateways/:id", h.UpdateGateway)
	one.Post("/emergency", h.SaveEmergencyRoute)
	two.Post("/trunks", h.CreateTenantTrunk)
	two.Put("/trunks/:id", h.UpdateTenantTrunk)
	two.Delete("/trunks/:id", h.DeleteTenantTrunk)
	two.Get("/trunks", h.ListTenantTrunks)

	do := func(app int, method, path, body string, want int, has string) string {
		t.Helper()
		a := one
		if app == 2 {
			a = two
		}
		st, raw := doJSON(t, a, method, path, body)
		if st != want || !strings.Contains(string(raw), has) {
			t.Errorf("%s %s %s: %d %s, want %d %s", method, path, body, st, raw, want, has)
		}
		return string(raw)
	}
	body := func(name, extra string) string {
		return fmt.Sprintf(`{"name":%q,"enabled":true,"host":"sip.carrier.example","register":true,"username":"acct","password":"hunter2"%s}`, name, extra)
	}

	// Only once the provider allows it, and as many as it does.
	do(1, "POST", "/trunks", body("ours", ""), 403, "provider")
	do(1, "PUT", "/tenants/71/routing", `{"trunks":[],"global_routes":[],"own_trunks":51}`, 400, "up to 50")
	do(1, "PUT", "/tenants/71/routing", `{"trunks":[],"global_routes":[],"own_trunks":1}`, 200, `"own_trunks":1`)
	do(1, "PUT", "/tenants/71/routing", `{"trunks":[],"global_routes":[]}`, 200, `"own_trunks":1`) // not mentioned: as it was
	do(1, "PUT", "/tenants/72/routing", `{"trunks":[],"global_routes":[],"own_trunks":5}`, 200, `"own_trunks":5`)

	for extra, want := range map[string]string{
		`,"host":""`:                             "address",
		`,"host":"bad host"`:                     "isn't a host name",
		`,"host":"a.example;transport=tcp"`:      "isn't a host name",
		`,"host":"localhost"`:                    "isn't a host name",
		`,"port":70000`:                          "port",
		`,"transport":"sctp"`:                    "transport",
		`,"username":""`:                         "username",
		`,"username":"a\"><param"`:               "characters",
		`,"username":"$${default_password}"`:     "characters",
		`,"password":"$${default_password}"`:     "password",
		`,"password":"a\nb"`:                     "password",
		`,"password":""`:                         "Enter the password",
		`,"inbound_from":"0.0.0.0/0"`:            "too wide",
		`,"inbound_from":"203.0.113.1, nowhere"`: "isn't an IP",
	} {
		do(1, "POST", "/trunks", body("ours", extra), 400, want)
	}
	do(1, "POST", "/trunks", body("two words", ""), 400, "name")

	// What the tenant can't choose is as the server has it.
	do(1, "POST", "/trunks", body("ours", `,"port":5080,"context":"b.test","extension":"1001","profile_name":"internal","by_tenant":false,"tenant_id":72`), 200, "ours")
	var g models.Gateway
	db.First(&g, "gateway_name = ?", "ours")
	if !g.ByTenant || g.TenantID == nil || *g.TenantID != 71 || g.Context != "public" || g.ProfileName != "external" || g.Extension != "" || g.Proxy != "sip.carrier.example:5080" || g.Password != "hunter2" {
		t.Fatalf("saved: %+v", g)
	}
	do(1, "POST", "/trunks", body("more", ""), 409, "allows 1")
	do(2, "POST", "/trunks", body("OURS", ""), 409, "taken")
	do(1, "POST", "/gateways", `{"gateway_name":"wide","proxy":"x.example","inbound_from":"203.0.0.0/16"}`, 400, "Access Control")
	do(1, "POST", "/gateways", `{"gateway_name":"Ours","proxy":"x.example"}`, 409, "has that name")
	if list := do(1, "GET", "/trunks", "", 200, `"port":5080`); strings.Contains(list, "hunter2") || !strings.Contains(list, `"has_password":true`) {
		t.Errorf("list: %s", list)
	}
	path := fmt.Sprintf("/trunks/%d", g.ID)

	// Not another tenant's, nor one of the provider's.
	do(2, "PUT", path, body("ours", ""), 404, "")
	do(2, "DELETE", path, "", 404, "")
	if list := do(2, "GET", "/trunks", "", 200, ""); strings.Contains(list, "ours") {
		t.Errorf("another tenant sees it: %s", list)
	}
	own := uint(71)
	db.Create(&models.Gateway{GatewayName: "assigned", TenantID: &own, Enabled: true, Proxy: "secret.example"})
	do(1, "PUT", fmt.Sprintf("/trunks/%d", g.ID+1), body("x", ""), 404, "")
	if list := do(1, "GET", "/trunks", "", 200, `"managed":true`); strings.Contains(list, "secret.example") {
		t.Errorf("the provider's settings shown: %s", list)
	}

	// The saved password goes nowhere new.
	do(1, "PUT", path, body("ours", `,"port":5080,"password":""`), 200, "")
	do(1, "PUT", path, body("ours", `,"password":"","host":"other.example"`), 400, "again")
	do(1, "PUT", path, body("ours", `,"password":"","realm":"other"`), 400, "again")

	// Nor do its SIP headers' values, which nobody is shown.
	headers := func() (out string) {
		var g models.Gateway
		db.First(&g, "gateway_name = ?", "ours")
		for _, h := range g.SIPHeaders {
			out += h.Name + "=" + h.Value + ";"
		}
		return out
	}
	with := func(list, extra string) string { return body("ours", `,"sip_headers":`+list+extra) }
	for list, want := range map[string]string{
		`[{"name":"X-Token","value":""}]`:                                 "Enter a value",
		`[{"name":"","value":"a"}]`:                                       "name",
		`[{"name":"X Token","value":"a"}]`:                                "isn't a SIP header's name",
		`[{"name":"from","value":"a"}]`:                                   "can't be set",
		`[{"name":"X-CallSign-Pass","value":"a"}]`:                        "can't be set",
		`[{"name":"X-Token","value":"$${default_password}"}]`:             "plain characters",
		`[{"name":"X-Token","value":"a\r\nFrom: b"}]`:                     "plain characters",
		`[{"name":"X-Token","value":"a"},{"name":"x-token","value":"b"}]`: "twice",
	} {
		do(1, "PUT", path, with(list, ""), 400, want)
	}
	do(1, "PUT", path, with(`[{"name":"X-Token","value":"s3cret"},{"name":"P-Charge-Info","value":"<sip:+15551234567@x.example>"}]`, ""), 200, "")
	if list := do(1, "GET", "/trunks", "", 200, `"name":"X-Token","value":""`); strings.Contains(list, "s3cret") {
		t.Errorf("a header's value shown: %s", list)
	}
	do(1, "PUT", path, body("ours", ""), 200, "") // not mentioned: as they were
	do(1, "PUT", path, with(`[{"name":"X-Token","value":""}]`, ""), 200, "")
	if got := headers(); got != "X-Token=s3cret;" {
		t.Errorf("headers: %s", got)
	}
	do(1, "PUT", path, with(`[{"name":"X-Token","value":""}]`, `,"host":"other.example"`), 400, "X-Token again")
	do(1, "PUT", path, body("ours", `,"host":"other.example"`), 400, "X-Token again")
	do(1, "PUT", path, with(`[]`, ""), 200, "")
	if got := headers(); got != "" {
		t.Errorf("still there: %s", got)
	}

	// The provider's trunks have them too.
	made := do(1, "POST", "/gateways", `{"gateway_name":"house","proxy":"x.example","sip_headers":[{"name":"X-Token","value":"s3cret"}]}`, 201, `"sip_headers":[{"name":"X-Token","value":""}]`)
	var house models.Gateway
	db.First(&house, "gateway_name = ?", "house")
	at := fmt.Sprintf("/gateways/%d", house.ID)
	if strings.Contains(made, "s3cret") || len(house.SIPHeaders) != 1 || house.SIPHeaders[0].Value != "s3cret" {
		t.Errorf("made %s, saved %+v", made, house.SIPHeaders)
	}
	do(1, "PUT", at, `{"gateway_name":"house","description":"x"}`, 200, `"name":"X-Token"`)
	do(1, "PUT", at, `{"gateway_name":"house","sip_headers":[{"name":"x-token","value":""},{"name":"X-More","value":"1"}]}`, 200, `"X-More"`)
	do(1, "PUT", at, `{"gateway_name":"house","sip_headers":[{"name":"Via","value":"1"}]}`, 400, "can't be set")
	house = models.Gateway{}
	db.First(&house, "gateway_name = ?", "house")
	if len(house.SIPHeaders) != 2 || house.SIPHeaders[0].Value != "s3cret" {
		t.Errorf("after: %+v", house.SIPHeaders)
	}

	// The provider doesn't change it, and emergency calls don't use it.
	do(1, "PUT", fmt.Sprintf("/gateways/%d", g.ID), `{"gateway_name":"ours","context":"b.test"}`, 409, "looks after it")
	do(1, "POST", "/emergency", fmt.Sprintf(`{"tenant_id":71,"gateway_ids":[%d]}`, g.ID), 400, "emergency calls can't")

	// Taken away, rules pass it over.
	db.Create(&models.DefaultOutboundRoute{TenantID: &own, Name: "Out", DigitPrefix: "+1", GatewayID: g.ID, Enabled: true})
	works := func(want int) {
		t.Helper()
		var live []models.Gateway
		if err := models.LiveTrunks(db).Where("by_tenant = ?", true).Find(&live).Error; err != nil || len(live) != want {
			t.Errorf("%d trunks work, want %d (%v)", len(live), want, err)
		}
	}
	works(1)
	do(1, "PUT", "/tenants/71/routing", `{"trunks":[],"global_routes":[],"own_trunks":0}`, 200, `"trunks_added":1`)
	works(0)
	do(1, "GET", "/trunks", "", 200, "any more")
	do(1, "PUT", path, body("ours", ""), 403, "")
	do(1, "DELETE", path, "", 409, "Out")
	db.Where("1 = 1").Delete(&models.DefaultOutboundRoute{})
	do(1, "DELETE", path, "", 200, "")
}

func TestTrunkState(t *testing.T) {
	for out, want := range map[string]string{
		"Name    \tx\nState   \tREGED\nStatus  \tUP\n": "registered",
		"State   \tNOREG\nStatus  \tUP (ping)\n":       "up",
		"State   \tNOREG\nStatus  \tDOWN (ping)\n":     "down",
		"State   \tFAIL_WAIT\nStatus  \tDOWN\n":        "down",
		"State   \tTRYING\nStatus  \tDOWN\n":           "connecting",
		"Invalid Gateway!\n":                           "unknown",
	} {
		if got := trunks.State(out); got != want {
			t.Errorf("%q: %s", out, got)
		}
	}
}

// A trunk that isn't meant to register is ready without it.
func TestGatewayStatus(t *testing.T) {
	const noreg, reged = "State   \tNOREG\nStatus  \tUP\n", "State   \tREGED\nStatus  \tUP\n"
	for _, c := range []struct {
		enabled, register bool
		out, want         string
	}{
		{true, false, noreg, "up"},
		{true, true, noreg, "down"},
		{true, true, reged, "registered"},
		{true, true, "State   \tTRYING\nStatus  \tDOWN\n", "connecting"},
		{true, false, "State   \tNOREG\nStatus  \tDOWN (ping)\n", "down"},
		{true, false, "Invalid Gateway!\n", "not_loaded"},
		{true, false, "", "unknown"},
		{false, true, reged, "off"},
	} {
		if got := trunks.Status(&models.Gateway{Enabled: c.enabled, Register: c.register}, c.out); got != c.want {
			t.Errorf("enabled %v, register %v, %q: %s, want %s", c.enabled, c.register, c.out, got, c.want)
		}
	}
}

// The provider adds a trunk for everyone, or for one tenant that exists. A
// tenant's scope decides over what the request says.
func TestProviderAddsTrunkForOneTenant(t *testing.T) { // no switch: nothing to reload
	db := newTestDB(t, &models.Tenant{}, &models.Gateway{}, &models.DefaultOutboundRoute{}, &models.EmergencyRoute{})
	db.Create(&models.Tenant{ID: 71, Name: "a", Domain: "a.test", Enabled: true})
	db.Create(&models.Tenant{ID: 72, Name: "b", Domain: "b.test", Enabled: true})
	h := &Handler{DB: db}
	provider, tenant := tenantApp(0), tenantApp(71)
	provider.Post("/gateways", h.CreateGateway)
	provider.Put("/gateways/:id", h.UpdateGateway)
	tenant.Post("/gateways", h.CreateGateway)

	for i, c := range []struct {
		scoped bool
		extra  string
		status int
		owner  uint // 0: every tenant's
	}{
		{false, ``, 201, 0},
		{false, `,"tenant_id":null`, 201, 0},
		{false, `,"tenant_id":0`, 201, 0},
		{false, `,"tenant_id":71`, 201, 71},
		{false, `,"tenant_id":99`, 400, 0},
		{true, `,"tenant_id":72`, 201, 71},
	} {
		app, name := provider, fmt.Sprintf("trunk-%d", i)
		if c.scoped {
			app = tenant
		}
		st, raw := doJSON(t, app, "POST", "/gateways", fmt.Sprintf(`{"gateway_name":%q,"proxy":"x.example"%s}`, name, c.extra))
		if st != c.status {
			t.Errorf("%s: %d %s, want %d", c.extra, st, raw, c.status)
			continue
		}
		if st != 201 {
			continue
		}
		owner := func() (id uint) {
			var g models.Gateway
			db.Where("gateway_name = ?", name).First(&g)
			if g.ByTenant {
				t.Errorf("%s: marked as added by the tenant", c.extra)
			}
			if g.TenantID != nil {
				id = *g.TenantID
			}
			return id
		}
		if got := owner(); got != c.owner {
			t.Errorf("%s: belongs to %d, want %d", c.extra, got, c.owner)
		}
		if c.scoped || c.owner == 0 {
			continue
		}
		// Editing it without naming the tenant leaves it that tenant's.
		var g models.Gateway
		db.Where("gateway_name = ?", name).First(&g)
		if st, raw := doJSON(t, provider, "PUT", fmt.Sprintf("/gateways/%d", g.ID), fmt.Sprintf(`{"gateway_name":%q,"proxy":"y.example"}`, name)); st != 200 {
			t.Errorf("edit: %d %s", st, raw)
		}
		if got := owner(); got != c.owner {
			t.Errorf("after an edit it belongs to %d, want %d", got, c.owner)
		}
	}
}
