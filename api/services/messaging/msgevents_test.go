package messaging

import (
	"context"
	"encoding/json"
	"testing"

	"callsign/config"
	"callsign/models"
	"callsign/services/events"
)

func TestMessageEvents(t *testing.T) {
	db := testDB(t)
	db.AutoMigrate(&models.EventSubscription{}, &models.EventOutbox{}, &models.Connector{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	db.Create(&models.MessagingProvider{ID: 1, Name: "C", Type: "fake", Enabled: true})
	provID := uint(1)
	dest := models.Destination{TenantID: 1, DestinationNumber: "5125550100", SMSEnabled: true, SMSMode: "dedicated", SMSProviderID: &provID}
	db.Create(&dest)
	db.Create(&models.Destination{TenantID: 1, DestinationNumber: "+15125550133", SMSEnabled: true, SMSProviderID: &provID})
	db.Create(&models.SMSNumberAssignment{TenantID: 1, DestinationID: dest.ID, ExtensionID: 7, Enabled: true})
	db.Create(&models.EventSubscription{TenantID: 1, ConnectorID: 1, Events: []string{"message.*"}, Numbers: []string{"+15125550100"}, Enabled: true})

	fp := &fakeProvider{}
	w := NewQueueWorker(db, map[uint]SMSProvider{1: fp})
	m := &Manager{DB: db, Config: &config.Config{}, Queue: w}

	if _, err := m.HandleInbound(&models.MessagingProvider{ID: 1}, &InboundMessage{MessageID: "in-1", From: "+15559990000", To: "+15125550100", Body: "Hi €"}); err != nil {
		t.Fatal(err)
	}
	msg := models.Message{TenantID: 1, Direction: "outbound", From: "+15125550100", To: "+15559990000", Body: "hello", Status: "pending", ExtensionID: 7}
	db.Create(&msg)
	if err := m.Send(Outbound{TenantID: 1, From: "+15125550100", To: "+15559990000", Body: "hello", MessageID: &msg.ID}); err != nil {
		t.Fatal(err)
	}
	w.processBatch(context.Background())
	var item models.MessageQueueItem
	db.First(&item)
	m.HandleStatusUpdate(1, &StatusUpdate{MessageID: item.ProviderMessageID, Status: "sent"})      // no event: not final
	m.HandleStatusUpdate(1, &StatusUpdate{MessageID: item.ProviderMessageID, Status: "delivered"}) // message.status
	// From a number the subscription doesn't cover: no event.
	m.Send(Outbound{TenantID: 1, From: "+15125550133", To: "+15559990000", Body: "other"})
	w.processBatch(context.Background())

	var rows []models.EventOutbox
	db.Order("id").Find(&rows)
	var types []string
	for _, r := range rows {
		types = append(types, r.Type)
	}
	if len(rows) != 3 || types[0] != events.MessageReceived || types[1] != events.MessageSent || types[2] != events.MessageStatus {
		t.Fatalf("events %v", types)
	}
	var in, st events.Envelope
	json.Unmarshal([]byte(rows[0].Envelope), &in)
	json.Unmarshal([]byte(rows[2].Envelope), &st)
	data := in.Data.(map[string]interface{})
	if data["to"].([]interface{})[0] != "+15125550100" || data["text"] != "Hi €" || data["encoding"] != "GSM-7" || data["direction"] != "inbound" {
		t.Fatalf("received data %v", data)
	}
	sd := st.Data.(map[string]interface{})
	if sd["status"] != "delivered" || sd["id"] != "msg_"+msg.UUID.String() || st.Sequence != 2 || rows[1].OrderKey != rows[2].OrderKey {
		t.Fatalf("status event %+v", st)
	}

	// The failure path.
	fp.errs = []error{&SendError{Status: 400, Msg: "bad number"}}
	m.Send(Outbound{TenantID: 1, From: "+15125550100", To: "+15559990009", Body: "nope"})
	w.processBatch(context.Background())
	var last models.EventOutbox
	db.Last(&last)
	var fe events.Envelope
	json.Unmarshal([]byte(last.Envelope), &fe)
	if fd := fe.Data.(map[string]interface{}); last.Type != events.MessageStatus || fd["status"] != "failed" || fd["error"] == "" {
		t.Fatalf("failure event %s %v", last.Type, fe.Data)
	}
}

func TestSegments(t *testing.T) {
	long := ""
	for i := 0; i < 161; i++ {
		long += "a"
	}
	for _, c := range []struct {
		text string
		n    int
		enc  string
	}{{"hello", 1, "GSM-7"}, {long, 2, "GSM-7"}, {"héllo 👋", 1, "UCS-2"}, {"[]", 1, "GSM-7"}} {
		if n, enc := Segments(c.text); n != c.n || enc != c.enc {
			t.Errorf("%q: %d %s", c.text, n, enc)
		}
	}
}
