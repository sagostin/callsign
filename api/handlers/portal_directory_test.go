package handlers

import (
	"encoding/json"
	"strings"
	"testing"

	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// The portal's company directory gives names and numbers only, leaves out
// the caller and anyone hidden from the directory, and skips disabled
// ring groups.
func TestPortalDirectory(t *testing.T) {
	app, h := signInAppWith(t, func(h *Handler, api fiber.Router) {
		api.Post("/auth/extension/login", h.ExtensionLogin)
	}, func(h *Handler, p fiber.Router) {
		p.Get("/extension/portal/directory", h.GetExtensionDirectory)
		p.Get("/extension/portal/directory/status", h.GetDirectoryStatus)
		p.Get("/extension/portal/status", h.GetPortalStatus)
		p.Put("/extension/portal/status", h.SetPortalStatus)
		p.Put("/extension/portal/status/saved", h.SavePortalStatuses)
	})
	if err := h.DB.AutoMigrate(&models.ClientRegistration{}, &models.ModuleState{}, &models.TenantProfile{},
		&models.RingGroup{}, &models.Queue{}, &models.Device{}, &models.DeviceLine{}); err != nil {
		t.Fatal(err)
	}
	for _, e := range []models.Extension{
		{TenantID: 1, Extension: "1001", Enabled: true, DirectoryVisible: true},
		{TenantID: 1, Extension: "1002", Enabled: true, DirectoryVisible: true, EffectiveCallerIDName: "Reception", VoicemailPassword: "SECRET"},
		{TenantID: 1, Extension: "1003", Enabled: true, DirectoryVisible: true, DirectoryFirstName: "Dr", DirectoryLastName: "Lee"},
		{TenantID: 1, Extension: "1004", Enabled: true, EffectiveCallerIDName: "Hidden"},
		{TenantID: 2, Extension: "1005", Enabled: true, DirectoryVisible: true, EffectiveCallerIDName: "Other company"},
	} {
		e := e
		hidden := !e.DirectoryVisible
		e.SetWebPassword("portal pass")
		if err := h.DB.Create(&e).Error; err != nil {
			t.Fatal(err)
		}
		if hidden { // gorm's default:true fills a false bool on create
			h.DB.Model(&e).Update("directory_visible", false)
		}
	}
	h.DB.Create(&models.RingGroup{TenantID: 1, Name: "Front desk", Extension: "600", Enabled: true})
	off := models.RingGroup{TenantID: 1, Name: "Old group", Extension: "601", Enabled: true}
	h.DB.Create(&off)
	h.DB.Model(&off).Update("enabled", false)

	code, out := call(t, app, "POST", "/api/auth/extension/login", "", `{"extension":"1001@acme.test","password":"portal pass"}`)
	if code != 200 {
		t.Fatalf("sign in: %d %v", code, out)
	}
	signedIn := out["token"].(string)
	code, out = call(t, app, "GET", "/api/extension/portal/directory", signedIn, "")
	if code != 200 {
		t.Fatalf("directory: %d %v", code, out)
	}
	raw, _ := json.Marshal(out["data"])
	var got struct {
		Extensions []map[string]string `json:"extensions"`
		Resources  []map[string]string `json:"resources"`
	}
	json.Unmarshal(raw, &got)
	want := []map[string]string{{"name": "Reception", "extension": "1002"}, {"name": "Dr Lee", "extension": "1003"}}
	if len(got.Extensions) != len(want) {
		t.Fatalf("extensions: %s", raw)
	}
	for i, w := range want {
		if len(got.Extensions[i]) != 2 || got.Extensions[i]["name"] != w["name"] || got.Extensions[i]["extension"] != w["extension"] {
			t.Fatalf("extension %d: %s", i, raw)
		}
	}
	if len(got.Resources) != 1 || got.Resources[0]["name"] != "Front desk" || got.Resources[0]["type"] != "Ring Group" {
		t.Fatalf("resources: %s", raw)
	}

	// Statuses: one's own, and those of the people in the directory.
	h.DB.Model(&models.Extension{}).Where("extension = ?", "1002").Updates(map[string]any{"user_status": "away", "status_note": "Lunch"})
	h.DB.Model(&models.Extension{}).Where("extension IN ?", []string{"1004", "1005"}).Updates(map[string]any{"user_status": "away", "status_note": "SECRET"})
	do := func(method, path, body string, want int) string {
		t.Helper()
		st, b := call(t, app, method, "/api/extension/portal"+path, signedIn, body)
		raw, _ := json.Marshal(b["data"])
		if st != want {
			t.Errorf("%s %s %s: %d %v", method, path, body, st, b)
		}
		return string(raw)
	}
	if got := do("GET", "/directory/status", "", 200); got != `{"1002":{"note":"Lunch","presence":"away"}}` {
		t.Errorf("colleagues: %s", got)
	}
	if got := do("PUT", "/status", `{"state":"dnd","note":"In surgery"}`, 200); got != `{"note":"In surgery","saved":[],"state":"dnd","until":null}` {
		t.Errorf("own: %s", got)
	}
	do("PUT", "/status/saved", `{"saved":[{"state":"dnd","note":"In surgery"}]}`, 200)
	do("PUT", "/status/saved", `{"saved":[{"state":"dnd","note":""}]}`, 400)
	do("PUT", "/status", `{"state":"asleep"}`, 400)
	do("PUT", "/status", `{"state":"busy","note":"Quarter end","after":"1h"}`, 200)
	if got := do("PUT", "/status", `{"state":"busy","note":"Month end","after":"keep"}`, 200); strings.Contains(got, `"until":null`) {
		t.Errorf("the end was lost: %s", got)
	}
	do("PUT", "/status", `{"state":"dnd","note":"In surgery"}`, 200)
	do("PUT", "/status", `{"state":"away","after":"never"}`, 400)
	if got := do("GET", "/status", "", 200); got != `{"note":"In surgery","saved":[{"note":"In surgery","state":"dnd"}],"state":"dnd","until":null}` {
		t.Errorf("own, again: %s", got)
	}
	var me models.Extension
	h.DB.Where("extension = ?", "1001").First(&me)
	if !me.DoNotDisturb || me.WebPassword == "" {
		t.Error("do not disturb isn't on, or something else was lost")
	}
}
