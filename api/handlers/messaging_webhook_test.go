package handlers

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"io"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"callsign/config"
	"callsign/models"
	"callsign/services/messaging"

	"github.com/gofiber/fiber/v2"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestConnectorWebhooks(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:connhooks?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Tenant{}, &models.Destination{}, &models.Contact{}, &models.ChatThread{}, &models.ChatMessage{},
		&models.ChatAttachment{}, &models.Message{}, &models.Conversation{}, &models.SMSNumberAssignment{}, &models.MessageQueueItem{},
		&models.InboundReceipt{}, &models.MessageStatusPending{}, &models.MessageEvent{}, &models.MessagingProvider{}); err != nil {
		t.Fatal(err)
	}
	pubA, privA, _ := ed25519.GenerateKey(rand.Reader)
	_, privB, _ := ed25519.GenerateKey(rand.Reader)
	key := func(p ed25519.PublicKey) string { return base64.StdEncoding.EncodeToString(p) }

	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	db.Create(&models.Tenant{ID: 2, Name: "U", Domain: "u.test", Enabled: true})
	a := models.MessagingProvider{Name: "A", Type: "telnyx", Enabled: true, APIKeyEncrypted: "k", WebhookSecret: key(pubA), Priority: 0}
	unset := models.MessagingProvider{Name: "No key", Type: "telnyx", Enabled: true, APIKeyEncrypted: "k", Priority: 3}
	tenant2 := models.MessagingProvider{Name: "Tenant 2", Type: "telnyx", Enabled: true, APIKeyEncrypted: "k", WebhookSecret: key(pubA), TenantID: &[]uint{2}[0]}
	for _, c := range []*models.MessagingProvider{&a, &unset, &tenant2} {
		db.Create(c)
	}
	db.Create(&models.Destination{TenantID: 1, DestinationNumber: "+15550001111", SMSEnabled: true, SMSMode: "shared"})

	mgr := &messaging.Manager{DB: db, Config: &config.Config{}, Queue: messaging.NewQueueWorker(db, nil)}
	mgr.Reload()
	h := NewWebhookHandler(mgr)
	app := fiber.New()
	app.Post("/api/webhooks/telnyx/inbound", h.TelnyxInbound)
	app.Post("/api/webhooks/messaging/:uuid/inbound", h.ConnectorInbound)
	app.Post("/api/webhooks/messaging/:uuid/status", h.ConnectorStatus)

	post := func(path string, priv ed25519.PrivateKey, id string) (int, string) {
		body := `{"data":{"event_type":"message.received","payload":{"id":"` + id + `","from":{"phone_number":"+15559990000"},"to":[{"phone_number":"+15550001111"}],"text":"hello"}}}`
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if priv != nil {
			ts := strconv.FormatInt(time.Now().Unix(), 10)
			req.Header.Set("telnyx-timestamp", ts)
			req.Header.Set("telnyx-signature-ed25519", base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte(ts+"|"+body))))
		}
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	in := func(c models.MessagingProvider) string {
		return "/api/webhooks/messaging/" + c.UUID.String() + "/inbound"
	}

	for _, tc := range []struct {
		name, path string
		priv       ed25519.PrivateKey
		id         string
		code       int
		has        string
	}{
		{"unknown connector", "/api/webhooks/messaging/00000000-0000-0000-0000-000000000000/inbound", privA, "m0", 404, "connector_not_found"},
		{"connector without a key", in(unset), privA, "m0", 503, "connector_not_configured"},
		{"another connector's key", in(a), privB, "m0", 401, ""},
		{"unsigned", in(a), nil, "m0", 401, ""},
		{"signed", in(a), privA, "m1", 200, `"ok"`},
		{"retried", in(a), privA, "m1", 200, "duplicate"},
		{"old URL (the default system connector)", "/api/webhooks/telnyx/inbound", privA, "m2", 200, `"ok"`},
		{"tenant connector, another tenant's number", in(tenant2), privA, "m3", 404, "number_not_found"},
	} {
		code, body := post(tc.path, tc.priv, tc.id)
		if code != tc.code || !strings.Contains(body, tc.has) {
			t.Fatalf("%s: %d %s", tc.name, code, body)
		}
	}
	var n int64
	db.Model(&models.ChatMessage{}).Count(&n)
	if n != 2 {
		t.Fatalf("stored %d messages, want 2", n)
	}
	var ev int64
	db.Model(&models.MessageEvent{}).Where("kind = ? AND connector_id = ?", "received", a.ID).Count(&ev)
	if ev != 2 {
		t.Fatalf("received events %d", ev)
	}
}
