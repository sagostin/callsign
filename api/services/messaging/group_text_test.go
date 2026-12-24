package messaging

import (
	"bytes"
	"net/http/httptest"
	"strings"
	"testing"

	"callsign/config"
	"callsign/models"
)

// Group texts aren't supported: one that reaches us, whichever place our
// number has among the recipients, goes to a one-to-one thread with the
// sender, with a note that replies reach only the sender.
func TestGroupTextKeptOneToOne(t *testing.T) {
	db := testDB(t)
	db.AutoMigrate(&models.EventSubscription{}, &models.EventOutbox{}, &models.InboundReceipt{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	db.Create(&models.Destination{TenantID: 1, DestinationNumber: "+15125550100", SMSEnabled: true, SMSMode: "shared"})
	m := &Manager{DB: db, Config: &config.Config{}}
	conn := &models.MessagingProvider{ID: 1}

	// Telnyx lists everyone in to and cc; ours isn't first.
	tp := &TelnyxProvider{}
	body := `{"data":{"event_type":"message.received","payload":{"id":"tx-1","from":{"phone_number":"+15125559001"},
		"to":[{"phone_number":"+15125559777"}],"cc":[{"phone_number":"+15125550100"},{"phone_number":"+15125559888"}],"text":"Dinner at 7?"}}}`
	in, err := tp.ParseInboundWebhook(httptest.NewRequest("POST", "/", bytes.NewReader([]byte(body))))
	if err != nil || len(in.Recipients) != 3 {
		t.Fatalf("parse: %+v %v", in, err)
	}
	if _, err := m.HandleInbound(conn, in); err != nil {
		t.Fatal(err)
	}
	var threads []models.ChatThread
	db.Find(&threads)
	if len(threads) != 1 || threads[0].LocalNumber != "+15125550100" || threads[0].RemoteNumber != "+15125559001" {
		t.Fatalf("threads: %+v", threads)
	}
	var msgs []models.ChatMessage
	db.Order("id").Find(&msgs)
	if len(msgs) != 2 || msgs[0].SenderType != "contact" || msgs[0].Body != "Dinner at 7?" || msgs[1].SenderType != "system" ||
		!strings.Contains(msgs[1].Body, "+15125559777, +15125559888") || !strings.Contains(msgs[1].Body, "replies go only to +15125559001") {
		t.Fatalf("messages: %+v", msgs)
	}

	// A one-to-one text gets no note.
	if _, err := m.HandleInbound(conn, &InboundMessage{MessageID: "tx-2", From: "+15125559001", To: "+15125550100", Body: "ok"}); err != nil {
		t.Fatal(err)
	}
	var notes int64
	db.Model(&models.ChatMessage{}).Where("sender_type = ?", "system").Count(&notes)
	if notes != 1 {
		t.Fatalf("notes: %d", notes)
	}
}
