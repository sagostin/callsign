package messaging

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"callsign/config"
	"callsign/models"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	// SQLite keeps times as text and compares them as text, so stamp
	// them in UTC: a local offset sorts wrong against UTC bounds
	// (Postgres compares instants and doesn't need this).
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Discard, NowFunc: func() time.Time { return time.Now().UTC() }})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Tenant{}, &models.Destination{}, &models.Contact{}, &models.ChatThread{}, &models.ChatMessage{},
		&models.ChatAttachment{}, &models.Message{}, &models.Conversation{}, &models.SMSNumberAssignment{}, &models.MessageQueueItem{},
		&models.InboundReceipt{}, &models.MessageStatusPending{}, &models.MessageEvent{}, &models.MessagingNumber{}, &models.MessagingProvider{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestVerifyTelnyx(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	key := base64.StdEncoding.EncodeToString(pub)
	now := time.Unix(1_800_000_000, 0)
	ts := strconv.FormatInt(now.Unix(), 10)
	body := []byte(`{"data":{"event_type":"message.received"}}`)
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, append([]byte(ts+"|"), body...)))

	if err := verifyTelnyx(body, ts, sig, key, now); err != nil {
		t.Fatalf("good signature: %v", err)
	}
	cases := map[string]error{
		"no key":       verifyTelnyx(body, ts, sig, "", now),
		"bad key":      verifyTelnyx(body, ts, sig, "bm90IGEga2V5", now),
		"no headers":   verifyTelnyx(body, "", "", key, now),
		"changed body": verifyTelnyx(append(body, ' '), ts, sig, key, now),
		"replayed":     verifyTelnyx(body, ts, sig, key, now.Add(6*time.Minute)),
		"future":       verifyTelnyx(body, ts, sig, key, now.Add(-6*time.Minute)),
		"other key": func() error {
			other, _, _ := ed25519.GenerateKey(rand.Reader)
			return verifyTelnyx(body, ts, sig, base64.StdEncoding.EncodeToString(other), now)
		}(),
	}
	for name, err := range cases {
		if err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
}

func TestStatusRulesAndErrors(t *testing.T) {
	for _, c := range []struct {
		from, to string
		ok       bool
	}{
		{"pending", "processing", true}, {"processing", "sent", true}, {"sent", "delivered", true}, {"sent", "failed", true},
		{"retry", "processing", true}, {"delivered", "sent", false}, {"delivered", "failed", false}, {"failed", "delivered", false},
		{"sent", "sent", false}, {"sent", "unknown", false}, {"pending", "delivered", true},
	} {
		if models.MsgStatusAdvances(c.from, c.to) != c.ok {
			t.Fatalf("%s -> %s", c.from, c.to)
		}
	}
	for s, want := range map[string]string{"delivered": "delivered", "delivery_failed": "failed", "sending_failed": "failed", "delivery_unconfirmed": "sent", "x": "unknown"} {
		if mapTelnyxRecipientStatus(s) != want {
			t.Fatalf("%s", s)
		}
	}
	for status, perm := range map[int]bool{400: true, 401: true, 422: true, 408: false, 429: false, 500: false, 503: false} {
		if IsPermanent(&SendError{Status: status}) != perm {
			t.Fatalf("%d", status)
		}
	}
	if IsPermanent(errors.New("dial tcp: timeout")) {
		t.Fatal("network errors are worth retrying")
	}
	got := strings.Join(NumberCandidates("+1 (555) 000-1111"), ",")
	for _, want := range []string{"+15550001111", "15550001111", "5550001111"} {
		if !strings.Contains(got, want) {
			t.Fatalf("candidates %s lack %s", got, want)
		}
	}
}

// fakeProvider records sends and answers with the next error, if any.
type fakeProvider struct {
	sent []SendRequest
	errs []error
	n    int
}

