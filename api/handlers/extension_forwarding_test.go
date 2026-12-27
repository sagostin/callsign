package handlers

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"callsign/models"
)

// The admin Forwarding tab sends these fields; they used to be dropped.
func TestUpdateExtensionForwarding(t *testing.T) {
	db, app := newIVRFixture(t)
	h := &Handler{DB: db}
	app.Put("/extensions/:ext", h.UpdateExtension)
	var ext models.Extension
	db.Where("extension = ?", "1001").First(&ext)
	path := fmt.Sprintf("/extensions/%d", ext.ID)

	st, body := ivrRequest(t, app, "PUT", path, map[string]interface{}{
		"do_not_disturb": true, "forward_all_enabled": true, "forward_all_destination": " 5551234 ",
		"forward_no_answer_enabled": true, "forward_no_answer_destination": "1002",
	})
	if st != 200 {
		t.Fatalf("save: %d %s", st, body)
	}
	db.First(&ext, ext.ID)
	if !ext.DoNotDisturb || !ext.ForwardAllEnabled || ext.ForwardAllDestination != "5551234" ||
		!pick(ext.ForwardNoAnswerEnabled, false) || ext.ForwardNoAnswerDestination != "1002" {
		t.Fatalf("not stored: %+v", ext)
	}

	st, body = ivrRequest(t, app, "PUT", path, map[string]interface{}{"forward_busy_enabled": true})
	if st != 400 || !strings.Contains(body, "no number") {
		t.Fatalf("busy forward without a number: %d %s", st, body)
	}
}

// An extension's forward is its own number, off, or the tenant's default.
func TestExtensionForwardingInherits(t *testing.T) {
	db, app := newIVRFixture(t)
	if err := db.AutoMigrate(&models.SettingValue{}); err != nil {
		t.Fatal(err)
	}
	h := &Handler{DB: db}
	app.Put("/extensions/:ext", h.UpdateExtension)
	var ext models.Extension
	db.Where("extension = ?", "1001").First(&ext)
	if err := models.SetSettingValue(db, models.SettingScopeTenant, ext.TenantID, models.SettingsCallHandling,
		models.SetCHForwardBusy, models.SettingSet{Value: json.RawMessage(`"1002"`)}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		send interface{}
		code int
		want string
	}{{"555 1234", 200, "5551234"}, {"", 200, ""}, {nil, 200, "1002"}, {"nope!", 400, "1002"}} {
		st, body := ivrRequest(t, app, "PUT", fmt.Sprintf("/extensions/%d", ext.ID), map[string]interface{}{"forward_busy": c.send})
		var now models.Extension
		db.First(&now, ext.ID)
		if got := models.EffectiveForward(db, &now, models.RuleOnPhone); st != c.code || got != c.want {
			t.Errorf("%v: %d %s, forwards to %q, want %q", c.send, st, body, got, c.want)
		}
	}

	// The portals send what they were shown back: that isn't a choice.
	yes, no, same, other := true, false, "1002", "1003"
	db.First(&ext, ext.ID)
	setForward(db, &ext, models.RuleOnPhone, &yes, &same)
	if _, set := ext.OwnForward(models.RuleOnPhone); set {
		t.Error("repeating the default made it the extension's own")
	}
	setForward(db, &ext, models.RuleOnPhone, nil, &other)
	setForward(db, &ext, models.RuleOnPhone, &no, nil)
	if to, set := ext.OwnForward(models.RuleOnPhone); to != "" || !set {
		t.Errorf("off: %q %v", to, set)
	}
	setForward(db, &ext, models.RuleOnPhone, &yes, nil)
	if to, _ := ext.OwnForward(models.RuleOnPhone); to != "1003" {
		t.Errorf("back on: %q, want the number it had", to)
	}
}
