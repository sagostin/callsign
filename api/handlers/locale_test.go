package handlers

import (
	"strings"
	"testing"

	"callsign/models"
)

func TestUsualRoutes(t *testing.T) {
	db, app := newIVRFixture(t)
	if err := db.AutoMigrate(&models.DefaultOutboundRoute{}, &models.Gateway{}, &models.Tenant{}, &models.RoutingGrant{}); err != nil {
		t.Fatal(err)
	}
	h := &Handler{DB: db}
	app.Post("/usual", h.AddUsualRoutes)
	gw := models.Gateway{GatewayName: "carrier", Enabled: true}
	db.Create(&gw)
	one := uint(1)
	theirs := models.Gateway{GatewayName: "theirs", Enabled: true, TenantID: &one}
	db.Create(&theirs)
	db.Create(&models.DefaultOutboundRoute{Name: "Mine", DigitPrefix: "+44", DigitMin: 7, DigitMax: 15, Enabled: true})
	db.Create(&models.DefaultOutboundRoute{Name: "By 011", DigitPrefix: "+", DigitMin: 7, DigitMax: 15, StripDigits: 1, PrependDigits: "011", Enabled: true})

	for _, bad := range []map[string]interface{}{
		{"country": "XX", "gateway_id": gw.ID}, {"country": "GB"}, {"country": "GB", "gateway_id": theirs.ID},
	} {
		if st, body := ivrRequest(t, app, "POST", "/usual", bad); st != 400 {
			t.Errorf("%v: %d %s", bad, st, body)
		}
	}
	in := map[string]interface{}{"country": "GB", "gateway_id": gw.ID}
	if st, body := ivrRequest(t, app, "POST", "/usual", in); st != 200 || !strings.Contains(string(body), `"added":3`) || !strings.Contains(string(body), `"changed":1`) {
		t.Fatalf("first: %d %s", st, body)
	}
	if st, body := ivrRequest(t, app, "POST", "/usual", in); st != 200 || !strings.Contains(string(body), `"added":0`) || !strings.Contains(string(body), `"changed":0`) {
		t.Fatalf("again: %d %s", st, body)
	}
	var routes []models.DefaultOutboundRoute
	db.Order("id").Find(&routes)
	if len(routes) != 5 || routes[1].GatewayID != 0 {
		t.Fatalf("routes: %+v", routes)
	}
	for _, r := range append(routes[:1:1], routes[2:]...) {
		if r.GatewayID != gw.ID {
			t.Errorf("%s has trunk %d", r.Name, r.GatewayID)
		}
	}
}

func TestLocaleFollowsTheTenant(t *testing.T) {
	db, app := newIVRFixture(t)
	if err := db.AutoMigrate(&models.Tenant{}, &models.DeviceProfile{}); err != nil {
		t.Fatal(err)
	}
	h := &Handler{DB: db}
	app.Get("/locale", h.GetLocale)
	var tenant models.Tenant
	if db.First(&tenant, 1).Error != nil {
		tenant = models.Tenant{ID: 1, Name: "T", Domain: "locale.test"}
		db.Create(&tenant)
	}
	db.Model(&tenant).Update("settings", `{"country":"GB","timezone":"Europe/London"}`)
	st, body := ivrRequest(t, app, "GET", "/locale", nil)
	for _, want := range []string{`"country":"GB"`, `"timezone":"Europe/London"`, `"example":"+442079460958"`, `"example_dialled":"02079460958"`, `"DD/MM/YYYY"`, `"24h"`} {
		if st != 200 || !strings.Contains(string(body), want) {
			t.Errorf("%d: no %s in %s", st, want, body)
		}
	}
}
