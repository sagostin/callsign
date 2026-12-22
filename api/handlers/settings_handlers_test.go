package handlers

import (
	"encoding/json"
	"strings"
	"testing"

	"callsign/models"
)

func TestSettingsAPI(t *testing.T) {
	db := newTestDB(t, &models.TenantProfile{}, &models.Tenant{}, &models.Extension{},
		&models.VoicemailBox{}, &models.VoicemailMessage{}, &models.SettingValue{})
	plan := models.TenantProfile{Name: "Basic"}
	db.Create(&plan)
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", ProfileID: &plan.ID})
	db.Create(&models.Extension{TenantID: 1, Extension: "101"})

	h := &Handler{DB: db}
	app := tenantApp(1)
	app.Get("/tenant/settings/values", h.GetTenantSettingValues)
	app.Put("/tenant/settings/values/:module/:key", h.SetTenantSettingValue)
	app.Get("/tenant/settings/extension", h.GetExtensionInheritedSettings)
	app.Put("/profiles/:id/settings/:module/:key", h.SetProfileSetting)
	app.Post("/boxes", h.CreateVoicemailBox)
	app.Put("/boxes/:ext", h.UpdateVoicemailBox)

	find := func(raw []byte, id string) map[string]interface{} {
		var out struct {
			Data []map[string]interface{} `json:"data"`
		}
		json.Unmarshal(raw, &out)
		for _, s := range out.Data {
			if s["module"].(string)+"."+s["key"].(string) == id {
				return s
			}
		}
		t.Fatalf("%s missing from %s", id, raw)
		return nil
	}

	if st, raw := doJSON(t, app, "PUT", "/tenant/settings/values/voicemail/max_messages", `{"value": 80}`); st != 200 {
		t.Fatalf("tenant set: %d %s", st, raw)
	} else if s := find(raw, "voicemail.max_messages"); s["value"] != 80.0 || s["source"] != "tenant" {
		t.Fatalf("tenant value = %v", s)
	}
	if st, raw := doJSON(t, app, "PUT", "/tenant/settings/values/voicemail/max_messages", `{"value": 0}`); st != 400 ||
		!strings.Contains(string(raw), "at least 1") {
		t.Fatalf("below minimum: %d %s", st, raw)
	}
	if st, _ := doJSON(t, app, "PUT", "/tenant/settings/values/voicemail/max_messages", `{"value": 5, "locked": true}`); st != 400 {
		t.Fatalf("tenant lock: %d, want 400", st)
	}

	// Mailbox values: checked, null inherits.
	if st, raw := doJSON(t, app, "POST", "/boxes", `{"extension":"101","pin":"1234","max_message_secs":5}`); st != 400 {
		t.Fatalf("mailbox below minimum: %d %s", st, raw)
	}
	if st, raw := doJSON(t, app, "POST", "/boxes", `{"extension":"101","pin":"12"}`); st != 400 {
		t.Fatalf("short PIN: %d %s", st, raw)
	}
	if st, raw := doJSON(t, app, "POST", "/boxes", `{"extension":"101","pin":"1234","max_messages":10}`); st != 201 {
		t.Fatalf("mailbox create: %d %s", st, raw)
	}
	_, raw := doJSON(t, app, "GET", "/tenant/settings/extension?extension=101", "")
	if s := find(raw, "voicemail.max_messages"); s["value"] != 10.0 || s["source"] != "extension" || s["inherited"] != 80.0 {
		t.Fatalf("extension view = %v", s)
	}
	// An update that doesn't name the field keeps it; null clears it.
	if st, raw := doJSON(t, app, "PUT", "/boxes/101", `{"email":"a@t.test"}`); st != 200 {
		t.Fatalf("update: %d %s", st, raw)
	}
	var box models.VoicemailBox
	db.Where("extension = ?", "101").First(&box)
	if box.MaxMessages == nil || *box.MaxMessages != 10 {
		t.Fatalf("unnamed field changed: %v", box.MaxMessages)
	}
	if st, raw := doJSON(t, app, "PUT", "/boxes/101", `{"max_messages":null}`); st != 200 {
		t.Fatalf("clear: %d %s", st, raw)
	}
	db.Where("extension = ?", "101").First(&box)
	if box.MaxMessages != nil {
		t.Fatalf("null didn't clear: %v", *box.MaxMessages)
	}

	// The plan locks the value: tenant and mailbox writes are refused.
	if st, raw := doJSON(t, app, "PUT", "/profiles/1/settings/voicemail/max_messages", `{"value": 20, "locked": true}`); st != 200 {
		t.Fatalf("plan lock: %d %s", st, raw)
	}
	if st, raw := doJSON(t, app, "PUT", "/tenant/settings/values/voicemail/max_messages", `{"value": 90}`); st != 403 ||
		!strings.Contains(string(raw), "setting_locked") {
		t.Fatalf("tenant write under lock: %d %s", st, raw)
	}
	if st, raw := doJSON(t, app, "PUT", "/boxes/101", `{"max_messages":30}`); st != 403 {
		t.Fatalf("mailbox write under lock: %d %s", st, raw)
	}
	_, raw = doJSON(t, app, "GET", "/tenant/settings/values", "")
	if s := find(raw, "voicemail.max_messages"); s["value"] != 20.0 || s["locked_by"] != "profile" || s["source_name"] != "Basic" {
		t.Fatalf("locked view = %v", s)
	}
}
