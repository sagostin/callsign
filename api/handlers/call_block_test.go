package handlers

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"callsign/models"
	"callsign/services/xmlcache"
)

func TestCallBlockRules(t *testing.T) {
	db, app := newIVRFixture(t)
	if err := db.AutoMigrate(&models.CallBlock{}); err != nil {
		t.Fatal(err)
	}
	h := &Handler{DB: db, XMLCache: xmlcache.New()}
	app.Get("/blocks", h.ListCallBlocks)
	app.Post("/blocks", h.CreateCallBlock)
	app.Post("/blocks/import", h.ImportCallBlocks)
	app.Put("/blocks/:id", h.UpdateCallBlock)
	app.Delete("/blocks/:id", h.DeleteCallBlock)
	type m = map[string]interface{}
	do := func(method, path string, body interface{}, want int) string {
		t.Helper()
		// Every change must reach the next call, not wait for the cache.
		h.XMLCache.Set("dialplan:public:x", "old", time.Hour)
		st, resp := ivrRequest(t, app, method, path, body)
		if st != want {
			t.Fatalf("%s %s: %d %s, want %d", method, path, st, resp, want)
		}
		if _, stale := h.XMLCache.Get("dialplan:public:x"); stale && method != "GET" && want < 300 {
			t.Errorf("%s %s left the old dialplan cached", method, path)
		}
		return resp
	}

	do("POST", "/blocks", m{"number": "(415) 555-0100", "notes": " Spam "}, 201)
	var b models.CallBlock
	db.First(&b)
	if b.Number != "+14155550100" || !b.Enabled || b.Direction != "inbound" || b.Notes != "Spam" {
		t.Fatalf("stored: %+v", b)
	}
	path := fmt.Sprintf("/blocks/%d", b.ID)
	do("POST", "/blocks", m{"number": "+1 415 555 0100"}, 409)
	if resp := do("POST", "/blocks", m{"number": "555*"}, 400); !strings.Contains(resp, "Start with +") {
		t.Errorf("unhelpful error: %s", resp)
	}

	// An edit that doesn't mention enabled leaves it on, and keeps the count.
	models.CountCallBlock(db, b.TenantID, b.Ref(), time.Now())
	do("PUT", path, m{"action": "busy"}, 200)
	db.First(&b, b.ID)
	if !b.Enabled || b.Action != "busy" || b.Number != "+14155550100" || b.Hits != 1 || b.LastHitAt == nil {
		t.Fatalf("after an edit: %+v", b)
	}
	do("PUT", path, m{"enabled": false}, 200)
	if len(models.CallBlocks(db, b.TenantID, models.BlockInbound)) != 0 {
		t.Error("a rule that's off still applies")
	}

	// A rule can start off.
	do("POST", "/blocks", m{"number": "+14155550111", "enabled": false}, 201)
	var off models.CallBlock
	db.Where("number = ?", "+14155550111").First(&off)
	if off.Enabled {
		t.Error("a rule made switched off is on")
	}

	resp := do("POST", "/blocks/import", m{"numbers": []string{"+1900*", "", "4155550100", "nonsense", "4155550122"}, "direction": "both"}, 200)
	if !strings.Contains(resp, `"added":2`) || strings.Count(resp, `"error"`) != 2 {
		t.Errorf("import: %s", resp)
	}

	theirs := models.CallBlock{TenantID: 99, Number: "+14155550133", Enabled: true}
	db.Create(&theirs)
	other := fmt.Sprintf("/blocks/%d", theirs.ID)
	do("PUT", other, m{"enabled": false}, 404)
	do("DELETE", other, nil, 404)
	if strings.Contains(do("GET", "/blocks", nil, 200), "4155550133") {
		t.Error("another tenant's rule is listed")
	}
	do("DELETE", path, nil, 200)
}
