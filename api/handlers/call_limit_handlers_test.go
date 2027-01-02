package handlers

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"callsign/models"
)

func TestCallLimitHandlers(t *testing.T) {
	db, app := newIVRFixture(t)
	if err := db.AutoMigrate(&models.Tenant{}, &models.TenantProfile{}, &models.Extension{}, &models.DefaultOutboundRoute{}, &models.CallLimit{}, &models.ProviderCallLimit{}, &models.CallLimitHit{}); err != nil {
		t.Fatal(err)
	}
	h := &Handler{DB: db}
	app.Get("/l", h.ListCallLimits)
	app.Post("/l", h.SaveCallLimit)
	app.Put("/l/countries", h.SetCallCountries)
	app.Post("/l/hits/:id/allow", h.AllowCallsAgain)
	app.Put("/l/:id", h.SaveCallLimit)
	app.Delete("/l/:id", h.DeleteCallLimit)
	app.Get("/s", h.ListProviderLimits)
	app.Post("/s", h.SaveProviderLimit)
	app.Put("/s/:id", h.SaveProviderLimit)
	app.Delete("/s/:id", h.DeleteProviderLimit)
	app.Post("/s/hits/:id/allow", h.AllowTenantCallsAgain)
	type m = map[string]interface{}
	do := func(method, path string, body interface{}, want int) string {
		t.Helper()
		st, resp := ivrRequest(t, app, method, path, body)
		if st != want {
			t.Fatalf("%s %s: %d %s, want %d", method, path, st, resp, want)
		}
		return resp
	}
	var tenant models.Tenant
	if db.Limit(1).Find(&tenant, 1); tenant.ID == 0 {
		db.Create(&models.Tenant{ID: 1, Name: "Harbour", Domain: "h.test"})
	}
	rule := m{"who": "extension", "kind": "international", "period": "hour", "calls": 5, "action": "stop"}
	do("POST", "/l", rule, 201)
	do("POST", "/l", rule, 409)
	for k, v := range (m{"who": "me", "kind": "emergency", "period": "week", "calls": 0, "action": "x", "minutes": -1}) {
		bad := m{"who": "tenant", "period": "day", "calls": 1, "action": "warn"}
		bad[k] = v
		do("POST", "/l", bad, 400)
	}
	db.Create(&models.CallLimit{TenantID: 2, LimitRule: models.LimitRule{Who: "tenant", Period: "day", Calls: 1, Action: "warn", Enabled: true}})
	do("PUT", "/l/2", m{"calls": 9}, 404)
	do("DELETE", "/l/2", nil, 404)
	do("PUT", "/l/1", m{"enabled": false}, 200)
	do("PUT", "/l/countries", m{"countries": []string{"44", "1 876"}}, 200)
	do("PUT", "/l/countries", m{"countries": []string{"Spain"}}, 400)

	do("POST", "/s", m{"who": "extension", "period": "day", "calls": 0, "action": "warn"}, 400)
	do("POST", "/s", m{"who": "extension", "period": "day", "calls": 30, "action": "warn"}, 201)
	do("POST", "/s", m{"who": "extension", "period": "day", "calls": 0, "action": "warn", "only_tenant": 99}, 400)
	do("POST", "/s", m{"who": "extension", "period": "day", "calls": 40, "action": "warn", "only_tenant": 1}, 201)
	do("POST", "/s", m{"who": "extension", "period": "day", "calls": 50, "action": "warn", "only_tenant": 1}, 409)

	hit := func(tenant uint, provider bool) *models.CallLimitHit {
		x := &models.CallLimitHit{TenantID: tenant, Provider: provider, LimitID: 1, Extension: "1001", At: time.Now(), Period: "hour", Action: "stop", MaxCalls: 5, Calls: 5}
		db.Create(x)
		return x
	}
	mine, theirs, provider := hit(1, false), hit(2, false), hit(1, true)
	resp := do("GET", "/l", nil, 200)
	for _, want := range []string{`"countries":["+44","+1876"]`, `"calls":40`, `"stopping":true`, `"enabled":false`} {
		if !strings.Contains(resp, want) {
			t.Errorf("%s isn't in %s", want, resp)
		}
	}
	if strings.Contains(resp, `"calls":30`) || strings.Contains(resp, "only_tenant") {
		t.Error("the tenant sees the limits on it, not whose they are:", resp)
	}
	allow := func(p string, x *models.CallLimitHit) string { return fmt.Sprintf("%s/hits/%d/allow", p, x.ID) }
	do("POST", allow("/l", mine), nil, 200)
	do("POST", allow("/l", theirs), nil, 404)
	do("POST", allow("/l", provider), nil, 404)
	if resp := do("GET", "/s", nil, 200); !strings.Contains(resp, `"tenant":"`) {
		t.Error(resp)
	}
	do("POST", allow("/s", provider), nil, 200)
	do("DELETE", "/l/1", nil, 200)
	do("DELETE", "/s/1", nil, 200)
}
