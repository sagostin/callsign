package events

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"callsign/models"
	"callsign/utils/egress"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	// SQLite keeps times as text and compares them as text: stamp them
	// in UTC, as the queries' bounds are (Postgres compares instants).
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Discard, NowFunc: func() time.Time { return time.Now().UTC() }})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Tenant{}, &models.Connector{}, &models.EventSubscription{}, &models.EventOutbox{}, &models.EventDelivery{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	db.Create(&models.Tenant{ID: 2, Name: "U", Domain: "u.test", Enabled: true})
	return db
}

// receiver records requests and answers with the next status.
type receiver struct {
	mu       sync.Mutex
	reqs     []*http.Request
	bodies   []string
	statuses []int
}

func (r *receiver) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	b, _ := io.ReadAll(req.Body)
	r.reqs = append(r.reqs, req)
	r.bodies = append(r.bodies, string(b))
	code := 200
	if len(r.statuses) > 0 {
		code, r.statuses = r.statuses[0], r.statuses[1:]
	}
	w.WriteHeader(code)
	w.Write([]byte("thanks"))
}

func setup(t *testing.T) (*gorm.DB, *receiver, *httptest.Server, *Worker, *time.Time) {
	egress.SetAllowedCIDRs([]string{"127.0.0.0/8"})
	t.Cleanup(func() { egress.SetAllowedCIDRs(nil) })
	db := testDB(t)
	rcv := &receiver{}
	srv := httptest.NewServer(rcv)
	t.Cleanup(srv.Close)
	now := time.Now()
	w := NewWorker(db)
	w.Now = func() time.Time { return now }
	return db, rcv, srv, w, &now
}

func verify(secret, header, body string) bool {
	var ts string
	var sigs []string
	for _, p := range strings.Split(header, ",") {
		if v, ok := strings.CutPrefix(p, "t="); ok {
			ts = v
		} else if v, ok := strings.CutPrefix(p, "v1="); ok {
			sigs = append(sigs, v)
		}
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + "." + body))
	want := hex.EncodeToString(mac.Sum(nil))
	for _, s := range sigs {
		if hmac.Equal([]byte(s), []byte(want)) {
			return true
		}
	}
	return false
}

func TestPublishAndDeliver(t *testing.T) {
	db, rcv, srv, w, now := setup(t)
	secret := NewSigningSecret()
	conn := models.Connector{TenantID: 1, Name: "CRM", URL: srv.URL + "/hooks", AuthType: "bearer",
		AuthSecretEnc: "tok-123", SigningSecretEnc: secret, TimeoutMS: 2000, Enabled: true}
	db.Create(&conn)

	// No subscription: nothing is kept.
	Publish(db, 1, MessageReceived, map[string]string{"text": "x"}, Options{})
	var n int64
	db.Model(&models.EventOutbox{}).Count(&n)
	if n != 0 {
		t.Fatal("an event with no subscriber was kept")
	}

	all := models.EventSubscription{TenantID: 1, ConnectorID: conn.ID, Path: "/sms", Events: []string{"message.*"}, Enabled: true}
	front := models.EventSubscription{TenantID: 1, ConnectorID: conn.ID, Events: []string{MessageReceived}, Numbers: []string{"+15550001111"}, Enabled: true}
	other := models.EventSubscription{TenantID: 2, ConnectorID: conn.ID, Events: []string{"*"}, Enabled: true}
	for _, s := range []*models.EventSubscription{&all, &front, &other} {
		db.Create(s)
	}
	Publish(db, 1, MessageReceived, map[string]string{"text": "hi"}, Options{OrderKey: "message:a", Numbers: []string{"+15550002222"}})
	Publish(db, 1, MessageReceived, map[string]string{"text": "front"}, Options{OrderKey: "message:b", Numbers: []string{"+15550001111"}})
	w.Tick(context.Background())

	var ds []models.EventDelivery
	db.Order("id").Find(&ds)
	if len(ds) != 3 { // a → all; b → all and front; nothing for tenant 2
		t.Fatalf("deliveries %d", len(ds))
	}
	for _, d := range ds {
		if d.Status != models.DeliveryDelivered {
			t.Fatalf("delivery %d: %s %s", d.ID, d.Status, d.LastError)
		}
	}
	r := rcv.reqs[0]
	if r.URL.Path != "/hooks/sms" || r.Header.Get("Authorization") != "Bearer tok-123" || r.Header.Get("CallSign-Event-Type") != MessageReceived ||
		r.Header.Get("Idempotency-Key") != r.Header.Get("CallSign-Event-Id") || !verify(secret, r.Header.Get(SignatureHeader), rcv.bodies[0]) {
		t.Fatalf("request: %s %v", r.URL.Path, r.Header)
	}
	var env Envelope
	json.Unmarshal([]byte(rcv.bodies[0]), &env)
	if env.Type != MessageReceived || env.Tenant.Domain != "t.test" || env.Sequence != 1 || !strings.HasPrefix(env.ID, "evt_") {
		t.Fatalf("envelope %+v", env)
	}

	// Rotation: both secrets sign until the old one expires.
	newSecret := NewSigningSecret()
	until := now.Add(time.Hour)
	db.Model(&conn).Updates(map[string]interface{}{"prev_signing_secret_enc": secret, "signing_secret_enc": newSecret, "prev_secret_until": until})
	Publish(db, 1, MessageSent, map[string]string{}, Options{})
	w.Tick(context.Background())
	last := len(rcv.reqs) - 1
	h := rcv.reqs[last].Header.Get(SignatureHeader)
	if !verify(secret, h, rcv.bodies[last]) || !verify(newSecret, h, rcv.bodies[last]) {
		t.Fatalf("rotation signature %s", h)
	}
}

