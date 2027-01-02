package handlers

import (
	"encoding/json"
	"fmt"
	"testing"

	"callsign/models"
)

func TestSites(t *testing.T) {
	db, app, h := importFixture(t)
	if err := db.AutoMigrate(&models.SettingValue{}, &models.EmergencyRoute{}, &models.ClassOfService{}); err != nil {
		t.Fatal(err)
	}
	app.Get("/sites", h.ListSites)
	app.Post("/sites", h.SaveSite)
	app.Get("/sites/:id", h.GetSite)
	app.Put("/sites/:id", h.SaveSite)
	app.Delete("/sites/:id", h.DeleteSite)
	app.Delete("/locations/:id", h.DeleteLocation)
	a, b := models.Extension{TenantID: 1, Extension: "7001"}, models.Extension{TenantID: 1, Extension: "7002"}
	theirs := models.Extension{TenantID: 2, Extension: "7001"}
	for _, e := range []*models.Extension{&a, &b, &theirs} {
		db.Create(e)
	}
	var office, elsewhere models.Location
	db.Where("name = ?", "Head office").First(&office)
	elsewhere = models.Location{TenantID: 2, Name: "Elsewhere"}
	db.Create(&elsewhere)
	people := func(id uint) string {
		var got []string
		db.Model(&models.Extension{}).Where("site_id = ?", id).Order("extension").Pluck("extension", &got)
		return fmt.Sprint(got)
	}
	send := func(method, path string, body interface{}, want int) models.Site {
		t.Helper()
		st, resp := ivrRequest(t, app, method, path, body)
		if st != want {
			t.Fatalf("%s %s: %d %s, want %d", method, path, st, resp, want)
		}
		var out struct{ Data models.Site }
		json.Unmarshal([]byte(resp), &out)
		return out.Data
	}
	type m = map[string]interface{}
	s := send("POST", "/sites", m{"name": "Denver", "location_id": office.ID, "caller_id_number": "4155550100",
		"timezone": "America/Denver", "extension_ids": []uint{a.ID, b.ID, a.ID}}, 201)
	if s.CallerIDNumber != "+14155550100" || *s.LocationID != office.ID || people(s.ID) != "[7001 7002]" {
		t.Errorf("made %+v with %s", s, people(s.ID))
	}
	path := fmt.Sprint("/sites/", s.ID)
	for _, bad := range []m{{"name": "denver"}, {"name": ""}, {"name": "X", "location_id": elsewhere.ID}, {"name": "X", "hold_music": "nope"},
		{"name": "X", "extension_ids": []uint{theirs.ID}}} {
		send("POST", "/sites", bad, 400)
	}
	if theirs.SiteID != nil || people(s.ID) != "[7001 7002]" {
		t.Error("a refused site moved people")
	}
	// Left out fields stay; people not listed leave.
	if s = send("PUT", path, m{"extension_ids": []uint{b.ID}}, 200); s.Name != "Denver" || s.Timezone != "America/Denver" || people(s.ID) != "[7002]" {
		t.Errorf("changed to %+v with %s", s, people(s.ID))
	}
	if s = send("PUT", path, m{"location_id": 0, "extension_ids": []uint{}}, 200); s.LocationID != nil || people(s.ID) != "[]" {
		t.Errorf("cleared to %+v with %s", s, people(s.ID))
	}
	send("PUT", path, m{"location_id": office.ID, "extension_ids": []uint{a.ID}}, 200)
	// The import puts people in a site by name.
	plan := sendImport(t, app, "/check", "extension,first name,site\n7100,Ada,denver\n7101,Bo,Nowhere\n", 200)
	if raw, _ := json.Marshal(plan); plan.Rows[0].Site != "denver" || len(plan.Rows[0].Problems) != 0 || len(plan.Rows[1].Problems) != 1 {
		t.Errorf("import: %s", raw)
	}
	sendImport(t, app, "/import", "extension,first name,site\n7100,Ada,denver\n", 200)
	if people(s.ID) != "[7001 7100]" {
		t.Errorf("after the import: %s", people(s.ID))
	}
	// A deleted address leaves the site on the default one.
	send("DELETE", fmt.Sprint("/locations/", office.ID), nil, 200)
	if db.First(&s, s.ID); s.LocationID != nil {
		var again models.Site
		if db.First(&again, s.ID); again.LocationID != nil {
			t.Error("the site kept a deleted location")
		}
	}
	db.Model(&models.Extension{}).Where("id = ?", theirs.ID).Update("site_id", nil)
	send("DELETE", path, nil, 200)
	if people(s.ID) != "[]" {
		t.Error("people kept a deleted site")
	}
	send("GET", path, nil, 404)
	send("GET", "/sites/0", nil, 200)
}
