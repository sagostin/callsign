package middleware

import "testing"

func TestParseResourceFromPath(t *testing.T) {
	for _, c := range []struct{ path, res, id string }{
		{"/api/holidays/3", "holidays", "3"},
		{"/api/voicemail/boxes/1001", "voicemail/boxes", "1001"},
		{"/api/devices/1/reprovision", "devices", "1"},
		{"/api/ring-groups", "ring-groups", ""},
		{"/api/tenant/provisioning-secret", "tenant/provisioning-secret", ""},
		{"/api/v1/extensions/12", "extensions", "12"},
		{"/api/numbers/+15551234567", "numbers", "+15551234567"},
		{"/api/ivr/menus/f006dbcd-197e-4795-b1ca-80df5b830f1a", "ivr/menus", "f006dbcd-197e-4795-b1ca-80df5b830f1a"},
	} {
		r, id := parseResourceFromPath(c.path)
		if r != c.res || id != c.id {
			t.Errorf("%s: got %q %q, want %q %q", c.path, r, id, c.res, c.id)
		}
	}
}

func TestRedactSecrets(t *testing.T) {
	in := map[string]interface{}{
		"name": "Front desk", "password": "hunter2", "voicemail_pin": "1234", "pin": "9999",
		"settings": map[string]interface{}{"smtp_password": "x", "smtp_host": "mail"},
		"lines":    []interface{}{map[string]interface{}{"auth_user": "1001", "password": "p"}},
		"api_key":  "k", "spinner": "ok", "empty_password": "", "passphrase": "export file key",
	}
	out := redactSecrets(in).(map[string]interface{})
	for _, k := range []string{"password", "voicemail_pin", "pin", "api_key", "passphrase"} {
		if out[k] != "[redacted]" {
			t.Errorf("%s not redacted: %v", k, out[k])
		}
	}
	if out["name"] != "Front desk" || out["spinner"] != "ok" || out["empty_password"] != "" {
		t.Errorf("non-secret fields changed: %v", out)
	}
	if s := out["settings"].(map[string]interface{}); s["smtp_password"] != "[redacted]" || s["smtp_host"] != "mail" {
		t.Errorf("nested: %v", s)
	}
	if l := out["lines"].([]interface{})[0].(map[string]interface{}); l["password"] != "[redacted]" || l["auth_user"] != "1001" {
		t.Errorf("array: %v", l)
	}
}
