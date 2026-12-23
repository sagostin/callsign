package handlers

import (
	"strings"
	"testing"

	"callsign/config"
	"callsign/models"
	"callsign/services/messaging"

	"github.com/gofiber/fiber/v2"
)

func TestMessagingCompliance(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.TenantProfile{}, &models.Destination{}, &models.MessagingProvider{},
		&models.Message{}, &models.Conversation{}, &models.MessageQueueItem{}, &models.MessageEvent{},
		&models.ChatThread{}, &models.ChatMessage{}, &models.MessagingOptOut{}, &models.MessagingSettings{})
	conn := models.MessagingProvider{Name: "C", Type: "telnyx", Enabled: true, APIKeyEncrypted: models.SealSecret("k")}
	db.Create(&conn)
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	db.Create(&models.Tenant{ID: 2, Name: "U", Domain: "u.test", Enabled: true})
	db.Create(&models.Destination{TenantID: 1, DestinationNumber: "+15125550100", SMSEnabled: true, SMSMode: "shared", SMSProviderID: &conn.ID})
	mm := &messaging.Manager{DB: db, Config: &config.Config{}, Queue: messaging.NewQueueWorker(db, nil)}
	mm.Reload()
	h := &Handler{DB: db, MsgManager: mm}
	app := func(tenant uint) *fiber.App {
		a := fiber.New()
		a.Use(func(c *fiber.Ctx) error {
			c.Locals("tenant_id", tenant)
			c.Locals("role", models.RoleTenantAdmin)
			return c.Next()
		})
		a.Post("/messages", h.SendMessage)
		a.Post("/threads/:id/messages", h.SendChatMessage)
		a.Get("/opt-outs", h.ListOptOuts)
		a.Delete("/opt-outs/:id", h.DeleteOptOut)
		a.Get("/settings", h.GetMessagingSettings)
		a.Put("/settings", h.UpdateMessagingSettings)
		return a
	}
	admin, other := app(1), app(2)
	send := `{"from":"+15125550100","to":"+15125559001","body":"Your table is ready"}`

	out := models.MessagingOptOut{TenantID: 1, Number: "+15125550100", Peer: "+15125559001", Keyword: "STOP"}
	db.Create(&out)
	if st, raw := doJSON(t, admin, "POST", "/messages", send); st != 422 || !strings.Contains(string(raw), `"code":"opted_out"`) {
		t.Fatalf("send to opted-out: %d %s", st, raw)
	}
	var msgs int64
	db.Model(&models.Message{}).Count(&msgs)
	if msgs != 0 {
		t.Fatal("a refused send was stored")
	}

	// The shared inbox's reply goes out as a text, or is refused.
	thread := models.ChatThread{TenantID: 1, Channel: models.ChannelSMS, LocalNumber: "+15125550100", RemoteNumber: "+15125559001"}
	db.Create(&thread)
	tpath := "/threads/" + idText(thread.ID) + "/messages"
	if st, raw := doJSON(t, admin, "POST", tpath, `{"body":"hello"}`); st != 422 {
		t.Fatalf("inbox reply to opted-out: %d %s", st, raw)
	}

	// Another tenant can't see or remove the opt-out.
	if st, raw := doJSON(t, other, "GET", "/opt-outs", ""); st != 200 || strings.Contains(string(raw), "5559001") {
		t.Fatalf("other tenant's list: %s", raw)
	}
	if st, _ := doJSON(t, other, "DELETE", "/opt-outs/"+idText(out.ID), ""); st != 404 {
		t.Fatal("another tenant removed the opt-out")
	}
	if st, raw := doJSON(t, admin, "GET", "/opt-outs", ""); st != 200 || !strings.Contains(string(raw), "+15125559001") {
		t.Fatalf("list: %d %s", st, raw)
	}
	if st, _ := doJSON(t, admin, "DELETE", "/opt-outs/"+idText(out.ID), ""); st != 204 {
		t.Fatal("remove opt-out")
	}
	if st, raw := doJSON(t, admin, "POST", "/messages", send); st != 201 {
		t.Fatalf("send after removal: %d %s", st, raw)
	}
	if st, raw := doJSON(t, admin, "POST", tpath, `{"body":"hello"}`); st != 201 || !strings.Contains(string(raw), `"status":"pending"`) {
		t.Fatalf("inbox reply: %d %s", st, raw)
	}
	var items []models.MessageQueueItem
	db.Order("id").Find(&items)
	if len(items) != 2 || items[1].ChatMessageID == nil || items[1].ToNumber != "+15125559001" {
		t.Fatalf("queued: %+v", items)
	}

	// The plan's daily limit.
	plan := models.TenantProfile{Name: "P", MaxTextsMinute: -1, MaxTextsDay: 2, MaxTextsMonth: -1}
	db.Create(&plan)
	db.Model(&models.Tenant{}).Where("id = 1").Update("profile_id", plan.ID)
	if st, raw := doJSON(t, admin, "POST", "/messages", send); st != 429 || !strings.Contains(string(raw), "Your plan allows 2 texts a day") {
		t.Fatalf("over the limit: %d %s", st, raw)
	}

	// Settings: defaults, validation, saving, usage.
	st, raw := doJSON(t, admin, "GET", "/settings", "")
	if st != 200 || !strings.Contains(string(raw), `"auto_replies":true`) || !strings.Contains(string(raw), `"day":2`) || !strings.Contains(string(raw), `"day_limit":2`) {
		t.Fatalf("settings: %d %s", st, raw)
	}
	if st, _ := doJSON(t, admin, "PUT", "/settings", `{"auto_replies":true,"help_reply":"`+strings.Repeat("x", 321)+`"}`); st != 400 {
		t.Fatal("a 321-character reply was saved")
	}
	if st, raw := doJSON(t, admin, "PUT", "/settings", `{"auto_replies":false,"help_reply":"  Call us  "}`); st != 200 || !strings.Contains(string(raw), `"help_reply":"Call us"`) {
		t.Fatalf("save: %d %s", st, raw)
	}
	if s := messaging.TenantMessagingSettings(db, 1); s.AutoReplies || s.HelpReply != "Call us" || s.StopReply == "" {
		t.Fatalf("stored: %+v", s)
	}
	if s := messaging.TenantMessagingSettings(db, 2); !s.AutoReplies {
		t.Fatal("tenant 2 got tenant 1's settings")
	}
}
