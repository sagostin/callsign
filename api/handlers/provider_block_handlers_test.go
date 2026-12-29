package handlers

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"callsign/models"
)

func TestProviderBlockRules(t *testing.T) {
	db, app := newIVRFixture(t)
	if err := db.AutoMigrate(&models.CallBlock{}, &models.ProviderBlock{}); err != nil {
		t.Fatal(err)
	}
	h := &Handler{DB: db}
	app.Get("/mine", h.ListCallBlocks)
	app.Get("/blocks", h.ListProviderBlocks)
	app.Post("/blocks", h.SaveProviderBlock)
	app.Post("/blocks/import", h.ImportProviderBlocks)
	app.Put("/blocks/:id", h.SaveProviderBlock)
	app.Delete("/blocks/:id", h.DeleteProviderBlock)
	type m = map[string]interface{}
	do := func(method, path string, body interface{}, want int) string {
		t.Helper()
		st, resp := ivrRequest(t, app, method, path, body)
		if st != want {
			t.Fatalf("%s %s: %d %s, want %d", method, path, st, resp, want)
		}
		return resp
	}
	if resp := do("GET", "/mine", nil, 200); !strings.Contains(resp, `"provider_blocks":false`) {
		t.Error(resp)
	}
	do("POST", "/blocks", m{"number": "+1 (415) 555-0100", "notes": " Fraud "}, 201)
	var b models.ProviderBlock
	db.First(&b)
	if b.Number != "+14155550100" || !b.Enabled || b.Direction != "inbound" || b.Notes != "Fraud" {
		t.Fatalf("stored: %+v", b)
	}
	if resp := do("GET", "/mine", nil, 200); !strings.Contains(resp, `"provider_blocks":true`) || strings.Contains(resp, "Fraud") {
		t.Error("a tenant is told there is a list, and no more:", resp)
	}
	do("POST", "/blocks", m{"number": "+14155550100"}, 409)
	if resp := do("POST", "/blocks", m{"number": "4155550100"}, 400); !strings.Contains(resp, "country code") {
		t.Errorf("unhelpful error: %s", resp)
	}
	path := fmt.Sprintf("/blocks/%d", b.ID)
	rule := b.Rule()
	models.CountCallBlock(db, 1, rule.Ref(), time.Now())
	do("PUT", path, m{"action": "busy", "enabled": false}, 200)
	db.First(&b, b.ID)
	if b.Enabled || b.Action != "busy" || b.Number != "+14155550100" || b.Notes != "Fraud" || b.Hits != 1 || b.LastHitAt == nil {
		t.Fatalf("after an edit: %+v", b)
	}
	do("POST", "/blocks", m{"number": "+14155550111", "enabled": false}, 201)
	var off models.ProviderBlock
	db.Where("number = ?", "+14155550111").First(&off)
	if off.ID == 0 || off.Enabled {
		t.Errorf("made switched off: %+v", off)
	}
	resp := do("POST", "/blocks/import", m{"numbers": []string{"+1900*", "", "+14155550100", "4155550122", "+4420 7946 0000"}, "direction": "both"}, 200)
	if !strings.Contains(resp, `"added":2`) || strings.Count(resp, `"error"`) != 2 {
		t.Errorf("import: %s", resp)
	}
	do("PUT", "/blocks/999", m{"enabled": true}, 404)
	do("DELETE", "/blocks/1%20OR%201=1", nil, 404)
	do("DELETE", path, nil, 200)
	do("DELETE", path, nil, 404)
}
