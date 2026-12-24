package handlers

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"callsign/config"
	"callsign/middleware"
	"callsign/models"
	"callsign/services/messaging"

	"github.com/gofiber/fiber/v2"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestSendMessage(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:sendmsg?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Tenant{}, &models.Destination{}, &models.ChatThread{}, &models.ChatMessage{}, &models.ChatAttachment{}, &models.SMSNumberAssignment{}, &models.MessageQueueItem{}, &models.MessagingProvider{}, &models.MessageEvent{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	db.Create(&models.Tenant{ID: 2, Name: "U", Domain: "u.test", Enabled: true})
	db.Create(&models.MessagingProvider{ID: 3, Name: "C", Type: "fake", Enabled: true})
	prov := uint(3)
	db.Create(&models.Destination{TenantID: 1, DestinationNumber: "+15550001111", SMSEnabled: true, SMSProviderID: &prov})
	db.Create(&models.Destination{TenantID: 2, DestinationNumber: "+15550002222", SMSEnabled: true, SMSProviderID: &prov})
	conv := models.ChatThread{TenantID: 1, Channel: models.ChannelSMS, LocalNumber: "+15550001111", RemoteNumber: "+15559990000"}
	db.Create(&conv)
	other := models.ChatThread{TenantID: 2, Channel: models.ChannelSMS, LocalNumber: "+15550002222", RemoteNumber: "+15559990000"}
	db.Create(&other)

	h := &Handler{DB: db, MsgManager: &messaging.Manager{DB: db, Config: &config.Config{}, Queue: messaging.NewQueueWorker(db, map[uint]messaging.SMSProvider{3: nil})}}
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		c.Locals("tenant_id", uint(1))
		c.Locals("role", models.RoleTenantAdmin)
		return c.Next()
	})
	app.Post("/send", h.SendMessage)
	post := func(body string) (int, map[string]interface{}) {
		req := httptest.NewRequest("POST", "/send", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]interface{}
		json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}

	// A reply in a thread (what the Messaging page sends).
	if code, out := post(`{"thread_id":` + idText(conv.ID) + `,"body":"Hello there"}`); code != 201 {
		t.Fatalf("reply: %d %v", code, out)
	}
	var msg models.ChatMessage
	db.Last(&msg)
	var item models.MessageQueueItem
	db.Last(&item)
	if msg.ThreadID != conv.ID || msg.Body != "Hello there" || msg.SenderType != "user" || msg.Status != models.MsgStatusPending {
		t.Fatalf("message: %+v", msg)
	}
	if item.ChatMessageID == nil || *item.ChatMessageID != msg.ID || item.FromNumber != "+15550001111" || item.ToNumber != "+15559990000" ||
		item.Body != "Hello there" || item.ProviderID != 3 {
		t.Fatalf("queued: %+v", item)
	}

	// With numbers: the provider comes from the number, not the request,
	// and the text joins the thread with that person, however it's
	// written.
	if code, _ := post(`{"from":"555-000-1111","to":"(555) 999-0000","body":"Hi","provider_id":99}`); code != 201 {
		t.Fatalf("send: %d", code)
	}
	var item2 models.MessageQueueItem
	db.Last(&item2)
	var msg2 models.ChatMessage
	db.Last(&msg2)
	if item2.ToNumber != "+15559990000" || item2.ProviderID != 3 || msg2.ThreadID != conv.ID {
		t.Fatalf("queued: %+v in thread %d", item2, msg2.ThreadID)
	}
	// A new person: a new thread.
	if code, _ := post(`{"from":"+15550001111","to":"+15559990001","body":"Hi"}`); code != 201 {
		t.Fatalf("send: %d", code)
	}
	var threads int64
	db.Model(&models.ChatThread{}).Where("tenant_id = 1").Count(&threads)
	if threads != 2 {
		t.Fatalf("threads: %d", threads)
	}
	var started models.ChatThread
	db.Where("remote_number = ?", "+15559990001").First(&started)
	if started.AssignedTo != nil {
		t.Fatalf("an admin with no extension claimed it: %v", *started.AssignedTo)
	}

	// A member who starts a conversation on a shared number has it; a
	// reply in an existing one, or a personal number, doesn't claim.
	db.AutoMigrate(&models.Extension{})
	db.Create(&models.Extension{ID: 7, TenantID: 1, Extension: "101"})
	memberApp := fiber.New()
	memberApp.Use(func(c *fiber.Ctx) error {
		ext := uint(7)
		c.Locals("tenant_id", uint(1))
		c.Locals("role", models.RoleUser)
		c.Locals("claims", &middleware.Claims{ExtensionID: &ext})
		return c.Next()
	})
	memberApp.Post("/send", h.SendMessage)
	memberPost := func(body string) int {
		req := httptest.NewRequest("POST", "/send", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := memberApp.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode
	}
	var front models.Destination
	db.Where("destination_number = ?", "+15550001111").First(&front)
	db.Create(&models.SMSNumberAssignment{TenantID: 1, DestinationID: front.ID, ExtensionID: 7, Enabled: true})
	if code := memberPost(`{"from":"+15550001111","to":"+15559990002","body":"Hi"}`); code != 201 {
		t.Fatalf("member start: %d", code)
	}
	var mine models.ChatThread
	db.Where("remote_number = ?", "+15559990002").First(&mine)
	if mine.AssignedTo == nil || *mine.AssignedTo != 7 {
		t.Fatalf("starter should have it: %v", mine.AssignedTo)
	}
	if code := memberPost(`{"from":"+15550001111","to":"+15559990001","body":"Following up"}`); code != 201 {
		t.Fatalf("member follow-up: %d", code)
	}
	db.First(&started, started.ID)
	if started.AssignedTo != nil {
		t.Fatalf("continuing a conversation claimed it: %v", *started.AssignedTo)
	}
	db.Model(&front).Update("sms_mode", "dedicated")
	if code := memberPost(`{"from":"+15550001111","to":"+15559990003","body":"Hi"}`); code != 201 {
		t.Fatalf("personal start: %d", code)
	}
	var personal models.ChatThread
	db.Where("remote_number = ?", "+15559990003").First(&personal)
	if personal.AssignedTo != nil {
		t.Fatalf("a personal number's conversation was claimed: %v", *personal.AssignedTo)
	}
	db.Model(&front).Update("sms_mode", "shared")

	for name, body := range map[string]string{
		"another tenant's number":       `{"from":"+15550002222","to":"+15559990000","body":"x"}`,
		"another tenant's conversation": `{"thread_id":` + idText(other.ID) + `,"body":"x"}`,
		"no text":                       `{"from":"+15550001111","to":"+15559990000","body":"  "}`,
	} {
		if code, _ := post(body); code < 400 {
			t.Fatalf("%s: %d", name, code)
		}
	}
}

func idText(n uint) string {
	b, _ := json.Marshal(n)
	return string(b)
}
