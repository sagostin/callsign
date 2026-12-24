package handlers

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"callsign/config"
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
	if err := db.AutoMigrate(&models.Tenant{}, &models.Destination{}, &models.Conversation{}, &models.Message{}, &models.MessageQueueItem{}, &models.MessagingProvider{}, &models.MessageEvent{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	db.Create(&models.Tenant{ID: 2, Name: "U", Domain: "u.test", Enabled: true})
	db.Create(&models.MessagingProvider{ID: 3, Name: "C", Type: "fake", Enabled: true})
	prov := uint(3)
	db.Create(&models.Destination{TenantID: 1, DestinationNumber: "+15550001111", SMSEnabled: true, SMSProviderID: &prov})
	db.Create(&models.Destination{TenantID: 2, DestinationNumber: "+15550002222", SMSEnabled: true, SMSProviderID: &prov})
	conv := models.Conversation{TenantID: 1, ExtensionID: 4, LocalNumber: "+15550001111", RemoteNumber: "+15559990000"}
	db.Create(&conv)
	other := models.Conversation{TenantID: 2, LocalNumber: "+15550002222", RemoteNumber: "+15559990000"}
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

	// A reply in a conversation (what the Messaging page sends).
	if code, out := post(`{"conversation_id":` + idText(conv.ID) + `,"body":"Hello there"}`); code != 201 {
		t.Fatalf("reply: %d %v", code, out)
	}
	var msg models.Message
	db.Last(&msg)
	var item models.MessageQueueItem
	db.Last(&item)
	if msg.From != "+15550001111" || msg.To != "+15559990000" || msg.ConversationID == nil || *msg.ConversationID != conv.ID || msg.ExtensionID != 4 ||
		msg.Body != "Hello there" || msg.ProviderID != 3 {
		t.Fatalf("message: %+v", msg)
	}
	if item.MessageID == nil || *item.MessageID != msg.ID || item.Body != "Hello there" || item.ProviderID != 3 {
		t.Fatalf("queued: %+v", item)
	}

	// With numbers: the provider comes from the number, not the request.
	if code, _ := post(`{"from":"555-000-1111","to":"(555) 999-0001","body":"Hi","provider_id":99}`); code != 201 {
		t.Fatalf("send: %d", code)
	}
	var item2 models.MessageQueueItem
	db.Last(&item2)
	if item2.ToNumber != "+15559990001" || item2.ProviderID != 3 {
		t.Fatalf("queued: %+v", item2)
	}

	for name, body := range map[string]string{
		"another tenant's number":       `{"from":"+15550002222","to":"+15559990000","body":"x"}`,
		"another tenant's conversation": `{"conversation_id":` + idText(other.ID) + `,"body":"x"}`,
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
