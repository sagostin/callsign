package messaging

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"callsign/config"
	"callsign/models"
)

// A Telnyx connector built from its own (encrypted) credentials sends
// to its Base URL with its key, and records each step of the message.
func TestConnectorFromDB(t *testing.T) {
	t.Setenv("ENCRYPTION_KEY", "k3y-for-tests")
	t.Setenv("ENCRYPTION_SALT", "salt-for-tests")
	var gotAuth, gotProfile string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		var body map[string]interface{}
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &body)
		gotProfile, _ = body["messaging_profile_id"].(string)
		w.Write([]byte(`{"data":{"id":"carrier-1"}}`))
	}))
	defer srv.Close()

	db := testDB(t)
	db.AutoMigrate(&models.MessageEvent{})
	sealed := models.SealSecret("KEY-from-db")
	if !strings.HasPrefix(sealed, "enc:") {
		t.Fatal("key not sealed")
	}
	conn := models.MessagingProvider{Name: "C", Type: "telnyx", Enabled: true, APIKeyEncrypted: sealed, MessagingProfileID: "prof-db", BaseURL: srv.URL + "/v2/"}
	db.Create(&conn)
	off := models.MessagingProvider{Name: "Off", Type: "telnyx", APIKeyEncrypted: sealed}
	db.Create(&off)
	db.Model(&off).Update("enabled", false)
	nokey := models.MessagingProvider{Name: "NoKey", Type: "telnyx", Enabled: true, TenantID: ptr(uint(1))}
	db.Create(&nokey)

	m := &Manager{DB: db, Config: &config.Config{TelnyxAPIKey: "ENV-KEY"}, Queue: NewQueueWorker(db, nil)}
	m.Reload()
	if _, ok := m.GetProvider(conn.ID); !ok {
		t.Fatal("connector not loaded")
	}
	if _, ok := m.GetProvider(off.ID); ok {
		t.Fatal("disabled connector loaded")
	}
	if _, ok := m.GetProvider(nokey.ID); ok {
		t.Fatal("a tenant connector without a key borrowed the server's")
	}

	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	db.Create(&models.Destination{TenantID: 1, DestinationNumber: "+15550001111", SMSEnabled: true, SMSProviderID: &conn.ID})
	if err := m.Send(Outbound{TenantID: 1, From: "+15550001111", To: "+15559990000", Body: "hi"}); err != nil {
		t.Fatal(err)
	}
	m.Queue.processBatch(context.Background())
	if gotAuth != "Bearer KEY-from-db" || gotProfile != "prof-db" {
		t.Fatalf("sent with %q / %q", gotAuth, gotProfile)
	}
	var item models.MessageQueueItem
	db.First(&item)
	if item.Status != "sent" || item.ProviderMessageID != "carrier-1" {
		t.Fatalf("item %+v", item)
	}
	// A report from another connector with the same carrier ID is not
	// this message's.
	m.HandleStatusUpdate(off.ID, &StatusUpdate{MessageID: "carrier-1", Status: "failed"})
	m.HandleStatusUpdate(conn.ID, &StatusUpdate{MessageID: "carrier-1", Status: "delivered"})
	m.HandleStatusUpdate(conn.ID, &StatusUpdate{MessageID: "carrier-1", Status: "sent"})
	db.First(&item, item.ID)
	if item.Status != "delivered" {
		t.Fatalf("status %s", item.Status)
	}
	var events []models.MessageEvent
	db.Where("queue_item_id = ?", item.ID).Order("id").Find(&events)
	var kinds []string
	for _, e := range events {
		s := e.Kind + ":" + e.Status
		if e.Kind == "status" && !e.Applied {
			s += "(not applied)"
		}
		kinds = append(kinds, s)
	}
	if strings.Join(kinds, " ") != "accepted:pending attempt:sent status:delivered status:sent(not applied)" {
		t.Fatalf("events: %v", kinds)
	}
}

