package messaging

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"callsign/config"
	"callsign/models"
	"callsign/services/events"
	"callsign/utils/egress"

	"github.com/google/uuid"
)

const testSecret = "whsec_0123456789abcdef0123456789abcdef"

// gateway is a stand-in for a customer's messaging gateway.
type gateway struct {
	mu     sync.Mutex
	got    []HTTPMessage
	heads  []http.Header
	status int
	answer string
}

func (g *gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var m HTTPMessage
	json.Unmarshal(body, &m)
	g.mu.Lock()
	defer g.mu.Unlock()
	// Check the signature as a gateway would.
	ts, sig := "", ""
	for _, p := range strings.Split(r.Header.Get(events.SignatureHeader), ",") {
		k, v, _ := strings.Cut(p, "=")
		if k == "t" {
			ts = v
		} else if k == "v1" {
			sig = v
		}
	}
	mac := hmac.New(sha256.New, []byte(testSecret))
	mac.Write([]byte(ts + "."))
	mac.Write(body)
	if sig != hex.EncodeToString(mac.Sum(nil)) {
		w.WriteHeader(401)
		return
	}
	g.got = append(g.got, m)
	g.heads = append(g.heads, r.Header.Clone())
	w.WriteHeader(g.status)
	w.Write([]byte(g.answer))
}

