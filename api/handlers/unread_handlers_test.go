package handlers

import (
	"encoding/json"
	"testing"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// The menu's badges: each person's own unread texts and voicemails.
func TestGetUnread(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.TenantProfile{}, &models.ModuleState{}, &models.Extension{}, &models.User{}, &models.Destination{},
		&models.SMSNumberAssignment{}, &models.ChatThread{}, &models.ChatMessage{}, &models.ChatThreadRead{}, &models.VoicemailBox{}, &models.VoicemailMessage{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	db.Create(&models.Tenant{ID: 2, Name: "U", Domain: "u.test", Enabled: true})
	db.Create(&models.User{ID: 7, TenantID: ptrUint(1), Username: "u7", Email: "u7@t.test", Role: models.RoleUser})
	db.Create(&models.User{ID: 8, TenantID: ptrUint(1), Username: "u8", Email: "u8@t.test", Extension: "102", Role: models.RoleUser})
	db.Create(&models.Extension{ID: 11, TenantID: 1, Extension: "101", UserID: ptrUint(7)})
	db.Create(&models.Extension{ID: 12, TenantID: 1, Extension: "102"})
	db.Create(&models.Extension{ID: 21, TenantID: 2, Extension: "101"})

	// 101 is a member of the number; 102 isn't.
	num := models.Destination{TenantID: 1, DestinationNumber: "+15125550100", SMSEnabled: true, SMSMode: "shared", Enabled: true}
	db.Create(&num)
	db.Create(&models.SMSNumberAssignment{TenantID: 1, DestinationID: num.ID, ExtensionID: 11, Enabled: true})
	text := func(remote, status string, senders ...string) (th models.ChatThread, last uint) {
		th = models.ChatThread{TenantID: 1, Channel: models.ChannelSMS, LocalNumber: "+15125550100", RemoteNumber: remote, Status: status}
		db.Create(&th)
		for _, s := range senders {
			m := models.ChatMessage{TenantID: 1, ThreadID: th.ID, SenderType: s, Body: "x"}
			db.Create(&m)
			last = m.ID
		}
		return
	}
	first, last := text("+15125559001", "open", "contact", "contact", "user")
	text("+15125559002", "open", "contact")
	text("+15125559003", "resolved", "contact")

	voicemail := func(tenant uint, ext string, flags ...bool) {
		box := models.VoicemailBox{TenantID: tenant, Extension: ext}
		db.Create(&box)
		for _, isNew := range flags {
			m := models.VoicemailMessage{TenantID: tenant, BoxID: box.ID}
			db.Create(&m)
			db.Model(&m).Update("is_new", isNew)
		}
	}
	voicemail(1, "101", true, true, false)
	voicemail(1, "102", true)
	voicemail(2, "101", true, true, true, true)

	h := &Handler{DB: db}
	check := func(name string, cl middleware.Claims, texts, voicemails int) {
		t.Helper()
		app := fiber.New()
		app.Get("/unread", func(c *fiber.Ctx) error {
			c.Locals("claims", &cl)
			c.Locals("user_id", cl.UserID)
			c.Locals("role", models.RoleUser)
			c.Locals("tenant_id", uint(1))
			return h.GetUnread(c)
		})
		st, raw := doJSON(t, app, "GET", "/unread", "")
		var out struct {
			Data struct{ Messages, Voicemail int }
		}
		if st != 200 || json.Unmarshal(raw, &out) != nil || out.Data.Messages != texts || out.Data.Voicemail != voicemails {
			t.Errorf("%s: %d %s, want %d texts and %d voicemails", name, st, raw, texts, voicemails)
		}
	}
	ann := middleware.Claims{ExtensionID: ptrUint(11)}
	check("extension login", ann, 3, 2)
	check("not a member of the number", middleware.Claims{ExtensionID: ptrUint(12)}, 0, 1)
	check("user linked to 101", middleware.Claims{UserID: 7}, 0, 2)
	check("user with the number 102", middleware.Claims{UserID: 8}, 0, 1)
	check("another tenant's extension", middleware.Claims{ExtensionID: ptrUint(21)}, 0, 0)

	db.Create(&models.ChatThreadRead{TenantID: 1, ThreadID: first.ID, ReaderType: "extension", ReaderID: 11, LastReadID: last})
	check("after reading a conversation", ann, 1, 2)

	off := false
	models.SetTenantModule(db, 1, models.ModuleVoicemail, &off)
	check("voicemail turned off", ann, 1, 0)
	models.SetTenantModule(db, 1, models.ModuleTexting, &off)
	check("texting turned off too", ann, 0, 0)
}
