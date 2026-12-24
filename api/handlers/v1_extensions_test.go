package handlers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// The public API's extensions: a key limited to tags sees and acts on only
// those extensions; rename changes the names only; reset needs every scope
// its options touch and does them all, raising one event.
func TestV1ExtensionsAndReset(t *testing.T) {
	db := newTestDB(t, &models.TenantProfile{}, &models.Tenant{}, &models.ModuleState{}, &models.Extension{}, &models.VoicemailBox{},
		&models.VoicemailMessage{}, &models.ClassOfService{}, &models.WakeupCall{}, &models.GreetingScript{}, &models.SettingValue{},
		&models.APIKey{}, &models.APIIdempotency{}, &models.Connector{}, &models.EventSubscription{}, &models.EventOutbox{}, &models.EventDelivery{},
		&models.CallRequest{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	db.Create(&models.Extension{TenantID: 1, Extension: "2104", Enabled: true, Tags: []string{"room"}, DoNotDisturb: true,
		ForwardAllEnabled: true, ForwardAllDestination: "5551234", DirectoryFirstName: "Smith", EffectiveCallerIDName: "Smith", VoicemailEnabled: true})
	db.Create(&models.Extension{TenantID: 1, Extension: "100", Enabled: true, Tags: []string{"staff"}})
	dir := t.TempDir()
	greeting := filepath.Join(dir, "greeting.wav")
	msgFile := filepath.Join(dir, "msg.wav")
	os.WriteFile(greeting, []byte("x"), 0o600)
	os.WriteFile(msgFile, []byte("x"), 0o600)
	box := models.VoicemailBox{TenantID: 1, Extension: "2104", Password: "1357", GreetingPath: greeting, Enabled: true}
	db.Create(&box)
	db.Create(&models.VoicemailMessage{BoxID: box.ID, TenantID: 1, FilePath: msgFile, IsNew: true})
	db.Create(&models.WakeupCall{TenantID: 1, Extension: "2104", Time: "07:00", Status: models.WakeupPending})
	local := models.ClassOfService{TenantID: 1, Key: "local", Name: "Local", TollAllow: "local,domestic"}
	db.Create(&local)
	conn := models.Connector{TenantID: 1, Name: "PMS", URL: "https://pms.example.com", Enabled: true}
	db.Create(&conn)
	db.Create(&models.EventSubscription{TenantID: 1, ConnectorID: conn.ID, Events: []string{"extension.*"}, Enabled: true})

	h := &Handler{DB: db}
	admin := tenantApp(1)
	admin.Post("/keys", h.CreateAPIKey)
	mk := func(body string) string {
		st, raw := doJSON(t, admin, "POST", "/keys", body)
		var out struct{ Token string }
		json.Unmarshal(raw, &out)
		if st != 201 {
			t.Fatalf("key: %d %s", st, raw)
		}
		return out.Token
	}
	rooms := mk(`{"name":"PMS","scopes":["extensions:read","extensions:rename","extensions:state","voicemail:manage","schedules:write"],"constraints":{"extensions":{"tags":["Room"]}}}`)
	stateOnly := mk(`{"name":"State","scopes":["extensions:state"]}`)

	v1 := fiber.New()
	v1.Use(middleware.RequireAPIKey(db, middleware.NewRateLimiter(1000, 1000)), middleware.Idempotent(db))
	v1.Get("/extensions", middleware.RequireScope("extensions:read"), h.V1ListExtensions)
	v1.Get("/extensions/:ext", middleware.RequireScope("extensions:read"), h.V1GetExtension)
	v1.Patch("/extensions/:ext", middleware.RequireScope("extensions:rename"), h.V1RenameExtension)
	v1.Post("/extensions/:ext/reset", h.V1ResetExtension)
	v1.Put("/voicemail/:mailbox/pin", middleware.RequireScope("voicemail:manage"), h.V1SetMailboxPIN)
	v1.Get("/voicemail/:mailbox", middleware.RequireScope("voicemail:manage"), h.V1GetMailbox)

	if st, raw, _ := keyRequest(t, v1, "GET", "/extensions", rooms, ""); st != 200 || !strings.Contains(string(raw), `"2104"`) || strings.Contains(string(raw), `"100"`) {
		t.Fatalf("list: %d %s", st, raw)
	}
	if st, raw, _ := keyRequest(t, v1, "GET", "/extensions/100", rooms, ""); st != 403 || problemCode(raw) != "out_of_scope" {
		t.Fatalf("untagged extension: %d %s", st, raw)
	}
	if st, raw, _ := keyRequest(t, v1, "PATCH", "/extensions/100", rooms, `{"display_name":"x"}`); st != 403 {
		t.Fatalf("rename untagged: %d %s", st, raw)
	}
	if st, raw, _ := keyRequest(t, v1, "PATCH", "/extensions/2104", rooms, `{"display_name":"Jones, Ann","caller_id_name":"Room 2104"}`); st != 200 {
		t.Fatalf("rename: %d %s", st, raw)
	}
	var e models.Extension
	db.Where("extension = ?", "2104").First(&e)
	if e.DirectoryFirstName != "Jones, Ann" || e.EffectiveCallerIDName != "Room 2104" {
		t.Fatalf("renamed: %+v", e)
	}
	if st, raw, _ := keyRequest(t, v1, "PATCH", "/extensions/2104", rooms, `{"display_name":"<script>"}`); st != 400 {
		t.Fatalf("bad name: %d %s", st, raw)
	}

	// Reset: each option needs its scope.
	if st, raw, _ := keyRequest(t, v1, "POST", "/extensions/2104/reset", stateOnly, `{"clear_dnd":true,"clear_voicemail":true}`); st != 403 ||
		problemCode(raw) != "insufficient_scope" || !strings.Contains(string(raw), "voicemail:manage") {
		t.Fatalf("missing scope: %d %s", st, raw)
	}
	if st, raw, _ := keyRequest(t, v1, "POST", "/extensions/2104/reset", rooms, `{}`); st != 400 {
		t.Fatalf("nothing to do: %d %s", st, raw)
	}
	if st, raw, _ := keyRequest(t, v1, "POST", "/extensions/2104/reset", rooms, `{"class_of_service":"nope","clear_dnd":true}`); st != 400 {
		t.Fatalf("unknown class: %d %s", st, raw)
	}
	db.Where("extension = ?", "2104").First(&e)
	if !e.DoNotDisturb {
		t.Fatal("a refused reset changed something")
	}
	body := `{"clear_voicemail":true,"reset_greeting":true,"pin":{"generate":true},"clear_forward":true,"clear_dnd":true,
		"cancel_scheduled_calls":true,"display_name":"Room 2104","class_of_service":"local"}`
	st, raw, _ := keyRequest(t, v1, "POST", "/extensions/2104/reset", rooms, body)
	if st != 200 {
		t.Fatalf("reset: %d %s", st, raw)
	}
	var out struct {
		Changed  []string `json:"changed"`
		PIN      string   `json:"pin"`
		Deleted  int      `json:"messages_deleted"`
		Canceled int      `json:"scheduled_calls_cancelled"`
	}
	json.Unmarshal(raw, &out)
	want := "pin,voicemail,greeting,display_name,do_not_disturb,forwarding,class_of_service,scheduled_calls"
	if strings.Join(out.Changed, ",") != want || len(out.PIN) < 6 || out.Deleted != 1 || out.Canceled != 1 {
		t.Fatalf("reset result: %s", raw)
	}
	db.Where("extension = ?", "2104").First(&e)
	db.First(&box, box.ID)
	var msgs, waiting int64
	db.Model(&models.VoicemailMessage{}).Where("box_id = ?", box.ID).Count(&msgs)
	db.Model(&models.WakeupCall{}).Where("status = ?", models.WakeupPending).Count(&waiting)
	if e.DoNotDisturb || e.ForwardAllEnabled || e.ForwardAllDestination != "" || e.ClassOfServiceID == nil || *e.ClassOfServiceID != local.ID ||
		box.Password != out.PIN || e.VoicemailPassword != out.PIN || box.GreetingPath != "" || msgs != 0 || waiting != 0 {
		t.Fatalf("after reset: ext %+v box %+v msgs %d waiting %d", e, box, msgs, waiting)
	}
	if _, err := os.Stat(greeting); !os.IsNotExist(err) {
		t.Fatal("the greeting recording should be deleted")
	}
	var ev models.EventOutbox
	if db.Where("type = ?", "extension.reset").First(&ev).Error != nil || strings.Contains(ev.Envelope, out.PIN) || !strings.Contains(ev.Envelope, `"class_of_service":"local"`) {
		t.Fatalf("event: %s", ev.Envelope)
	}

	// The PIN endpoint: a weak or short PIN is refused; clear leaves none.
	for _, b := range []string{`{"pin":"1111"}`, `{"pin":"123456"}`, `{"pin":"12a4"}`, `{"generate":true,"clear":true}`} {
		if st, raw, _ := keyRequest(t, v1, "PUT", "/voicemail/2104/pin", rooms, b); st != 400 {
			t.Errorf("%s: %d %s", b, st, raw)
		}
	}
	if st, raw, _ := keyRequest(t, v1, "PUT", "/voicemail/2104/pin", rooms, `{"clear":true}`); st != 200 || !strings.Contains(string(raw), `"pin_set":false`) {
		t.Fatalf("clear: %d %s", st, raw)
	}
	if st, raw, _ := keyRequest(t, v1, "GET", "/voicemail/2104", rooms, ""); st != 200 || !strings.Contains(string(raw), `"new_messages":0`) {
		t.Fatalf("status: %d %s", st, raw)
	}
}

func TestWeakPIN(t *testing.T) {
	for p, weak := range map[string]bool{"1111": true, "123456": true, "654321": true, "135790": false, "1": false, "4821": false} {
		if weakPIN(p) != weak {
			t.Errorf("%s: %v", p, !weak)
		}
	}
}
