package handlers

import (
	"fmt"
	"strings"
	"testing"

	"callsign/models"
)

// The extension page's permission boxes used to be dropped on save, and a
// profile could never be removed.
func TestUpdateExtensionPermissions(t *testing.T) {
	db, app := newIVRFixture(t)
	if err := db.AutoMigrate(&models.ExtensionProfile{}); err != nil {
		t.Fatal(err)
	}
	h := &Handler{DB: db}
	app.Put("/extensions/:ext", h.UpdateExtension)
	app.Delete("/profiles/:id", h.DeleteExtensionProfile)
	var ext models.Extension
	db.Where("extension = ?", "1001").First(&ext)
	path := fmt.Sprintf("/extensions/%d", ext.ID)

	st, body := ivrRequest(t, app, "PUT", path, map[string]interface{}{
		"toll_allow": "local, domestic,emergency", "record_inbound": true, "record_outbound": true, "portal_disabled": true,
	})
	if st != 200 {
		t.Fatalf("save: %d %s", st, body)
	}
	db.First(&ext, ext.ID)
	if ext.TollAllow != "local,domestic,emergency" || !ext.RecordInbound || !ext.RecordOutbound || !ext.PortalDisabled {
		t.Fatalf("not stored: toll=%q rec=%v/%v portal_disabled=%v", ext.TollAllow, ext.RecordInbound, ext.RecordOutbound, ext.PortalDisabled)
	}
	if st, body = ivrRequest(t, app, "PUT", path, map[string]interface{}{"toll_allow": "local;rm -rf"}); st != 400 {
		t.Fatalf("bad call classes accepted: %d %s", st, body)
	}

	// Profiles: another tenant's is refused; null removes it.
	theirs := models.ExtensionProfile{TenantID: 2, Name: "Theirs"}
	mine := models.ExtensionProfile{TenantID: 1, Name: "Lobby", Permissions: models.ExtensionPermissions{Outbound: true, Portal: true}}
	db.Create(&theirs)
	db.Create(&mine)
	if st, body = ivrRequest(t, app, "PUT", path, map[string]interface{}{"profile_id": theirs.ID}); st != 400 {
		t.Fatalf("other tenant's profile: %d %s", st, body)
	}
	if st, body = ivrRequest(t, app, "PUT", path, map[string]interface{}{"profile_id": mine.ID}); st != 200 {
		t.Fatalf("set profile: %d %s", st, body)
	}
	if st, body = ivrRequest(t, app, "PUT", path, map[string]interface{}{"enabled": true}); st != 200 {
		t.Fatalf("save without profile key: %d %s", st, body)
	}
	db.First(&ext, ext.ID)
	if ext.ProfileID == nil || *ext.ProfileID != mine.ID {
		t.Fatalf("a save without profile_id must keep the profile: %v", ext.ProfileID)
	}
	if st, body = ivrRequest(t, app, "PUT", path, map[string]interface{}{"profile_id": nil}); st != 200 {
		t.Fatalf("remove profile: %d %s", st, body)
	}
	db.First(&ext, ext.ID)
	if ext.ProfileID != nil {
		t.Fatalf("profile_id null must remove the profile: %v", *ext.ProfileID)
	}

	// Deleting a profile keeps its restrictions on its extensions.
	db.Model(&ext).Updates(map[string]interface{}{"profile_id": mine.ID, "toll_allow": "", "portal_disabled": false})
	if st, body = ivrRequest(t, app, "DELETE", fmt.Sprintf("/profiles/%d", mine.ID), nil); st != 200 {
		t.Fatalf("delete profile: %d %s", st, body)
	}
	db.First(&ext, ext.ID)
	if ext.ProfileID != nil || ext.TollAllow != models.TollNoInternational || ext.PortalDisabled {
		t.Fatalf("after profile delete: profile=%v toll=%q portal_disabled=%v", ext.ProfileID, ext.TollAllow, ext.PortalDisabled)
	}
}

// The extension page sends its own field names on create; name, email,
// profile and permissions used to be lost.
func TestCreateExtensionKeepsPageFields(t *testing.T) {
	db, app := newIVRFixture(t)
	if err := db.AutoMigrate(&models.ExtensionProfile{}); err != nil {
		t.Fatal(err)
	}
	h := &Handler{DB: db}
	app.Post("/extensions", h.CreateExtension)
	p := models.ExtensionProfile{TenantID: 1, Name: "Staff"}
	db.Create(&p)

	st, body := ivrRequest(t, app, "POST", "/extensions", map[string]interface{}{
		"extension": "1010", "effective_caller_id_name": "Ada Lovelace", "directory_first_name": "Ada",
		"directory_last_name": "Lovelace", "voicemail_mail_to": "ada@example.test", "profile_id": p.ID,
		"voicemail_enabled": false,
	})
	if st != 201 && st != 200 {
		t.Fatalf("create: %d %s", st, body)
	}
	var ext models.Extension
	db.Where("extension = ?", "1010").First(&ext)
	if ext.EffectiveCallerIDName != "Ada Lovelace" || ext.DirectoryLastName != "Lovelace" ||
		ext.VoicemailMailTo != "ada@example.test" || ext.ProfileID == nil || ext.VoicemailEnabled {
		t.Fatalf("lost fields: %+v", ext)
	}

	st, body = ivrRequest(t, app, "POST", "/extensions", map[string]interface{}{
		"extension": "1011", "toll_allow": "none", "record_inbound": true, "portal_disabled": true,
	})
	if st != 201 && st != 200 {
		t.Fatalf("create: %d %s", st, body)
	}
	var second models.Extension
	db.Where("extension = ?", "1011").First(&second)
	if second.TollAllow != "none" || !second.RecordInbound || !second.PortalDisabled {
		t.Fatalf("permissions lost: toll=%q rec=%v portal_disabled=%v", second.TollAllow, second.RecordInbound, second.PortalDisabled)
	}
	if !strings.Contains(body, "1011") {
		t.Fatalf("response: %s", body)
	}
}

func TestUpdateExtensionCallerID(t *testing.T) {
	db, app := newIVRFixture(t)
	h := &Handler{DB: db}
	app.Put("/extensions/:ext", h.UpdateExtension)
	var ext models.Extension
	db.Where("extension = ?", "1001").First(&ext)
	path := fmt.Sprintf("/extensions/%d", ext.ID)
	st, body := ivrRequest(t, app, "PUT", path, map[string]interface{}{
		"outbound_caller_id_name": "Sales", "outbound_caller_id_number": " +14155550111 ", "emergency_caller_id_number": "+14155550123",
	})
	if st != 200 {
		t.Fatalf("save: %d %s", st, body)
	}
	db.First(&ext, ext.ID)
	if ext.OutboundCallerIDNumber != "+14155550111" || ext.EmergencyCallerIDNumber != "+14155550123" || ext.OutboundCallerIDName != "Sales" {
		t.Fatalf("not stored: %+v", ext)
	}
	if st, body = ivrRequest(t, app, "PUT", path, map[string]interface{}{"outbound_caller_id_number": "415-555"}); st != 400 {
		t.Fatalf("bad number accepted: %d %s", st, body)
	}
}