func (f *fakeProvider) Name() string { return "fake" }
func (f *fakeProvider) SendSMS(ctx context.Context, r SendRequest) (*SendResponse, error) {
	f.sent = append(f.sent, r)
	if len(f.errs) > 0 {
		e := f.errs[0]
		f.errs = f.errs[1:]
		if e != nil {
			return nil, e
		}
	}
	f.n++
	return &SendResponse{MessageID: "msg-" + strconv.Itoa(f.n)}, nil
}
func (f *fakeProvider) SendMMS(ctx context.Context, r SendRequest) (*SendResponse, error) {
	return f.SendSMS(ctx, r)
}
func (f *fakeProvider) ParseInboundWebhook(*http.Request) (*InboundMessage, error) { return nil, nil }
func (f *fakeProvider) ParseStatusWebhook(*http.Request) (*StatusUpdate, error)    { return nil, nil }
func (f *fakeProvider) VerifyWebhook(*http.Request, string) error                  { return nil }

func TestQueueLeasesAndStatuses(t *testing.T) {
	db := testDB(t)
	fp := &fakeProvider{}
	w := NewQueueWorker(db, map[uint]SMSProvider{1: fp})
	m := &Manager{DB: db, Config: &config.Config{}, Queue: w}
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	db.Create(&models.Tenant{ID: 2, Name: "U", Domain: "u.test", Enabled: true})
	db.Create(&models.MessagingProvider{ID: 1, Name: "C", Type: "fake", Enabled: true})
	provID := uint(1)
	db.Create(&models.Destination{TenantID: 1, DestinationNumber: "+15550001111", SMSEnabled: true, SMSProviderID: &provID})
	db.Create(&models.Destination{TenantID: 2, DestinationNumber: "+15550002222", SMSEnabled: true, SMSProviderID: &provID})

	// Sends only from the tenant's own numbers.
	if err := m.Send(Outbound{TenantID: 1, From: "+15550002222", To: "5559990000", Body: "x"}); !errors.Is(err, ErrNotTenantNumber) {
		t.Fatalf("sent from another tenant's number: %v", err)
	}
	msg := models.Message{TenantID: 1, Direction: "outbound", From: "+15550001111", To: "+15559990000", Body: "hello", Status: "pending"}
	db.Create(&msg)
	if err := m.Send(Outbound{TenantID: 1, From: "5550001111", To: "555 999 0000", Body: "hello", MessageID: &msg.ID}); err != nil {
		t.Fatal(err)
	}
	var item models.MessageQueueItem
	db.First(&item)
	if item.FromNumber != "+15550001111" || item.ToNumber != "+15559990000" || item.ProviderID != 1 {
		t.Fatalf("queued: %+v", item)
	}

	// Two workers see the same item; only one claims it.
	now := time.Now()
	a, b := item, item
	if !w.claim(&a, now) || w.claim(&b, now) {
		t.Fatal("both workers claimed the item")
	}

	// A delivery report that beats the send's ID is held, then applied.
	if err := m.HandleStatusUpdate(1, &StatusUpdate{MessageID: "msg-1", Status: "delivered"}); err != nil {
		t.Fatal(err)
	}
	w.processItem(context.Background(), a)
	db.First(&item, item.ID)
	var got models.Message
	db.First(&got, msg.ID)
	if item.Status != "delivered" || got.Status != "delivered" || got.DeliveredAt == nil || got.Body != "hello" {
		t.Fatalf("after send: item %s message %s %q", item.Status, got.Status, got.Body)
	}
	var held int64
	db.Model(&models.MessageStatusPending{}).Count(&held)
	if held != 0 {
		t.Fatal("held report kept after use")
	}
	// A late "sent" doesn't undo "delivered".
	m.HandleStatusUpdate(1, &StatusUpdate{MessageID: "msg-1", Status: "sent"})
	db.First(&got, msg.ID)
	if got.Status != "delivered" {
		t.Fatalf("went back to %s", got.Status)
	}

	// A refusal (4xx) fails at once; a server error is retried.
	fp.errs = []error{&SendError{Status: 400, Msg: "bad number"}}
	refused := models.MessageQueueItem{TenantID: 1, ProviderID: 1, FromNumber: "+15550001111", ToNumber: "+1", Status: "pending", MaxAttempts: 3}
	db.Create(&refused)
	w.processBatch(context.Background())
	db.First(&refused, refused.ID)
	if refused.Status != "failed" || refused.Attempts != 1 {
		t.Fatalf("refused: %s after %d", refused.Status, refused.Attempts)
	}
	fp.errs = []error{&SendError{Status: 503, Msg: "busy"}}
	busy := models.MessageQueueItem{TenantID: 1, ProviderID: 1, FromNumber: "+15550001111", ToNumber: "+15559990001", Status: "pending", MaxAttempts: 3}
	db.Create(&busy)
	w.processBatch(context.Background())
	db.First(&busy, busy.ID)
	if busy.Status != "retry" || busy.NextRetryAt == nil || busy.ClaimedUntil != nil {
		t.Fatalf("busy: %+v", busy)
	}

	// A send abandoned mid-way is taken again after its lease; on the last
	// attempt it fails instead of hanging.
	past := time.Now().Add(-time.Hour)
	stuck := models.MessageQueueItem{TenantID: 1, ProviderID: 1, FromNumber: "+15550001111", ToNumber: "+15559990002", Status: "processing", Attempts: 1, MaxAttempts: 3, ClaimedUntil: &past}
	dead := models.MessageQueueItem{TenantID: 1, ProviderID: 1, FromNumber: "+15550001111", ToNumber: "+15559990003", Status: "processing", Attempts: 3, MaxAttempts: 3, ClaimedUntil: &past}
	db.Create(&stuck)
	db.Create(&dead)
	w.processBatch(context.Background())
	db.First(&stuck, stuck.ID)
	db.First(&dead, dead.ID)
	if stuck.Status != "sent" || stuck.Attempts != 2 || dead.Status != "failed" {
		t.Fatalf("stuck %s/%d, dead %s", stuck.Status, stuck.Attempts, dead.Status)
	}
}

