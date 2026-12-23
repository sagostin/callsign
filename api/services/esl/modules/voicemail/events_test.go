package voicemail

import (
	"encoding/json"
	"testing"
	"time"

	"callsign/models"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestPublishMessage(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	db.AutoMigrate(&models.Tenant{}, &models.EventSubscription{}, &models.EventOutbox{}, &models.VoicemailMessage{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test"})
	box := &models.VoicemailBox{TenantID: 1, Extension: "1003"}
	m := &models.VoicemailMessage{TenantID: 1, BoxID: 1, CallerIDNumber: "+15125559001", CallerIDName: "Guest",
		Duration: 14, RecordedAt: time.Date(2026, 12, 23, 18, 0, 0, 0, time.UTC), ChannelUUID: "call-1"}
	db.Create(m)

	publishMessage(db, "https://pbx.example.com/", box, "Front desk", m, "") // nobody subscribed
	var n int64
	db.Model(&models.EventOutbox{}).Count(&n)
	if n != 0 {
		t.Fatal("queued without a subscriber")
	}
	db.Create(&models.EventSubscription{TenantID: 1, ConnectorID: 1, Events: []string{"voicemail.*"}, ExternalCallsOnly: true, Enabled: true})
	publishMessage(db, "https://pbx.example.com/", box, "Front desk", m, "1001")
	var row models.EventOutbox
	db.First(&row)
	var env struct {
		Type string
		Data messageEvent
	}
	json.Unmarshal([]byte(row.Envelope), &env)
	d := env.Data
	if env.Type != "voicemail.received" || d.MessageID != m.UUID.String() || d.Mailbox != "1003" || d.MailboxName != "Front desk" ||
		d.From != "+15125559001" || d.FromName != "Guest" || d.Duration != 14 || d.CallID != "call-1" || d.ForwardedFrom != "1001" ||
		d.AudioURL != "https://pbx.example.com/api/v1/voicemails/"+m.UUID.String()+"/audio" {
		t.Fatalf("event %+v", env)
	}
}
