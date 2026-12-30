package handlers

import (
	"strings"
	"testing"

	"callsign/models"
)

func TestCountries(t *testing.T) {
	db, app := newIVRFixture(t)
	if err := db.AutoMigrate(&models.CustomCountry{}, &models.Tenant{}, &models.EmergencyRoute{}, &models.NumberList{}, &models.Extension{}, &models.FeatureCode{}); err != nil {
		t.Fatal(err)
	}
	h := &Handler{DB: db}
	app.Get("/countries", h.ListCountries)
	app.Post("/countries", h.SaveCountry)
	app.Put("/countries/:code", h.SaveCountry)
	app.Delete("/countries/:code", h.DeleteCountry)
	t.Cleanup(func() { // other tests start from the built-in ones
		db.Where("1 = 1").Delete(&models.CustomCountry{})
		if err := models.LoadCountries(db); err != nil {
			t.Error(err)
		}
	})
	pt := func() map[string]interface{} {
		return map[string]interface{}{"code": "PT", "name": "Portugal", "calling_code": "351", "exit_code": "00", "min_digits": 9, "max_digits": 9,
			"example": "+351212345678", "time_zone": "Europe/Lisbon", "emergency_numbers": []string{"112"}}
	}
	do := func(method, path string, in interface{}, want int, text string) {
		t.Helper()
		if st, body := ivrRequest(t, app, method, path, in); st != want || !strings.Contains(string(body), text) {
			t.Errorf("%s %s: %d %s, want %d %q", method, path, st, body, want, text)
		}
	}
	bad := pt()
	bad["example"] = ""
	do("POST", "/countries", bad, 400, "+351 first")
	do("PUT", "/countries/PT", pt(), 404, "")
	do("POST", "/countries", pt(), 201, `"code":"PT"`)
	do("POST", "/countries", pt(), 409, "already")
	do("POST", "/countries", map[string]interface{}{"code": "fr"}, 409, "France is in the list already")
	if got := models.CountryByCode("PT").ToE164("212345678"); got != "+351212345678" {
		t.Errorf("not in use: %s", got)
	}
	changed := pt()
	changed["emergency_numbers"] = []string{"112", "117"}
	do("PUT", "/countries/pt", changed, 200, "117")
	if !models.CountryByCode("PT").IsEmergency("117") {
		t.Error("the change isn't in use")
	}

	tenant := models.Tenant{ID: 91, Name: "Lisbon Office", Domain: "lisbon.test", Settings: `{"country":"PT"}`}
	db.Create(&tenant)
	do("DELETE", "/countries/PT", nil, 409, "Lisbon Office")
	db.Create(&models.Extension{TenantID: 91, Extension: "118", Enabled: true})
	changed["emergency_numbers"] = []string{"112", "118"}
	do("PUT", "/countries/PT", changed, 409, "118 is")
	do("GET", "/countries", nil, 200, `"tenants":1`)
	db.Unscoped().Delete(&tenant)
	do("DELETE", "/countries/PT", nil, 200, "")
	do("DELETE", "/countries/PT", nil, 404, "")
	do("DELETE", "/countries/US", nil, 400, "Built-in")
	if models.KnownCountry("PT") {
		t.Error("still known")
	}
}
