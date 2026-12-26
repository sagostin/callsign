package handlers

import (
	"encoding/json"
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
	})
	if err := h.DB.AutoMigrate(&models.ClientRegistration{}, &models.ModuleState{}, &models.TenantProfile{},
		&models.RingGroup{}, &models.Queue{}); err != nil {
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
	code, out = call(t, app, "GET", "/api/extension/portal/directory", out["token"].(string), "")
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
}
