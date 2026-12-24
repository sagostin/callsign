package messaging

import (
	"testing"

	"callsign/config"
	"callsign/models"
)

type fakeInbox struct {
	calls []struct {
		tenant  uint
		members []uint
		kind    string
	}
}

func (f *fakeInbox) NotifyInbox(tenantID uint, members []uint, kind string, data map[string]interface{}) {
	f.calls = append(f.calls, struct {
		tenant  uint
		members []uint
		kind    string
	}{tenantID, members, kind})
}

// An inbound text's live update goes to the number's members (and the
// tenant's admins, which the notifier adds), however the carrier wrote
// the number.
func TestInboundNotifiesTheAudience(t *testing.T) {
	db := testDB(t)
	db.AutoMigrate(&models.EventSubscription{}, &models.EventOutbox{}, &models.SMSNumberAssignment{}, &models.Conversation{}, &models.Message{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	shared := models.Destination{TenantID: 1, DestinationNumber: "+15125550100", SMSEnabled: true, SMSMode: "shared"}
	personal := models.Destination{TenantID: 1, DestinationNumber: "+15125550101", SMSEnabled: true, SMSMode: "dedicated"}
	db.Create(&shared)
	db.Create(&personal)
	for _, a := range []models.SMSNumberAssignment{{TenantID: 1, DestinationID: shared.ID, ExtensionID: 7, Enabled: true},
		{TenantID: 1, DestinationID: shared.ID, ExtensionID: 3, Enabled: true}, {TenantID: 1, DestinationID: personal.ID, ExtensionID: 9, Enabled: true}} {
		db.Create(&a)
	}
	inbox := &fakeInbox{}
	m := &Manager{DB: db, Config: &config.Config{}, Inbox: inbox}
	if err := m.RouteInboundSMS("15125550100", "+15125559001", "hi", nil); err != nil {
		t.Fatal(err)
	}
	if err := m.RouteInboundSMS("+15125550101", "+15125559002", "hi", nil); err != nil {
		t.Fatal(err)
	}
	if len(inbox.calls) != 2 || inbox.calls[0].kind != "new_message" || len(inbox.calls[0].members) != 2 ||
		inbox.calls[0].members[0] != 3 || inbox.calls[1].members[0] != 9 || len(inbox.calls[1].members) != 1 {
		t.Fatalf("calls: %+v", inbox.calls)
	}
	if !CanSee(db, Viewer{ExtensionID: 7}, 1, "5125550100") || CanSee(db, Viewer{ExtensionID: 7}, 1, "+15125550101") ||
		!CanSee(db, Viewer{Admin: true}, 1, "+15125550101") || CanSee(db, Viewer{}, 1, "+15125550100") {
		t.Fatal("CanSee")
	}
}