func TestRetriesOrderingAndDeadLetters(t *testing.T) {
	db, rcv, srv, w, now := setup(t)
	conn := models.Connector{TenantID: 1, Name: "App", URL: srv.URL, SigningSecretEnc: "s", TimeoutMS: 2000, Enabled: true}
	db.Create(&conn)
	sub := models.EventSubscription{TenantID: 1, ConnectorID: conn.ID, Events: []string{"*"}, Enabled: true}
	db.Create(&sub)

	// A message's events go in order: the second waits while the first
	// is retried.
	rcv.statuses = []int{503}
	Publish(db, 1, MessageSent, map[string]string{"n": "1"}, Options{OrderKey: "message:x"})
	Publish(db, 1, MessageStatus, map[string]string{"n": "2"}, Options{OrderKey: "message:x"})
	Publish(db, 1, MessageReceived, map[string]string{"n": "other"}, Options{OrderKey: "message:y"})
	w.Tick(context.Background())
	var ds []models.EventDelivery
	db.Order("id").Find(&ds)
	if ds[0].Status != models.DeliveryRetry || ds[1].Status != models.DeliveryPending || ds[2].Status != models.DeliveryDelivered {
		t.Fatalf("after the first round: %s %s %s", ds[0].Status, ds[1].Status, ds[2].Status)
	}
	if d := ds[0].NextAttemptAt.Sub(*now); d < 8*time.Second || d > 12*time.Second {
		t.Fatalf("first backoff %v", d)
	}
	*now = now.Add(15 * time.Second)
	w.Tick(context.Background())
	db.Order("id").Find(&ds)
	if ds[0].Status != models.DeliveryDelivered || ds[1].Status != models.DeliveryDelivered || ds[0].Attempts != 2 {
		t.Fatalf("after the retry: %+v", ds[:2])
	}
	var seq []int
	for _, b := range rcv.bodies {
		var e Envelope
		json.Unmarshal([]byte(b), &e)
		if strings.HasPrefix(e.Type, "message.s") {
			seq = append(seq, e.Sequence)
		}
	}
	if fmt.Sprint(seq) != "[1 1 2]" { // the failed try, its retry, then the next
		t.Fatalf("sequence order %v", seq)
	}

	// A refusal (400) is dead at once; it can be sent again with the
	// same event ID.
	rcv.statuses = []int{400}
	Publish(db, 1, MessageSent, map[string]string{}, Options{})
	w.Tick(context.Background())
	var dead models.EventDelivery
	db.Last(&dead)
	if dead.Status != models.DeliveryDead || dead.LastHTTP != 400 {
		t.Fatalf("refused: %+v", dead)
	}
	if Redeliver(db, 2, []uint{dead.ID}) != 0 {
		t.Fatal("another tenant redelivered it")
	}
	if Redeliver(db, 1, []uint{dead.ID}) != 1 {
		t.Fatal("redeliver")
	}
	w.Tick(context.Background())
	db.First(&dead, dead.ID)
	last := rcv.reqs[len(rcv.reqs)-1]
	if dead.Status != models.DeliveryDelivered || last.Header.Get("CallSign-Event-Id") != dead.EventID {
		t.Fatalf("redelivered: %s", dead.Status)
	}

	// Retries stop at the give-up time.
	rcv.statuses = []int{500, 500, 500, 500, 500, 500, 500}
	Publish(db, 1, MessageSent, map[string]string{}, Options{})
	for i := 0; i < 8; i++ {
		w.Tick(context.Background())
		*now = now.Add(7 * time.Hour)
	}
	var expired models.EventDelivery
	db.Last(&expired)
	if expired.Status != models.DeliveryDead || expired.Attempts < 2 {
		t.Fatalf("never gave up: %s after %d", expired.Status, expired.Attempts)
	}

	// 410 turns the subscription off; nothing more is fanned out to it.
	rcv.statuses = []int{410}
	Publish(db, 1, MessageSent, map[string]string{}, Options{})
	w.Tick(context.Background())
	db.First(&sub, sub.ID)
	if sub.Enabled || !strings.Contains(sub.DisabledReason, "410") {
		t.Fatalf("410: %+v", sub)
	}
}

func TestTooManyDeadTurnsOff(t *testing.T) {
	db, rcv, srv, w, _ := setup(t)
	conn := models.Connector{TenantID: 1, Name: "App", URL: srv.URL, SigningSecretEnc: "s", TimeoutMS: 2000, Enabled: true}
	db.Create(&conn)
	sub := models.EventSubscription{TenantID: 1, ConnectorID: conn.ID, Events: []string{"*"}, Enabled: true}
	db.Create(&sub)
	for i := 0; i < MaxConsecutiveDead; i++ {
		rcv.statuses = append(rcv.statuses, 404)
	}
	for i := 0; i < MaxConsecutiveDead; i++ {
		Publish(db, 1, MessageSent, map[string]string{}, Options{})
		w.Tick(context.Background())
	}
	db.First(&sub, sub.ID)
	if sub.Enabled || sub.ConsecutiveDead != MaxConsecutiveDead {
		t.Fatalf("after %d dead: %+v", MaxConsecutiveDead, sub)
	}
}

func TestMatches(t *testing.T) {
	for _, c := range []struct {
		evs []string
		typ string
		ok  bool
	}{
		{[]string{"message.*"}, "message.sent", true}, {[]string{"message.*"}, "messagex.sent", false},
		{[]string{"*"}, "call.ended", true}, {[]string{"message.sent"}, "message.status", false},
	} {
		if Matches(c.evs, c.typ) != c.ok {
			t.Fatalf("%v %s", c.evs, c.typ)
		}
	}
}
