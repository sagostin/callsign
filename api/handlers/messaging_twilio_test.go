package handlers

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"testing"

	"callsign/config"
	"callsign/models"
	"callsign/services/messaging"

	"github.com/gofiber/fiber/v2"
)

// sign is the carrier's X-Twilio-Signature, written out here so the test
// doesn't lean on the code it checks.
func sign(token, u string, form url.Values) string {
	keys := []string{}
	for k := range form {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	s := u
	for _, k := range keys {
		s += k + form.Get(k)
	}
	mac := hmac.New(sha1.New, []byte(token))
	mac.Write([]byte(s))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func TestTwilioCompatConnector(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.Destination{}, &models.Contact{}, &models.ChatThread{}, &models.ChatMessage{},
		&models.ChatAttachment{}, &models.Message{}, &models.Conversation{}, &models.SMSNumberAssignment{}, &models.MessageQueueItem{},
		&models.InboundReceipt{}, &models.MessageStatusPending{}, &models.MessageEvent{}, &models.MessagingProvider{},
		&models.MessagingNumber{}, &models.MessagingConnectorLog{}, &models.MessagingOptOut{}, &models.MessagingAutoReply{},
		&models.MessagingSettings{}, &models.EventSubscription{}, &models.EventOutbox{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	db.Create(&models.Destination{TenantID: 1, DestinationNumber: "+15125550100", SMSEnabled: true, SMSMode: "shared"})
	cfg := &config.Config{PublicURL: "https://pbx.example.com"}
	mgr := &messaging.Manager{DB: db, Config: cfg, Queue: messaging.NewQueueWorker(db, nil)}
	h := &Handler{DB: db, MsgManager: mgr, Config: cfg}
	wh := NewWebhookHandler(mgr)
	app := fiber.New()
	app.Post("/connectors", h.CreateMessagingProvider)
	app.Put("/connectors/:id", h.UpdateMessagingProvider)
	app.Post("/api/webhooks/messaging/:uuid/inbound", wh.ConnectorInbound)
	app.Post("/api/webhooks/messaging/:uuid/status", wh.ConnectorStatus)

	st, raw := doJSON(t, app, "POST", "/connectors", `{"name":"Carrier","type":"twilio_compat","account_sid":"AC123"}`)
	var c struct {
		ID           uint   `json:"id"`
		UUID         string `json:"uuid"`
		Ready        bool   `json:"ready"`
		Problem      string `json:"problem"`
		HasAuthToken bool   `json:"has_auth_token"`
	}
	json.Unmarshal(raw, &c)
	if st != 201 || c.Ready || !strings.Contains(c.Problem, "auth token") {
		t.Fatalf("without a token: %d %s", st, raw)
	}
	_, raw = doJSON(t, app, "PUT", "/connectors/"+idText(c.ID), `{"auth_token":"secret-token"}`)
	json.Unmarshal(raw, &c)
	if !c.Ready || !c.HasAuthToken || strings.Contains(string(raw), "secret-token") {
		t.Fatalf("with a token: %s", raw)
	}

	post := func(kind string, form url.Values, token string) (int, string, string) {
		path := "/api/webhooks/messaging/" + c.UUID + "/" + kind
		req := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if token != "" {
			req.Header.Set("X-Twilio-Signature", sign(token, "https://pbx.example.com"+path, form))
		}
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header.Get("Content-Type"), string(b)
	}
	in := url.Values{"MessageSid": {"SM-in-1"}, "From": {"+15125559001"}, "To": {"+15125550100"}, "Body": {"Room 12 needs towels"}, "NumMedia": {"0"}}
	if st, _, b := post("inbound", in, "wrong"); st != 401 {
		t.Fatalf("wrong token: %d %s", st, b)
	}
	st, ct, b := post("inbound", in, "secret-token")
	if st != 200 || ct != "text/xml" || !strings.Contains(b, "<Response></Response>") {
		t.Fatalf("inbound: %d %s %s", st, ct, b)
	}
	if st, _, _ := post("inbound", in, "secret-token"); st != 200 {
		t.Fatal("retry")
	}
	var n int64
	db.Model(&models.ChatMessage{}).Count(&n)
	if n != 1 {
		t.Fatalf("%d stored", n)
	}

	// A delivery report for a sent text.
	db.Create(&models.MessageQueueItem{TenantID: 1, ProviderID: c.ID, FromNumber: "+15125550100", ToNumber: "+15125559001",
		Status: models.MsgStatusSent, ProviderMessageID: "SM-out-1", MaxAttempts: 3})
	if st, _, b := post("status", url.Values{"MessageSid": {"SM-out-1"}, "MessageStatus": {"delivered"}}, "secret-token"); st != 200 {
		t.Fatalf("status: %d %s", st, b)
	}
	var item models.MessageQueueItem
	db.Where("provider_message_id = ?", "SM-out-1").First(&item)
	if item.Status != models.MsgStatusDelivered {
		t.Fatalf("item %s", item.Status)
	}
}
