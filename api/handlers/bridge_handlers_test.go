package handlers

import (
	"fmt"
	"strings"
	"testing"

	"callsign/models"
)

func TestBridges(t *testing.T) {
	db, app := newIVRFixture(t)
	h := &Handler{DB: db}
	app.Get("/bridges", h.ListBridges)
	app.Post("/bridges", h.CreateBridge)
	app.Put("/bridges/:id", h.UpdateBridge)
	app.Delete("/bridges/:id", h.DeleteBridge)
	type m = map[string]interface{}
	do := func(method, path string, body interface{}, want int) string {
		t.Helper()
		st, resp := ivrRequest(t, app, method, path, body)
		if st != want {
			t.Fatalf("%s %s: %d %s, want %d", method, path, st, resp, want)
		}
		return resp
	}

	do("POST", "/bridges", m{"name": "Door", "extension": "650", "address": "door@sip.example.com", "enabled": false}, 201)
	var b models.Bridge
	db.First(&b)
	if b.Enabled || b.TenantID == nil || *b.TenantID != 1 || b.RingSeconds != 30 {
		t.Fatalf("stored: %+v", b)
	}
	path := fmt.Sprintf("/bridges/%d", b.ID)
	do("PUT", path, m{"enabled": true}, 200)
	db.First(&b, b.ID)
	if !b.Enabled || b.Address != "door@sip.example.com" {
		t.Fatalf("after turning on: %+v", b)
	}
	do("POST", "/bridges", m{"name": "Taken", "extension": "1001", "address": "a@b.com"}, 409)
	if resp := do("PUT", path, m{"address": "nonsense"}, 400); !strings.Contains(resp, "SIP address") {
		t.Errorf("unhelpful error: %s", resp)
	}

	other := uint(2)
	theirs := models.Bridge{TenantID: &other, Name: "Theirs", Extension: "651", Address: "a@b.com", Enabled: true}
	db.Create(&theirs)
	do("PUT", fmt.Sprintf("/bridges/%d", theirs.ID), m{"name": "x"}, 404)
	do("DELETE", fmt.Sprintf("/bridges/%d", theirs.ID), nil, 404)
	if strings.Contains(do("GET", "/bridges", nil, 200), "Theirs") {
		t.Error("another tenant's bridge is listed")
	}

	// The page used to delete extensions.
	do("DELETE", path, nil, 200)
	var n int64
	if db.Model(&models.Extension{}).Where("tenant_id = 1").Count(&n); n != 1 {
		t.Errorf("deleting a bridge left %d extensions, want 1", n)
	}
}
