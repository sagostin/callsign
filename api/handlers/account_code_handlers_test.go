package handlers

import (
	"fmt"
	"strings"
	"testing"

	"callsign/models"
)

func TestAccountCodes(t *testing.T) {
	db, app := newIVRFixture(t)
	if err := db.AutoMigrate(&models.AccountCode{}, &models.DefaultOutboundRoute{}, &models.Gateway{}, &models.RoutingGrant{}, &models.EmergencyRoute{},
		&models.Extension{}, &models.ClassOfService{}); err != nil {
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
	if c, _ := models.FindAccountCode(db, 1, "24680", nil); c == nil || c.ID != code.ID {
		t.Error("an edit without digits lost them")
	}
	db.Create(&models.AccountCode{TenantID: 2, Name: "theirs", Sealed: "x"})
	var theirs models.AccountCode
	db.Where("tenant_id = 2").First(&theirs)
	do("PUT", fmt.Sprintf("/codes/%d", theirs.ID), m{"name": "mine"}, 404)
	do("DELETE", fmt.Sprintf("/codes/%d", theirs.ID), nil, 404)
	do("DELETE", path, nil, 200)
}
