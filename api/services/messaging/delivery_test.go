package messaging

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"callsign/config"
	"callsign/models"
	"callsign/services/email"
	"callsign/utils/egress"
)

// smtpSink accepts mail on a local port and keeps each message.
type smtpSink struct {
	mu   sync.Mutex
	msgs []string // "RCPT|data"
	addr string
}

func newSMTPSink(t *testing.T) *smtpSink {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := &smtpSink{addr: l.Addr().String()}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go s.serve(c)
		}
	}()
	return s
}

func (s *smtpSink) serve(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	say := func(l string) { c.Write([]byte(l + "\r\n")) }
	say("220 sink")
	var rcpt string
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.ToUpper(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
			say("250 sink")
		case strings.HasPrefix(cmd, "MAIL"):
			say("250 ok")
		case strings.HasPrefix(cmd, "RCPT"):
			rcpt = strings.TrimSpace(line[strings.Index(line, ":")+1:])
			say("250 ok")
		case cmd == "DATA":
			say("354 go")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil || l == ".\r\n" {
					break
				}
				b.WriteString(l)
			}
			s.mu.Lock()
			s.msgs = append(s.msgs, rcpt+"|"+b.String())
			s.mu.Unlock()
			say("250 queued")
		case cmd == "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

func (s *smtpSink) wait(t *testing.T, n int) []string {
	for i := 0; i < 100; i++ {
		s.mu.Lock()
		got := append([]string(nil), s.msgs...)
		s.mu.Unlock()
		if len(got) >= n {
			return got
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("expected %d emails", n)
	return nil
}

func TestDeliveryModes(t *testing.T) {
	db := testDB(t)
	db.AutoMigrate(&models.EventSubscription{}, &models.EventOutbox{}, &models.EmailTemplate{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	dest := models.Destination{TenantID: 1, DestinationNumber: "+15125550100", SMSEnabled: true, SMSMode: "shared", SMSDelivery: "webhook"}
	db.Create(&dest)

	sink := newSMTPSink(t)
	host, port, _ := net.SplitHostPort(sink.addr)
	m := &Manager{DB: db, Config: &config.Config{},
		Email: email.New(&email.Config{SMTPHost: host, SMTPPort: port, FromAddress: "pbx@t.test", Encryption: "none", Enabled: true})}
	conn := &models.MessagingProvider{ID: 1}
	count := func(model interface{}) int64 {
		var n int64
		db.Model(model).Count(&n)
		return n
	}

	// Integrations only, but nothing subscribed: kept in the inbox.
	if _, err := m.HandleInbound(conn, &InboundMessage{MessageID: "a", From: "+15125559000", To: "+15125550100", Body: "one"}); err != nil {
		t.Fatal(err)
	}
	if count(&models.ChatMessage{}) != 1 {
		t.Fatal("a text with nowhere to go was dropped")
	}

	// With a subscription: handed over, nothing stored.
	db.Create(&models.EventSubscription{TenantID: 1, ConnectorID: 1, Events: []string{"message.received"}, Enabled: true})
	if _, err := m.HandleInbound(conn, &InboundMessage{MessageID: "b", From: "+15125559000", To: "+15125550100", Body: "two"}); err != nil {
		t.Fatal(err)
	}
	if count(&models.ChatMessage{}) != 1 || count(&models.EventOutbox{}) != 1 {
		t.Fatalf("integrations only: %d stored, %d events", count(&models.ChatMessage{}), count(&models.EventOutbox{}))
	}

	// Inbox plus email to two addresses, with a picture attached and an
	// oversized file linked.
	egress.SetAllowedCIDRs([]string{"127.0.0.0/8"})
	t.Cleanup(func() { egress.SetAllowedCIDRs(nil) })
	media := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/big" {
			w.Write(make([]byte, maxEmailEach+10))
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Write([]byte("jpegdata"))
	}))
	defer media.Close()
	db.Model(&dest).Updates(map[string]interface{}{"sms_delivery": "inbox", "sms_email_to": "desk@t.test, night@t.test"})
	if _, err := m.HandleInbound(conn, &InboundMessage{MessageID: "c", From: "+15125559000", To: "+15125550100", Body: "Is the pool open?",
		MediaURLs: []string{media.URL + "/pic", media.URL + "/big"}}); err != nil {
		t.Fatal(err)
	}
	mails := sink.wait(t, 2)
	if !strings.Contains(mails[0], "desk@t.test") || !strings.Contains(mails[1], "night@t.test") {
		t.Fatalf("recipients: %q / %q", mails[0][:40], mails[1][:40])
	}
	body := mails[0]
	if !strings.Contains(body, "Is the pool open?") || !strings.Contains(body, "Text from +15125559000 to +15125550100") ||
		!strings.Contains(body, "1 file is attached") || !strings.Contains(body, media.URL+"/big") || !strings.Contains(body, `filename="media-1.jpg"`) {
		t.Fatalf("email: %s", body)
	}
	var ev models.MessageEvent
	for i := 0; i < 50 && db.Where("kind = ?", models.MsgEventEmail).First(&ev).Error != nil; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if ev.Status != "sent" || ev.ChatMessageID == nil {
		t.Fatalf("email event %+v", ev)
	}
}

func TestParseEmailList(t *testing.T) {
	if got, err := ParseEmailList(" a@x.test; b@x.test\nc@x.test "); err != nil || got != "a@x.test, b@x.test, c@x.test" {
		t.Fatalf("%q %v", got, err)
	}
	for _, bad := range []string{"nope", "Ann <a@x.test>", "a@x.test,b@x.test,c@x.test,d@x.test,e@x.test,f@x.test"} {
		if _, err := ParseEmailList(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if got, _ := ParseEmailList(""); got != "" {
		t.Fatal("empty list")
	}
}

func TestConversationOrder(t *testing.T) {
	db := testDB(t)
	fp := &fakeProvider{}
	w := NewQueueWorker(db, map[uint]SMSProvider{1: fp})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	item := func(to, body string) models.MessageQueueItem {
		it := models.MessageQueueItem{TenantID: 1, ProviderID: 1, FromNumber: "+15125550100", ToNumber: to, Body: body, Status: "pending", MaxAttempts: 3}
		db.Create(&it)
		return it
	}
	// Two conversations interleaved; the first message to A fails once.
	fp.errs = []error{&SendError{Status: 503, Msg: "busy"}}
	a1 := item("+15125559001", "a1")
	b1 := item("+15125559002", "b1")
	a2 := item("+15125559001", "a2")
	b2 := item("+15125559002", "b2")
	w.processBatch(context.Background())
	bodies := func() string {
		var out []string
		for _, s := range fp.sent {
			out = append(out, s.Body)
		}
		return strings.Join(out, " ")
	}
	// One per conversation per round: a1 (failed), b1.
	if bodies() != "a1 b1" {
		t.Fatalf("round 1 sent %q", bodies())
	}
	w.processBatch(context.Background()) // a1 is waiting to retry, so a2 waits; b2 goes
	if bodies() != "a1 b1 b2" {
		t.Fatalf("round 2 sent %q", bodies())
	}
	db.Model(&models.MessageQueueItem{}).Where("id = ?", a1.ID).Update("next_retry_at", time.Now().Add(-time.Second))
	w.processBatch(context.Background())
	w.processBatch(context.Background())
	if bodies() != "a1 b1 b2 a1 a2" {
		t.Fatalf("after the retry sent %q", bodies())
	}

	// A head that fails for good lets the next one go.
	fp.errs = []error{&SendError{Status: 400, Msg: "bad"}}
	c1 := item("+15125559003", "c1")
	item("+15125559003", "c2")
	w.processBatch(context.Background())
	w.processBatch(context.Background())
	var got models.MessageQueueItem
	db.First(&got, c1.ID)
	if got.Status != "failed" || !strings.HasSuffix(bodies(), "c1 c2") {
		t.Fatalf("failed head: %s, sent %q", got.Status, bodies())
	}
	_, _, _ = b1, a2, b2
}
