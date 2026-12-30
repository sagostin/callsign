package handlers

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"callsign/models"
	"callsign/utils/egress"
)

func TestAccountCodes(t *testing.T) {
	db, app := newIVRFixture(t)
	if err := db.AutoMigrate(&models.AccountCode{}, &models.AccountCodeCheck{}, &models.Connector{}, &models.DefaultOutboundRoute{}, &models.Gateway{}, &models.Tenant{}, &models.RoutingGrant{}, &models.EmergencyRoute{},
		&models.Extension{}, &models.ClassOfService{}, &models.ExtensionProfile{}); err != nil {
		t.Fatal(err)
	}
	h := &Handler{DB: db}
	app.Get("/codes", h.ListAccountCodes)
	app.Post("/codes", h.CreateAccountCode)
	app.Post("/codes/import", h.ImportAccountCodes)
	app.Put("/codes/:id", h.UpdateAccountCode)
	app.Delete("/codes/:id", h.DeleteAccountCode)
	type m = map[string]interface{}
	do := func(method, path string, body interface{}, want int) string {
		t.Helper()
		st, resp := ivrRequest(t, app, method, path, body)
		if st != want {
			t.Fatalf("%s %s: %d %s, want %d", method, path, st, resp, want)
		}
		return resp
	}
	gw := models.Gateway{GatewayName: "g", Enabled: true}
	db.Create(&gw)
	db.Create(&models.DefaultOutboundRoute{Name: "satellite", DigitPrefix: "+870", DigitMin: 7, DigitMax: 15, GatewayID: gw.ID, Enabled: true, NeedsCode: true, Tags: []string{"sat"}})

	if resp := do("POST", "/codes", m{"name": "Smith", "pin": "24680", "account_code": "M-101", "tags": []string{"Sat"}}, 201); strings.Contains(resp, "24680") || strings.Contains(resp, "ealed") {
		t.Error("the digits came back:", resp)
	}
	do("POST", "/codes", m{"name": "Jones", "pin": "24680"}, 400)
	do("POST", "/codes", m{"name": "Jones"}, 400)
	do("POST", "/codes", m{"pin": "1357"}, 400)
	do("POST", "/codes", m{"name": "Jones", "pin": "1357", "account_code": "a;b=c"}, 400)
	resp := do("POST", "/codes/import", m{"codes": []m{{"name": "A", "pin": "1001"}, {"name": "B", "pin": "1001"}, {"name": "C", "pin": "12"}, {"name": "D", "pin": "1004", "enabled": false}}}, 200)
	if !strings.Contains(resp, `"added":2`) || !strings.Contains(resp, `"row":2`) || !strings.Contains(resp, `"row":3`) {
		t.Error(resp)
	}
	resp = do("GET", "/codes", nil, 200)
	if !strings.Contains(resp, `"name":"satellite"`) || !strings.Contains(resp, `"codes":1`) || strings.Contains(resp, "24680") {
		t.Error(resp)
	}

	var code models.AccountCode
	db.Where("name = ?", "Smith").First(&code)
	path := fmt.Sprintf("/codes/%d", code.ID)
	models.CountAccountCode(db, code.ID)
	do("PUT", path, m{"name": "Smith & Co", "account_code": "M-102", "enabled": false}, 200) // the digits stay
	db.First(&code, code.ID)
	if code.Name != "Smith & Co" || code.Enabled || code.Uses != 1 || code.Account != "M-102" {
		t.Errorf("after an edit: %+v", code)
	}
	db.Model(&code).Update("enabled", true)
	if c, _, _ := models.FindAccountCode(db, 1, "24680", nil); c == nil || c.ID != code.ID {
		t.Error("an edit without digits lost them")
	}
	db.Create(&models.AccountCode{TenantID: 2, Name: "theirs", Sealed: "x"})
	var theirs models.AccountCode
	db.Where("tenant_id = 2").First(&theirs)
	do("PUT", fmt.Sprintf("/codes/%d", theirs.ID), m{"name": "mine"}, 404)
	do("DELETE", fmt.Sprintf("/codes/%d", theirs.ID), nil, 404)
	do("DELETE", path, nil, 200)
}