func httpConnector(t *testing.T, url string) (*models.MessagingProvider, *CallSignHTTP) {
	t.Helper()
	c := &models.MessagingProvider{ID: 7, UUID: uuid.MustParse("2f6c0000-0000-4000-8000-000000000001"), Type: models.ProviderCallSignHTTP,
		Enabled: true, BaseURL: url, WebhookSecret: models.SealSecret(testSecret), APIKeyEncrypted: models.SealSecret("tok-123")}
	p, err := newCallSignHTTPAdapter(c, &config.Config{PublicURL: "https://pbx.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	return c, p.(*CallSignHTTP)
}

func TestCallSignHTTPSend(t *testing.T) {
	egress.SetAllowedCIDRs([]string{"127.0.0.0/8", "::1/128"})
	t.Cleanup(func() { egress.SetAllowedCIDRs(nil) })
	g := &gateway{status: 200, answer: `{"external_id":"gw-1","status":"queued","segments":2}`}
	srv := httptest.NewServer(g)
	defer srv.Close()
	_, a := httpConnector(t, srv.URL+"/messages")

	resp, err := a.SendMMS(context.Background(), SendRequest{From: "+15125550100", To: "+15125559001", Body: "Your table is ready",
		MediaURLs: []string{"https://cdn.example.com/menu.jpg"}, Ref: "q-1", TenantID: 12})
	if err != nil {
		t.Fatal(err)
	}
	if resp.MessageID != "gw-1" || resp.Segments != 2 {
		t.Fatalf("response %+v", resp)
	}
	m, h := g.got[0], g.heads[0]
	if m.ID != "q-1" || m.Direction != "outbound" || m.From != "+15125550100" || len(m.To) != 1 || m.To[0] != "+15125559001" ||
		m.Text != "Your table is ready" || len(m.Media) != 1 || m.Media[0].URL != "https://cdn.example.com/menu.jpg" ||
		m.Tenant == nil || m.Tenant.ID != 12 || m.Segments != 1 || m.Encoding != "GSM-7" ||
		m.StatusCallback != "https://pbx.example.com/api/webhooks/messaging/2f6c0000-0000-4000-8000-000000000001/status" {
		t.Fatalf("message %+v", m)
	}
	if h.Get("Authorization") != "Bearer tok-123" || h.Get("Idempotency-Key") != "q-1" {
		t.Fatalf("headers %v", h)
	}

	// The gateway's answers decide what happens next.
	cases := []struct {
		status    int
		answer    string
		permanent bool
		msg       string
	}{
		{400, `{"error":{"code":"invalid_number","message":"not a mobile"}}`, true, "invalid_number: not a mobile"},
		{422, ``, true, "Unprocessable Entity"},
		{429, ``, false, "Too Many Requests"},
		{503, `oops`, false, "Service Unavailable"},
		{200, `{"status":"queued"}`, false, "no external_id"},
	}
	for _, c := range cases {
		g.status, g.answer = c.status, c.answer
		_, err := a.SendSMS(context.Background(), SendRequest{From: "+15125550100", To: "+15125559001", Body: "x"})
		if err == nil || IsPermanent(err) != c.permanent || !strings.Contains(err.Error(), c.msg) {
			t.Errorf("%d %s: %v (permanent %v)", c.status, c.answer, err, IsPermanent(err))
		}
	}

	// A private address is refused for good without the allowance (a new
	// adapter: the old one's open connection was made with it).
	egress.SetAllowedCIDRs(nil)
	_, a = httpConnector(t, srv.URL+"/messages")
	if _, err := a.SendSMS(context.Background(), SendRequest{From: "+1", To: "+2", Body: "x"}); !IsPermanent(err) {
		t.Fatalf("private address: %v", err)
	}
}

func signed(t *testing.T, body string, at time.Time, secret string) *http.Request {
	r := httptest.NewRequest("POST", "/inbound", strings.NewReader(body))
	r.Header.Set(events.SignatureHeader, events.Sign(at, []byte(body), secret))
	return r
}

func TestCallSignHTTPWebhooks(t *testing.T) {
	_, a := httpConnector(t, "https://gw.example.com")
	now := time.Now()
	body := `{"external_id":"in-1","from":"+15125559001","to":["+15125550100"],"text":"Hi","media":[{"url":"https://cdn.example.com/a.jpg","content_type":"image/jpeg"}]}`

	if err := a.VerifyWebhook(signed(t, body, now, testSecret), testSecret); err != nil {
		t.Fatalf("good signature: %v", err)
	}
	// During a rotation the sender may sign with two secrets.
	two := httptest.NewRequest("POST", "/inbound", strings.NewReader(body))
	two.Header.Set(events.SignatureHeader, events.Sign(now, []byte(body), "whsec_other", testSecret))
	if err := a.VerifyWebhook(two, testSecret); err != nil {
		t.Fatalf("two signatures: %v", err)
	}
	bad := []*http.Request{
		signed(t, body, now, "whsec_wrong"),
		signed(t, body, now.Add(-6*time.Minute), testSecret),
		httptest.NewRequest("POST", "/inbound", strings.NewReader(body)),
	}
	tampered := signed(t, body, now, testSecret)
	tampered.Body = io.NopCloser(strings.NewReader(strings.Replace(body, "Hi", "Hello", 1)))
	bad = append(bad, tampered)
	wrongBearer := httptest.NewRequest("POST", "/inbound", strings.NewReader(body))
	wrongBearer.Header.Set("Authorization", "Bearer nope")
	bad = append(bad, wrongBearer)
	for i, r := range bad {
		if a.VerifyWebhook(r, testSecret) == nil {
			t.Errorf("bad request %d accepted", i)
		}
	}
	bearer := httptest.NewRequest("POST", "/inbound", strings.NewReader(body))
	bearer.Header.Set("Authorization", "Bearer "+testSecret)
	if err := a.VerifyWebhook(bearer, testSecret); err != nil {
		t.Fatalf("bearer: %v", err)
	}

	// Verification leaves the body for parsing.
	r := signed(t, body, now, testSecret)
	if err := a.VerifyWebhook(r, testSecret); err != nil {
		t.Fatal(err)
	}
	in, err := a.ParseInboundWebhook(r)
	if err != nil || in.MessageID != "in-1" || in.From != "+15125559001" || in.To != "+15125550100" || in.Body != "Hi" ||
		len(in.MediaURLs) != 1 {
		t.Fatalf("inbound %+v %v", in, err)
	}
	group, err := a.ParseInboundWebhook(httptest.NewRequest("POST", "/", strings.NewReader(`{"external_id":"in-3","from":"+15125559001","to":["+15125559777","+15125550100"],"text":"x"}`)))
	if err != nil || len(group.Recipients) != 2 || group.To != "+15125559777" {
		t.Fatalf("group text: %+v %v", group, err)
	}
	single, err := a.ParseInboundWebhook(httptest.NewRequest("POST", "/", strings.NewReader(`{"external_id":"in-2","from":"+1","to":"+15125550100","text":"x"}`)))
	if err != nil || single.To != "+15125550100" {
		t.Fatalf("to as a string: %+v %v", single, err)
	}
	for _, b := range []string{
		`not json`,
		`{"from":"+1","to":"+2","text":"x"}`,
		`{"external_id":"x","to":"+2","text":"x"}`,
		`{"external_id":"x","from":"+1","to":[],"text":"x"}`,
		`{"external_id":"x","from":"+1","to":"+2"}`,
		`{"external_id":"x","from":"+1","to":"+2","media":[{"data":"aGk="}]}`,
	} {
		if _, err := a.ParseInboundWebhook(httptest.NewRequest("POST", "/", strings.NewReader(b))); err == nil {
			t.Errorf("accepted %s", b)
		} else if _, ok := err.(*ErrBadPayload); !ok {
			t.Errorf("%s: %T", b, err)
		}
	}

	st, err := a.ParseStatusWebhook(httptest.NewRequest("POST", "/", strings.NewReader(
		`{"external_id":"gw-1","status":"failed","error":{"code":"30007","message":"filtered"},"at":"2026-12-23T10:00:00Z"}`)))
	if err != nil || st.MessageID != "gw-1" || st.Status != models.MsgStatusFailed || st.ErrorCode != "30007" || st.ErrorMsg != "filtered" {
		t.Fatalf("status %+v %v", st, err)
	}
	if st, _ := a.ParseStatusWebhook(httptest.NewRequest("POST", "/", strings.NewReader(`{"external_id":"gw-1","status":"READ"}`))); st == nil || st.Status != models.MsgStatusDelivered {
		t.Fatalf("read: %+v", st)
	}
	if _, err := a.ParseStatusWebhook(httptest.NewRequest("POST", "/", strings.NewReader(`{"external_id":"gw-1","status":"lost"}`))); err == nil {
		t.Fatal("unknown status accepted")
	}
}

func TestCallSignHTTPNeedsURLAndSecret(t *testing.T) {
	if _, err := newCallSignHTTPAdapter(&models.MessagingProvider{WebhookSecret: models.SealSecret(testSecret)}, nil); err == nil {
		t.Fatal("no URL accepted")
	}
	if _, err := newCallSignHTTPAdapter(&models.MessagingProvider{BaseURL: "https://gw.example.com"}, nil); err == nil {
		t.Fatal("no secret accepted")
	}
}

// End to end through the queue: a send is logged, and the log keeps 100.
func TestConnectorLog(t *testing.T) {
	db := testDB(t)
	db.AutoMigrate(&models.MessagingConnectorLog{}, &models.EventSubscription{}, &models.EventOutbox{})
	fp := &fakeProvider{}
	w := NewQueueWorker(db, map[uint]SMSProvider{1: fp})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	fp.errs = []error{&SendError{Status: 503, Msg: "busy"}}
	db.Create(&models.MessageQueueItem{TenantID: 1, ProviderID: 1, FromNumber: "+15125550100", ToNumber: "+15125559001", Body: "secret plans", Status: "pending", MaxAttempts: 3})
	w.processBatch(context.Background())
	var logs []models.MessagingConnectorLog
	db.Order("id").Find(&logs)
	if len(logs) != 1 || logs[0].OK || logs[0].HTTPStatus != 503 || logs[0].Kind != LogSend || logs[0].To != "+15125559001" ||
		strings.Contains(logs[0].Detail, "secret plans") {
		t.Fatalf("log %+v", logs)
	}
	db.Model(&models.MessageQueueItem{}).Where("1 = 1").Update("next_retry_at", time.Now().Add(-time.Second))
	w.processBatch(context.Background())
	db.Order("id").Find(&logs)
	if len(logs) != 2 || !logs[1].OK || logs[1].HTTPStatus != 200 || logs[1].ExternalID == "" {
		t.Fatalf("log after retry %+v", logs)
	}

	for i := 0; i < 120; i++ {
		LogConnectorRequest(db, models.MessagingConnectorLog{ConnectorID: 1, Kind: LogInbound, ExternalID: strconv.Itoa(i)}, time.Now())
	}
	LogConnectorRequest(db, models.MessagingConnectorLog{ConnectorID: 2, Kind: LogInbound}, time.Now())
	var n1, n2 int64
	db.Model(&models.MessagingConnectorLog{}).Where("connector_id = 1").Count(&n1)
	db.Model(&models.MessagingConnectorLog{}).Where("connector_id = 2").Count(&n2)
	var newest models.MessagingConnectorLog
	db.Where("connector_id = 1").Order("id DESC").First(&newest)
	if n1 != 100 || n2 != 1 || newest.ExternalID != "119" {
		t.Fatalf("kept %d and %d, newest %q", n1, n2, newest.ExternalID)
	}
}
