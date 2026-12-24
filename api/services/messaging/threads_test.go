package messaging

import (
	"testing"

	"callsign/config"
	"callsign/models"
)

// Shared and personal numbers file texts the same way: one thread per
// outside person, found again however the carrier writes the number and
// after the number changes mode. A personal number needs its owner.
func TestOneThreadPerPerson(t *testing.T) {
	db := testDB(t)
	db.AutoMigrate(&models.EventSubscription{}, &models.EventOutbox{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	dest := models.Destination{TenantID: 1, DestinationNumber: "+15125550101", SMSEnabled: true, SMSMode: "dedicated"}
	db.Create(&dest)
	m := &Manager{DB: db, Config: &config.Config{}}

	if err := m.RouteInboundSMS("+15125550101", "+15125559001", "hi", nil); err == nil {
		t.Fatal("a personal number with no owner took a text")
	}
	db.Create(&models.SMSNumberAssignment{TenantID: 1, DestinationID: dest.ID, ExtensionID: 9, Enabled: true})
	for _, to := range []string{"+15125550101", "15125550101", "5125550101"} {
		if err := m.RouteInboundSMS(to, "+15125559001", "hi", []string{}); err != nil {
			t.Fatal(err)
		}
	}
	db.Model(&dest).Update("sms_mode", "shared")
	if err := m.RouteInboundSMS("+15125550101", "+15125559001", "now shared", nil); err != nil {
		t.Fatal(err)
	}
	if err := m.RouteInboundSMS("+15125550101", "+15125559002", "someone else", nil); err != nil {
		t.Fatal(err)
	}

	var threads []models.ChatThread
	db.Order("id").Find(&threads)
	if len(threads) != 2 || threads[0].LocalNumber != "+15125550101" || threads[0].RemoteNumber != "+15125559001" || threads[0].Channel != models.ChannelSMS {
		t.Fatalf("threads: %+v", threads)
	}
	var n int64
	db.Model(&models.ChatMessage{}).Where("thread_id = ? AND sender_type = ?", threads[0].ID, "contact").Count(&n)
	if n != 4 {
		t.Fatalf("messages in the first thread: %d", n)
	}
	// Resolved threads reopen on a new text.
	db.Model(&threads[1]).Update("status", "resolved")
	m.RouteInboundSMS("+15125550101", "+15125559002", "again", nil)
	db.First(&threads[1], threads[1].ID)
	if threads[1].Status != "open" {
		t.Fatalf("status: %s", threads[1].Status)
	}

	// Starting a conversation from the number joins the same thread.
	got, err := m.TextThread(1, &dest, "(512) 555-9001")
	if err != nil || got.ID != threads[0].ID {
		t.Fatalf("TextThread: %+v %v", got, err)
	}
}