func TestAccountCodeCheck(t *testing.T) {
	egress.SetAllowedCIDRs([]string{"127.0.0.0/8"})
	t.Cleanup(func() { egress.SetAllowedCIDRs(nil) })
	db, app := newIVRFixture(t)
	if err := db.AutoMigrate(&models.AccountCode{}, &models.AccountCodeCheck{}, &models.Connector{}, &models.DefaultOutboundRoute{}, &models.Gateway{}, &models.Tenant{}, &models.RoutingGrant{}, &models.EmergencyRoute{},
		&models.Extension{}, &models.ClassOfService{}, &models.ExtensionProfile{}, &models.EventOutbox{}, &models.EventDelivery{}, &models.EventSubscription{}, &models.FeatureCode{}); err != nil {
		t.Fatal(err)
	}
	h := &Handler{DB: db}
	app.Get("/codes", h.ListAccountCodes)
	app.Put("/codes/check", h.SetAccountCodeCheck)
	app.Post("/codes/check/test", h.TryAccountCodeCheck)
	app.Delete("/connectors/:id", h.DeleteConnector)
	type m = map[string]interface{}
	do := func(method, path string, body interface{}, want int, has string) {
		t.Helper()
		if st, resp := ivrRequest(t, app, method, path, body); st != want || !strings.Contains(resp, has) {
			t.Errorf("%s %s: %d %s, want %d %s", method, path, st, resp, want, has)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, `{"valid":%t,"account_code":"M-9","tags":["legal"]}`, strings.Contains(string(b), `"code":"48213"`) && strings.Contains(string(b), `"test":true`))
	}))
	defer srv.Close()
	mine := models.Connector{TenantID: 1, Name: "Billing", URL: srv.URL, Enabled: true, TimeoutMS: 2000}
	theirs := models.Connector{TenantID: 2, Name: "Theirs", URL: srv.URL, Enabled: true}
	db.Create(&mine)
	db.Create(&theirs)

	do("GET", "/codes", nil, 200, `"check":null`)
	do("POST", "/codes/check/test", m{"pin": "48213"}, 409, "save first")
	do("PUT", "/codes/check", m{"connector_id": theirs.ID, "enabled": true}, 400, "this tenant's connectors")
	do("PUT", "/codes/check", m{"connector_id": mine.ID, "path": "http://elsewhere", "enabled": true}, 400, "path")
	do("PUT", "/codes/check", m{"connector_id": mine.ID, "enabled": false}, 200, `"enabled":false`)
	do("PUT", "/codes/check", m{"connector_id": mine.ID, "path": "/x", "enabled": true}, 200, `"path":"/x"`)
	do("GET", "/codes", nil, 200, `"check_works":true`)
	do("POST", "/codes/check/test", m{"pin": "48213", "number": "4155550100", "tags": []string{"legal"}}, 200, `"opens":true`)
	do("POST", "/codes/check/test", m{"pin": "48213", "tags": []string{"sat"}}, 200, `"opens":false`)
	do("POST", "/codes/check/test", m{"pin": "11111"}, 200, `"valid":false`)
	do("POST", "/codes/check/test", m{"pin": "12a"}, 400, "digits")
	do("DELETE", fmt.Sprintf("/connectors/%d", mine.ID), nil, 409, "Account codes")
	do("PUT", "/codes/check", m{"connector_id": 0}, 200, "null")
	do("DELETE", fmt.Sprintf("/connectors/%d", mine.ID), nil, 204, "")
}

func TestAnyCodeInput(t *testing.T) {
	yes := true
	for _, c := range []struct {
		name     string
		in       outboundRouteInput
		any, bad bool
	}{
		{"any", outboundRouteInput{NeedsCode: &yes, AnyCode: true, CodeMin: 4, CodeMax: 8}, true, false},
		{"no limits", outboundRouteInput{NeedsCode: &yes, AnyCode: true}, true, false},
		{"a right one", outboundRouteInput{NeedsCode: &yes, CodeMin: 4}, false, false},
		{"the wrong way round", outboundRouteInput{NeedsCode: &yes, AnyCode: true, CodeMin: 8, CodeMax: 4}, false, true},
		{"too long", outboundRouteInput{NeedsCode: &yes, AnyCode: true, CodeMax: 40}, false, true},
	} {
		r := models.DefaultOutboundRoute{NeedsCode: true, AnyCode: true, CodeMin: 1}
		if err := c.in.applyAnyCode(&r); (err != nil) != c.bad || r.AnyCode != c.any || (!c.any && r.CodeMin != 0) {
			t.Errorf("%s: %+v %v", c.name, r, err)
		}
	}
}