func TestInboundOnce(t *testing.T) {
	t.Setenv("ENCRYPTION_KEY", "k3y-for-tests")
	t.Setenv("ENCRYPTION_SALT", "salt-for-tests")
	db := testDB(t)
	m := &Manager{DB: db, Config: &config.Config{}}
	conn := &models.MessagingProvider{ID: 1, Type: "telnyx"}
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	// Stored without +1: still found.
	dest := models.Destination{TenantID: 1, DestinationNumber: "5550001111", SMSEnabled: true, SMSMode: "dedicated"}
	db.Create(&dest)
	db.Create(&models.SMSNumberAssignment{TenantID: 1, DestinationID: dest.ID, ExtensionID: 7, Enabled: true})

	in := &InboundMessage{MessageID: "in-1", From: "+15559990000", To: "+15550001111", Body: "Hi there"}
	if dup, err := m.HandleInbound(conn, in); err != nil || dup {
		t.Fatalf("first: %v %v", dup, err)
	}
	if dup, err := m.HandleInbound(conn, in); err != nil || !dup {
		t.Fatalf("retry: %v %v", dup, err)
	}
	var msgs []models.ChatMessage
	db.Find(&msgs)
	var thread models.ChatThread
	db.First(&thread)
	if len(msgs) != 1 || msgs[0].Body != "Hi there" || thread.RemoteNumber != "+15559990000" || thread.LocalNumber != "5550001111" ||
		msgs[0].ThreadID != thread.ID || !strings.HasPrefix(msgs[0].BodyEncrypted, "enc:") {
		t.Fatalf("stored: %+v in %+v", msgs, thread)
	}
	var raw string
	db.Raw("SELECT body_encrypted FROM chat_messages").Scan(&raw)
	if strings.Contains(raw, "Hi there") {
		t.Fatal("body stored in plain text despite a key")
	}

	// A number that isn't ours: no receipt kept, so nothing is swallowed.
	if _, err := m.HandleInbound(conn, &InboundMessage{MessageID: "in-2", From: "+15559990000", To: "+15558887777", Body: "x"}); !errors.Is(err, ErrNoDestination) {
		t.Fatalf("unknown number: %v", err)
	}
	var receipts int64
	db.Model(&models.InboundReceipt{}).Count(&receipts)
	if receipts != 1 {
		t.Fatalf("receipts %d", receipts)
	}
}
