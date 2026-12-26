package handlers

import (
	"fmt"
	"strings"
	"testing"

	"callsign/models"
)

func TestLocations(t *testing.T) {
	db, app := newIVRFixture(t)
	if err := db.AutoMigrate(&models.Location{}, &models.SystemNumber{}); err != nil {
		t.Fatal(err)
	}
	h := &Handler{DB: db}
	app.Get("/locations", h.ListLocations)
	app.Post("/locations", h.CreateLocation)
	app.Put("/locations/:id", h.UpdateLocation)
	app.Delete("/locations/:id", h.DeleteLocation)
	type m = map[string]interface{}
	do := func(method, path string, body interface{}, want int) string {
		t.Helper()
		st, resp := ivrRequest(t, app, method, path, body)
		if st != want {
			t.Fatalf("%s %s: %d %s, want %d", method, path, st, resp, want)
		}
		return resp
	}
	defaults := func() (out []string) {
		db.Model(&models.Location{}).Where("tenant_id = 1 AND is_default = ?", true).Pluck("name", &out)
		return
	}

	if resp := do("POST", "/locations", m{"name": "HQ"}, 400); !strings.Contains(resp, "street address") {
		t.Errorf("an address is needed: %s", resp)
	}
	do("POST", "/locations", m{"name": "HQ", "address1": "1 Main St", "address2": "Floor 2", "city": "Portland", "caller_id": "2075550100"}, 201)
	var first models.Location
	if db.First(&first, 1); first.CallerID != "+12075550100" {
		t.Errorf("callback number stored as %q", first.CallerID)
	}
	do("POST", "/locations", m{"name": "Lab", "address1": "9 Dock Rd", "city": "Portland"}, 201)
	if d := defaults(); fmt.Sprint(d) != "[HQ]" {
		t.Errorf("the first location is the default: %v", d)
	}
	do("PUT", "/locations/2", m{"is_default": true}, 200)
	if d := defaults(); fmt.Sprint(d) != "[Lab]" {
		t.Errorf("one default: %v", d)
	}
	do("PUT", "/locations/1", m{"address2": "", "caller_id": ""}, 200)
	var hq models.Location
	db.First(&hq, 1)
	if hq.Address2 != "" || hq.CallerID != "" || hq.Address1 != "1 Main St" {
		t.Errorf("cleared fields: %+v", hq)
	}

	// Another tenant's number would go out as this one's callback number.
	other := uint(2)
	num := models.SystemNumber{TenantID: &other, PhoneNumber: "+13125550100"}
	if err := db.Create(&num).Error; err != nil {
		t.Fatal(err)
	}
	do("PUT", "/locations/1", m{"system_number_id": num.ID}, 400)

	db.Model(&models.Extension{}).Where("extension = '1001'").Update("location_id", 1)
	do("DELETE", "/locations/1", nil, 200)
	var ext models.Extension
	db.Where("extension = '1001'").First(&ext)
	if ext.LocationID != nil {
		t.Errorf("the extension is still at a deleted location: %d", *ext.LocationID)
	}
}

func TestEmergencyAlertSettings(t *testing.T) {
	db, app := newIVRFixture(t)
	if err := db.AutoMigrate(&models.EmergencyAlerts{}, &models.EmergencyCall{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&models.Destination{TenantID: 1, DestinationNumber: "+12075550100", SMSEnabled: true})
	db.Create(&models.Destination{TenantID: 2, DestinationNumber: "+13125550100", SMSEnabled: true})
	db.Create(&models.EmergencyCall{TenantID: 2, CallID: "theirs", Number: "911"})
	h := &Handler{DB: db}
	app.Get("/alerts", h.GetEmergencyAlerts)
	app.Put("/alerts", h.UpdateEmergencyAlerts)
	app.Get("/calls", h.ListEmergencyCalls)
	type m = map[string]interface{}
	for _, tc := range []struct {
		body m
		want int
	}{
		{m{"emails": []string{"nope"}}, 400},
		{m{"emails": []string{"a@b.com\r\nBcc: x@y.com"}}, 400},
		{m{"phones": []string{"911"}, "text_from": "+12075550100"}, 400},
		{m{"phones": []string{"2075550111"}}, 400},
		{m{"phones": []string{"2075550111"}, "text_from": "+13125550100"}, 400}, // another tenant's number
		{m{"emails": []string{"a@b.com"}}, 200},
		{m{"emails": []string{" a@b.com ", "A@b.com"}, "phones": []string{"(207) 555-0111"}, "text_from": "+12075550100"}, 200},
	} {
		if st, resp := ivrRequest(t, app, "PUT", "/alerts", tc.body); st != tc.want {
			t.Errorf("%v: %d %s, want %d", tc.body, st, resp, tc.want)
		}
	}
	a := models.EmergencyAlertsOf(db, 1)
	if fmt.Sprint(a.Emails, a.Phones) != "[a@b.com] [+12075550111]" {
		t.Errorf("stored: %+v", a)
	}
	var rows int64
	if db.Model(&models.EmergencyAlerts{}).Count(&rows); rows != 1 {
		t.Errorf("%d rows for one tenant", rows)
	}
	if _, resp := ivrRequest(t, app, "GET", "/calls", nil); strings.Contains(resp, "theirs") {
		t.Errorf("another tenant's calls are listed: %s", resp)
	}
}
