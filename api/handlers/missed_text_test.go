package handlers

import (
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"callsign/config"
	"callsign/models"
	"callsign/services/messaging"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func missedTextDB(t *testing.T) (*gorm.DB, *Handler) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+strings.ReplaceAll(t.Name(), "/", "_")+"?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&models.Tenant{}, &models.Destination{}, &models.ChatThread{}, &models.ChatMessage{}, &models.ChatAttachment{}, &models.SMSNumberAssignment{},
		&models.MessageQueueItem{}, &models.MessagingProvider{}, &models.MessageEvent{}, &models.MessagingAutoReply{}, &models.MessagingOptOut{}, &models.Contact{},
		&models.PersonalContact{}, &models.QueueCallback{}, &models.TimeCondition{}, &models.HolidayList{}, &models.CallEvent{}, &models.TextReply{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&models.Tenant{ID: 1, Name: "Harbour Dental", Domain: "t.test", Enabled: true})
	db.Create(&models.MessagingProvider{ID: 3, Name: "C", Type: "fake", Enabled: true})
	return db, &Handler{DB: db, MsgManager: &messaging.Manager{DB: db, Config: &config.Config{}, Queue: messaging.NewQueueWorker(db, map[uint]messaging.SMSProvider{3: nil})}}
}

func TestTextMissedCaller(t *testing.T) {
	db, h := missedTextDB(t)
	prov := uint(3)
	d := models.Destination{TenantID: 1, DestinationNumber: "+15125550142", SMSEnabled: true, SMSProviderID: &prov}
	d.MissedTextOn = true
	db.Create(&d)
	db.Create(&models.Contact{TenantID: 1, FirstName: "Ann", LastName: "Lee", Phone: "(512) 555-0111"})
	miss := func(from string) {
		h.TextMissedCaller(&models.CallRecord{TenantID: 1, UUID: uuid.New(), CallerIDNumber: from, StartTime: time.Now()}, "+15125550142")
	}
	sent := func() []models.MessageQueueItem {
		var l []models.MessageQueueItem
		db.Order("id").Find(&l)
		return l
	}

	miss("5125550111")
	l := sent()
	if len(l) != 1 || l[0].ToNumber != "+15125550111" || l[0].FromNumber != "+15125550142" || !strings.HasPrefix(l[0].Body, "Hi Ann, this is Harbour Dental. Sorry we missed") {
		t.Fatalf("first missed call: %+v", l)
	}
	var th models.ChatThread
	var m models.ChatMessage
	db.First(&th)
	db.First(&m)
	if th.Status != "resolved" || m.ThreadID != th.ID || m.SenderType != models.SenderMissedCall {
		t.Fatalf("thread %+v, message %+v", th, m)
	}
	miss("+15125550111")
	if n := len(sent()); n != 1 {
		t.Fatalf("a second call soon after: %d texts", n)
	}
	db.Model(&models.MessagingAutoReply{}).Where("1 = 1").Update("last_sent_at", time.Now().Add(-25*time.Hour))
	miss("+15125550111")
	if n := len(sent()); n != 2 {
		t.Fatalf("a call the next day: %d texts", n)
	}

	// Not to those who can't or mustn't get one.
	db.Create(&models.MessagingOptOut{TenantID: 1, Number: "+15125550142", Peer: "+15125550112"})
	db.Create(&models.QueueCallback{TenantID: 1, QueueID: 1, CallerNumber: "+15125550113", CallbackNumber: "+15125550113", Status: models.CallbackPending})
	for _, from := range []string{"+15125550112", "+15125550113", "anonymous", "", "1001", "+18005550100", "+442071234567"} {
		miss(from)
	}
	if n := len(sent()); n != 2 {
		t.Fatalf("texted someone it shouldn't: %+v", sent()[2:])
	}
	db.Model(&d).Update("missed_text_on", false)
	miss("+15125550114")
	if n := len(sent()); n != 2 {
		t.Fatal("texted with it off")
	}

	// From another number, with its own wording.
	db.Create(&models.Destination{ID: 50, TenantID: 1, DestinationNumber: "+15125550150", SMSEnabled: true, SMSProviderID: &prov})
	db.Model(&d).Updates(map[string]any{"missed_text_on": true, "sms_enabled": false, "missed_text_from_id": 50, "missed_text_open": "Hello {person}! {name} here"})
	miss("+15125550115")
	if l = sent(); len(l) != 3 || l[2].FromNumber != "+15125550150" || l[2].Body != "Hello! Harbour Dental here" {
		t.Fatalf("from another number: %+v", l[2:])
	}
}

func TestTextReplies(t *testing.T) {
	_, h := missedTextDB(t)
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error { c.Locals("tenant_id", uint(1)); return c.Next() })
	app.Get("/r", h.GetTextReplies)
	app.Put("/r", h.SaveTextReplies)
	do := func(method, body string) (int, string) {
		req := httptest.NewRequest(method, "/r", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if code, b := do("PUT", `{"replies":[{"title":" Opening  hours ","body":"Hi {person}, 9 to 5."},{"title":"Parking","body":"Behind us."}]}`); code != 200 || !strings.Contains(b, `"Opening hours"`) {
		t.Fatal(code, b)
	}
	if code, b := do("GET", ""); code != 200 || strings.Index(b, "Opening") > strings.Index(b, "Parking") || !strings.Contains(b, `"name":"Harbour Dental"`) {
		t.Fatal(code, b)
	}
	for _, bad := range []string{`{}`, `{"replies":[{"title":"","body":"x"}]}`, `{"replies":[{"title":"x","body":" "}]}`, `{"replies":[{"title":"x","body":"1"},{"title":"X","body":"2"}]}`,
		fmt.Sprintf(`{"replies":[{"title":"x","body":"%s"}]}`, strings.Repeat("a", 1001))} {
		if code, b := do("PUT", bad); code != 400 {
			t.Errorf("%.60s: %d %s", bad, code, b)
		}
	}
	if _, b := do("GET", ""); !strings.Contains(b, "Parking") {
		t.Fatal("a refused list changed the saved one: " + b)
	}
}