func TestConnectorChoice(t *testing.T) {
	db := testDB(t)
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	db.Create(&models.Tenant{ID: 2, Name: "U", Domain: "u.test", Enabled: true})
	sysA := models.MessagingProvider{Name: "A", Type: "fake", Enabled: true, Priority: 5}
	sysB := models.MessagingProvider{Name: "B", Type: "fake", Enabled: true, Priority: 1}
	other := models.MessagingProvider{Name: "Other tenant", Type: "fake", Enabled: true, TenantID: ptr(uint(2))}
	own := models.MessagingProvider{Name: "Own", Type: "fake", Enabled: true, TenantID: ptr(uint(1)), Priority: 9}
	for _, c := range []*models.MessagingProvider{&sysA, &sysB, &other, &own} {
		db.Create(c)
	}
	loaded := map[uint]SMSProvider{sysA.ID: &fakeProvider{}, sysB.ID: &fakeProvider{}, other.ID: &fakeProvider{}}
	m := &Manager{DB: db, Config: &config.Config{}, Queue: NewQueueWorker(db, loaded)}
	plain := models.Destination{TenantID: 1, DestinationNumber: "+15550000001", SMSEnabled: true}
	named := models.Destination{TenantID: 1, DestinationNumber: "+15550000002", SMSEnabled: true, SMSProviderID: &sysA.ID}
	stolen := models.Destination{TenantID: 1, DestinationNumber: "+15550000003", SMSEnabled: true, SMSProviderID: &other.ID}
	for _, d := range []*models.Destination{&plain, &named, &stolen} {
		db.Create(d)
	}

	// The tenant's own connector isn't loaded (no key): the system default
	// (lowest priority) sends.
	if _, id, err := m.SenderNumber(1, "+15550000001"); err != nil || id != sysB.ID {
		t.Fatalf("default: %d %v", id, err)
	}
	if DefaultConnector(db).ID != sysB.ID {
		t.Fatal("default connector")
	}
	loaded[own.ID] = &fakeProvider{}
	m.Queue.SetProviders(loaded)
	if _, id, _ := m.SenderNumber(1, "+15550000001"); id != own.ID {
		t.Fatalf("tenant connector first: %d", id)
	}
	if _, id, _ := m.SenderNumber(1, "+15550000002"); id != sysA.ID {
		t.Fatalf("number's own connector: %d", id)
	}
	if _, _, err := m.SenderNumber(1, "+15550000003"); !errors.Is(err, ErrNoConnector) {
		t.Fatalf("used another tenant's connector: %v", err)
	}
	m.Queue.SetProviders(map[uint]SMSProvider{})
	if err := m.Send(Outbound{TenantID: 1, From: "+15550000001", To: "+15559990000", Body: "x"}); !errors.Is(err, ErrNoConnector) {
		t.Fatalf("queued with no connector: %v", err)
	}
	var n int64
	db.Model(&models.MessageQueueItem{}).Count(&n)
	if n != 0 {
		t.Fatal("a send with no connector was queued")
	}

	// Inbound through a tenant connector for another tenant's number.
	db.Create(&models.Destination{TenantID: 2, DestinationNumber: "+15550000009", SMSEnabled: true, SMSMode: "shared"})
	if _, err := m.HandleInbound(&own, &InboundMessage{MessageID: "x1", From: "+15551112222", To: "+15550000009", Body: "hi"}); !errors.Is(err, ErrWrongTenant) {
		t.Fatalf("wrong tenant: %v", err)
	}
}

func TestNumberSync(t *testing.T) {
	db := testDB(t)
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	db.Create(&models.Tenant{ID: 2, Name: "U", Domain: "u.test", Enabled: true})
	for in, want := range map[string]string{"+44 20 7946 0000": "+442079460000", "(555) 000-1111": "+15550001111", "15550001111": "+15550001111"} {
		if got, err := SystemE164(in); err != nil || got != want {
			t.Fatalf("%s: %s %v", in, got, err)
		}
	}
	if _, err := SystemE164("0207946000"); err == nil {
		t.Fatal("a national number without a country was accepted")
	}

	// Given to tenant 1, which has the DID stored as 10 digits.
	db.Create(&models.Destination{TenantID: 1, DestinationNumber: "5550001111", DestinationType: "extension", Enabled: true})
	n := models.MessagingNumber{PhoneNumber: "+15550001111", ProviderID: 7, TenantID: ptr(uint(1)), SMSEnabled: true, Enabled: true}
	if err := SyncNumber(db, nil, &n); err != nil {
		t.Fatal(err)
	}
	var d models.Destination
	db.Where("tenant_id = 1").First(&d)
	if !d.SMSEnabled || d.SMSMode != "shared" || d.SMSProviderID == nil || *d.SMSProviderID != 7 || !d.Enabled {
		t.Fatalf("DID: %+v", d)
	}

	// Another tenant can't be given it.
	if err := CheckNumber(db, &models.MessagingNumber{PhoneNumber: "+15550001111", TenantID: ptr(uint(2))}); !errors.Is(err, ErrNumberTaken) {
		t.Fatalf("taken: %v", err)
	}

	// Moved to tenant 2 (no DID there): tenant 1 loses SMS, tenant 2
	// gets an SMS-only DID that doesn't take calls.
	before := n
	db.Delete(&models.Destination{}, d.ID) // tenant 1 gave up the DID too
	n.TenantID = ptr(uint(2))
	n.PhoneNumber = "+15550002222"
	n.Description = "Front desk"
	if err := SyncNumber(db, &before, &n); err != nil {
		t.Fatal(err)
	}
	var d2 models.Destination
	db.Where("tenant_id = 2").First(&d2)
	if d2.DestinationNumber != "+15550002222" || !d2.SMSEnabled || d2.Enabled || d2.Description != "Front desk" {
		t.Fatalf("new DID: %+v", d2)
	}

	// Deleted: SMS off on the DID.
	if err := SyncNumber(db, &n, nil); err != nil {
		t.Fatal(err)
	}
	db.First(&d2, d2.ID)
	if d2.SMSEnabled || d2.SMSProviderID != nil || d2.SMSMode != "disabled" {
		t.Fatalf("after delete: %+v", d2)
	}
}

func ptr[T any](v T) *T { return &v }
