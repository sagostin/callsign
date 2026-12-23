package handlers

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"callsign/config"
	"callsign/models"
	"callsign/services/events"
	"callsign/services/messaging"

	"github.com/gofiber/fiber/v2"
)

func TestHTTPConnectorAdmin(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.Destination{}, &models.Contact{}, &models.ChatThread{}, &models.ChatMessage{},
		&models.ChatAttachment{}, &models.Message{}, &models.Conversation{}, &models.SMSNumberAssignment{}, &models.MessageQueueItem{},
		&models.InboundReceipt{}, &models.MessageStatusPending{}, &models.MessageEvent{}, &models.MessagingProvider{},
		&models.MessagingNumber{}, &models.MessagingConnectorLog{}, &models.MessagingOptOut{}, &models.MessagingAutoReply{},
		&models.MessagingSettings{}, &models.EventSubscription{}, &models.EventOutbox{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	db.Create(&models.Destination{TenantID: 1, DestinationNumber: "+15125550100", SMSEnabled: true, SMSMode: "shared"})
	mgr := &messaging.Manager{DB: db, Config: &config.Config{PublicURL: "https://pbx.example.com"}, Queue: messaging.NewQueueWorker(db, nil)}
	h := &Handler{DB: db, MsgManager: mgr}
	wh := NewWebhookHandler(mgr)
	app := fiber.New()
	app.Post("/connectors", h.CreateMessagingProvider)
	app.Put("/connectors/:id", h.UpdateMessagingProvider)
	app.Get("/connectors/:id", h.GetMessagingProvider)
	app.Get("/connectors/:id/requests", h.MessagingProviderRequests)
	app.Post("/api/webhooks/messaging/:uuid/inbound", wh.ConnectorInbound)
	app.Post("/api/webhooks/messaging/:uuid/status", wh.ConnectorStatus)

	var created struct {
		ID            uint   `json:"id"`
		UUID          string `json:"uuid"`
		SigningSecret string `json:"signing_secret"`
		Ready         bool   `json:"ready"`
		Problem       string `json:"problem"`
	}
	if st, raw := doJSON(t, app, "POST", "/connectors", `{"name":"Gateway","type":"callsign_http","webhook_key":"short"}`); st != 400 {
		t.Fatalf("short secret: %d %s", st, raw)
	}
	st, raw := doJSON(t, app, "POST", "/connectors", `{"name":"Gateway","type":"callsign_http","base_url":"https://gw.example.com/messages"}`)
	json.Unmarshal(raw, &created)
	if st != 201 || !strings.HasPrefix(created.SigningSecret, "whsec_") || !created.Ready {
		t.Fatalf("create: %d %s", st, raw)
	}
	secret := created.SigningSecret
	path := "/connectors/" + idText(created.ID)
	if _, raw := doJSON(t, app, "GET", path, ""); strings.Contains(string(raw), secret) || strings.Contains(string(raw), "signing_secret") {
		t.Fatal("the secret was shown again")
	}
	if _, raw := doJSON(t, app, "PUT", path, `{"name":"Gateway 2"}`); strings.Contains(string(raw), "signing_secret") {
		t.Fatal("an edit made a new secret")
	}

	post := func(kind, body, sigSecret string) (int, string) {
		req := httptest.NewRequest("POST", "/api/webhooks/messaging/"+created.UUID+"/"+kind, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if sigSecret != "" {
			req.Header.Set(events.SignatureHeader, events.Sign(time.Now(), []byte(body), sigSecret))
		}
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	text := `{"external_id":"gw-in-1","from":"+15125559001","to":"+15125550100","text":"Is the pool open?"}`
	if st, b := post("inbound", text, ""); st != 401 {
		t.Fatalf("unsigned: %d %s", st, b)
	}
	if st, b := post("inbound", text, secret); st != 200 || !strings.Contains(b, `"ok"`) {
		t.Fatalf("signed: %d %s", st, b)
	}
	if st, b := post("inbound", text, secret); st != 200 || !strings.Contains(b, "duplicate") {
		t.Fatalf("retry: %d %s", st, b)
	}
	var stored int64
	db.Model(&models.ChatMessage{}).Count(&stored)
	if stored != 1 {
		t.Fatalf("%d messages stored", stored)
	}
	if st, b := post("inbound", `{"from":"+15125559001","to":"+15125550100","text":"x"}`, secret); st != 400 || !strings.Contains(b, "external_id is required") {
		t.Fatalf("bad payload: %d %s", st, b)
	}
	if st, b := post("status", `{"external_id":"gw-out-9","status":"delivered"}`, secret); st != 200 {
		t.Fatalf("status: %d %s", st, b)
	}

	// The log, newest first, without message text.
	_, raw = doJSON(t, app, "GET", path+"/requests", "")
	var logs struct {
		Data []models.MessagingConnectorLog `json:"data"`
	}
	json.Unmarshal(raw, &logs)
	got := []string{}
	for _, l := range logs.Data {
		got = append(got, l.Kind+":"+strconv.Itoa(l.HTTPStatus)+":"+l.Detail)
	}
	want := []string{"status:200:delivered", "inbound:400:external_id is required, so a retried request is stored once",
		"inbound:200:duplicate: already stored", "inbound:200:received", `inbound:401:refused: {"error":"Invalid webhook signature"}`}
	if strings.Join(got, "|") != strings.Join(want, "|") || strings.Contains(string(raw), "pool") {
		t.Fatalf("log:\n%s", strings.Join(got, "\n"))
	}
	if logs.Data[3].From != "+15125559001" || logs.Data[3].ExternalID != "gw-in-1" {
		t.Fatalf("entry %+v", logs.Data[3])
	}
	if _, raw := doJSON(t, app, "GET", path+"/requests?kind=status", ""); strings.Count(string(raw), `"kind"`) != 1 {
		t.Fatalf("filter: %s", raw)
	}

	// A new secret: the old one stops working.
	_, raw = doJSON(t, app, "PUT", path, `{"new_signing_secret":true}`)
	var rotated struct {
		SigningSecret string `json:"signing_secret"`
	}
	json.Unmarshal(raw, &rotated)
	if rotated.SigningSecret == "" || rotated.SigningSecret == secret {
		t.Fatalf("rotate: %s", raw)
	}
	if st, _ := post("status", `{"external_id":"gw-out-9","status":"delivered"}`, secret); st != 401 {
		t.Fatal("the old secret still works")
	}
	if st, _ := post("status", `{"external_id":"gw-out-9","status":"delivered"}`, rotated.SigningSecret); st != 200 {
		t.Fatal("the new secret doesn't work")
	}
}
