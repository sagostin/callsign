package handlers

import (
	"encoding/json"
	"testing"

	"callsign/models"
)

// Numbers are read the way the tenant's country writes them, and one typed
// with + is kept.
func TestNumberCountry(t *testing.T) {
	for _, c := range []struct{ country, typed, want string }{
		{"US", "(512) 555-0142", "+15125550142"},
		{"US", "1 512 555 0142", "+15125550142"},
		{"US", "+47 21 23 45 67", "+4721234567"}, // ten digits, but not a US number
		{"GB", "020 7946 0958", "+442079460958"},
		{"GB", "+44 20 7946 0958", "+442079460958"},
		{"GB", "44 20 7946 0958", "+442079460958"},
		{"US", "front desk", ""},
	} {
		t.Run(c.country+" "+c.typed, func(t *testing.T) {
			db := numbersDB(t)
			h := &Handler{DB: db}
			db.Create(&models.Tenant{ID: 1, Name: "One", Domain: "one.test", Settings: `{"country":"` + c.country + `"}`})
			db.Create(&models.RoutingGrant{TenantID: 1, Kind: models.GrantNumbers, TargetID: 1})
			app := tenantApp(1)
			app.Post("/numbers", h.CreateNumber)
			app.Put("/numbers/:id", h.UpdateNumber)
			body, _ := json.Marshal(map[string]interface{}{"destination_number": c.typed, "destination_type": "hangup"})
			st, raw := doJSON(t, app, "POST", "/numbers", string(body))
			if c.want == "" {
				if st != 400 {
					t.Fatalf("%d %s", st, raw)
				}
				return
			}
			var d models.Destination
			if db.First(&d); st != 201 || d.DestinationNumber != c.want {
				t.Fatalf("%d saved %q, want %q: %s", st, d.DestinationNumber, c.want, raw)
			}

			// Editing something else leaves an older record's number be, and
			// a changed one is read the same way.
			db.Model(&d).Update("destination_number", "5551234")
			if st, raw = doJSON(t, app, "PUT", "/numbers/"+itoa(d.ID), `{"description":"x"}`); st != 200 {
				t.Fatalf("%d %s", st, raw)
			}
			if db.First(&d, d.ID); d.DestinationNumber != "5551234" {
				t.Errorf("untouched number became %q", d.DestinationNumber)
			}
			db.Where("1 = 1").Delete(&models.SystemNumber{}) // or it's spare, and not the tenant's to take
			if st, raw = doJSON(t, app, "PUT", "/numbers/"+itoa(d.ID), string(body)); st != 200 {
				t.Fatalf("%d %s", st, raw)
			}
			if db.First(&d, d.ID); d.DestinationNumber != c.want {
				t.Errorf("changed to %q, want %q", d.DestinationNumber, c.want)
			}
		})
	}
}
