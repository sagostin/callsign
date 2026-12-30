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
	if ext.TollAllow != "local,domestic,emergency" || !ext.RecordsReceived() || !ext.RecordsMade() || !ext.PortalDisabled {
		t.Fatalf("not stored: toll=%q rec=%v/%v portal_disabled=%v", ext.TollAllow, ext.RecordsReceived(), ext.RecordsMade(), ext.PortalDisabled)
	}
	if st, body = ivrRequest(t, app, "PUT", path, map[string]interface{}{"toll_allow": "local;rm -rf"}); st != 400 {
		t.Fatalf("bad call classes accepted: %d %s", st, body)
	}

	// Profiles: another tenant's is refused; null removes it.
	theirs := models.ExtensionProfile{TenantID: 2, Name: "Theirs"}
	class := models.ClassOfService{TenantID: 1, Key: "national", Name: "National", TollAllow: models.TollNoInternational}
	db.Create(&class)
	mine := models.ExtensionProfile{TenantID: 1, Name: "Lobby", Permissions: models.ExtensionPermissions{Portal: true}, ClassOfServiceID: &class.ID, Tags: []string{"lobby"}}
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
	if ext.ProfileID != nil || ext.ClassOfServiceID == nil || *ext.ClassOfServiceID != class.ID || strings.Join(ext.Tags, ",") != "lobby" || ext.PortalDisabled {
		t.Fatalf("after profile delete: profile=%v class=%v tags=%v portal_disabled=%v", ext.ProfileID, ext.ClassOfServiceID, ext.Tags, ext.PortalDisabled)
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
	if second.TollAllow != "none" || !second.RecordsReceived() || !second.PortalDisabled {
		t.Fatalf("permissions lost: toll=%q rec=%v portal_disabled=%v", second.TollAllow, second.RecordsReceived(), second.PortalDisabled)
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

// auto_record is the extension's own recording choice; null goes back to the
// tenant's. The two flags still work, and saving them unchanged pins nothing.
func TestExtensionAutoRecord(t *testing.T) {
	db, app := newIVRFixture(t)
	if err := db.AutoMigrate(&models.ExtensionProfile{}, &models.SettingValue{}, &models.TenantProfile{}); err != nil {
		t.Fatal(err)
	}
	h := &Handler{DB: db}
	app.Put("/extensions/:ext", h.UpdateExtension)
	if err := models.SetSettingValue(db, models.SettingScopeTenant, 1, models.ModuleRecording, models.SetRCAutomatic,
		models.SettingSet{Value: []byte(`"all"`)}); err != nil {
		t.Fatal(err)
	}
	var ext models.Extension
	db.Where("extension = ?", "1001").First(&ext)
	path := fmt.Sprintf("/extensions/%d", ext.ID)
	put := func(want int, body map[string]interface{}) models.Extension {
		t.Helper()
		if st, raw := ivrRequest(t, app, "PUT", path, body); st != want {
			t.Fatalf("%v: %d %s", body, st, raw)
		}
		var e models.Extension
		db.First(&e, ext.ID)
		return e
	}
	if e := put(200, map[string]interface{}{"record_inbound": true, "record_outbound": true}); e.RecordInbound != nil {
		t.Fatal("saving the inherited flags unchanged pinned them")
	}
	if e := put(200, map[string]interface{}{"record_inbound": false}); e.RecordsReceived() || !e.RecordsMade() {
		t.Fatalf("one flag: %v/%v", e.RecordInbound, e.RecordOutbound)
	}
	if e := put(200, map[string]interface{}{"auto_record": "inbound"}); !e.RecordsReceived() || e.RecordsMade() {
		t.Fatalf("auto_record: %v/%v", e.RecordInbound, e.RecordOutbound)
	}
	put(400, map[string]interface{}{"auto_record": "sometimes"})
	if e := put(200, map[string]interface{}{"auto_record": nil}); e.RecordInbound != nil || e.RecordOutbound != nil {
		t.Fatal("null should inherit")
	}
	on := true
	p := models.ExtensionProfile{TenantID: 1, Name: "Recorded", Permissions: models.ExtensionPermissions{Recording: &on}}
	db.Create(&p)
	put(200, map[string]interface{}{"profile_id": p.ID})
	put(403, map[string]interface{}{"record_inbound": false})
}
