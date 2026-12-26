package handlers

import (
	"fmt"
	"strings"
	"testing"

	"callsign/models"
)

func TestSpeedDialLists(t *testing.T) {
	db, app := newIVRFixture(t)
	h := &Handler{DB: db}
	app.Get("/speed-dials", h.ListSpeedDialGroups)
	app.Post("/speed-dials", h.CreateSpeedDialGroup)
	app.Put("/speed-dials/:id", h.UpdateSpeedDialGroup)
	do := func(method, path string, body interface{}, want int) string {
		t.Helper()
		st, resp := ivrRequest(t, app, method, path, body)
		if st != want {
			t.Fatalf("%s %s: %d %s, want %d", method, path, st, resp, want)
		}
		return resp
	}
	type m = map[string]interface{}
	entry := func(slot int, dest string) []m { return []m{{"slot": slot, "label": "A", "destination": dest}} }

	do("POST", "/speed-dials", m{"name": "Main", "prefix": "*0", "enabled": false, "entries": entry(12, "415-555-0100")}, 201)
	var g models.SpeedDialGroup
	db.First(&g)
	if g.Enabled || g.TenantID != 1 || g.Entries[0].Destination != "4155550100" {
		t.Fatalf("stored: %+v", g)
	}
	path := fmt.Sprintf("/speed-dials/%d", g.ID)

	// Turning it on keeps everything else.
	do("PUT", path, m{"enabled": true}, 200)
	db.First(&g, g.ID)
	if !g.Enabled || g.Name != "Main" || len(g.Entries) != 1 {
		t.Fatalf("after turning on: %+v", g)
	}

	if resp := do("POST", "/speed-dials", m{"name": "X", "prefix": "9", "entries": entry(11, "1001")}, 400); !strings.Contains(resp, "start with *") {
		t.Errorf("unhelpful error: %s", resp)
	}
	do("PUT", path, m{"entries": entry(1, "1001 XML two.test")}, 400)
	do("POST", "/speed-dials", m{"name": "Again", "prefix": "*01", "entries": entry(2, "1001")}, 409) // *012 is taken

	fc := models.FeatureCode{TenantID: &g.TenantID, Code: "*0", CodeRegex: `^\*0(\d)$`, Name: "Speed Dial", Action: models.FCActionSpeedDial}
	if err := db.Create(&fc).Error; err != nil {
		t.Fatal(err)
	}
	db.Model(&fc).UpdateColumn("enabled", false)
	if resp := do("GET", "/speed-dials", nil, 200); !strings.Contains(resp, `"code_off":true`) || !strings.Contains(resp, `"name":"Main"`) {
		t.Errorf("list: %s", resp)
	}
}
