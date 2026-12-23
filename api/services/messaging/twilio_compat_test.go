package messaging

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"callsign/config"
	"callsign/models"
	"callsign/utils/egress"

	"github.com/google/uuid"
)

// The worked example from the carrier's webhook security documentation.
func TestTwilioSignatureVector(t *testing.T) {
	form := url.Values{
		"CallSid": {"CA1234567890ABCDE"}, "Caller": {"+12349013030"}, "Digits": {"1234"},
		"From": {"+12349013030"}, "To": {"+18005551212"},
	}
	got := twilioSignature("12345", "https://mycompany.com/myapp.php?foo=1&bar=2", form)
	if got != "0/KCTR6DLpKmkAf8muzZqo1nDgQ=" {
		t.Fatalf("signature %s", got)
	}
}

type fakeCarrier struct {
	mu     sync.Mutex
	forms  []url.Values
	paths  []string
	auths  []string
	status int
	answer string
}

func (f *fakeCarrier) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	form, _ := url.ParseQuery(string(body))
	user, pass, _ := r.BasicAuth()
	f.mu.Lock()
	f.forms, f.paths, f.auths = append(f.forms, form), append(f.paths, r.URL.Path), append(f.auths, user+":"+pass)
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(f.status)
	w.Write([]byte(f.answer))
}

func twilioConn(t *testing.T, base string, cfg *config.Config) *TwilioCompat {
	t.Helper()
	c := &models.MessagingProvider{UUID: uuid.MustParse("7a1c0000-0000-4000-8000-000000000002"), Type: models.ProviderTwilioCompat,
		Enabled: true, BaseURL: base, AccountSID: "AC123", APISecretEncrypted: models.SealSecret("tok")}
	p, err := newTwilioCompatAdapter(c, cfg)
	if err != nil {
		t.Fatal(err)
	}
	return p.(*TwilioCompat)
}

func TestTwilioCompatSend(t *testing.T) {
	egress.SetAllowedCIDRs([]string{"127.0.0.0/8", "::1/128"})
	t.Cleanup(func() { egress.SetAllowedCIDRs(nil) })
	f := &fakeCarrier{status: 201, answer: `{"sid":"SM1","status":"queued","num_segments":"2"}`}
	srv := httptest.NewServer(f)
	defer srv.Close()
	a := twilioConn(t, srv.URL+"/api/laml/", &config.Config{PublicURL: "https://pbx.example.com"})

	resp, err := a.SendMMS(context.Background(), SendRequest{From: "+15125550100", To: "+15125559001", Body: "Menu attached",
		MediaURLs: []string{"https://cdn.example.com/a.jpg", "https://cdn.example.com/b.jpg"}})
	if err != nil || resp.MessageID != "SM1" || resp.Segments != 2 {
		t.Fatalf("send: %+v %v", resp, err)
	}
	form := f.forms[0]
	if f.paths[0] != "/api/laml/2010-04-01/Accounts/AC123/Messages.json" || f.auths[0] != "AC123:tok" ||
		form.Get("From") != "+15125550100" || form.Get("To") != "+15125559001" || form.Get("Body") != "Menu attached" ||
		len(form["MediaUrl"]) != 2 ||
		form.Get("StatusCallback") != "https://pbx.example.com/api/webhooks/messaging/7a1c0000-0000-4000-8000-000000000002/status" {
		t.Fatalf("request %s %s %v", f.paths[0], f.auths[0], form)
	}

	cases := []struct {
		status    int
		answer    string
		permanent bool
		msg       string
	}{
		{400, `{"code":21211,"message":"The 'To' number is not a valid phone number.","status":400}`, true, "21211: The 'To' number"},
		{401, `{"code":20003,"message":"Authenticate","status":401}`, true, "20003: Authenticate"},
		{429, `{"code":20429,"message":"Too Many Requests","status":429}`, false, "Too Many Requests"},
		{500, ``, false, "Internal Server Error"},
		{201, `{"status":"queued"}`, false, "no sid"},
		{201, `{"sid":"SM2","num_segments":1}`, false, ""},
	}
	for _, c := range cases {
		f.status, f.answer = c.status, c.answer
		resp, err := a.SendSMS(context.Background(), SendRequest{From: "+15125550100", To: "+15125559001", Body: "x"})
		if c.msg == "" {
			if err != nil || resp.MessageID != "SM2" || resp.Segments != 1 {
				t.Errorf("numeric segments: %+v %v", resp, err)
			}
			continue
		}
		if err == nil || IsPermanent(err) != c.permanent || !strings.Contains(err.Error(), c.msg) {
			t.Errorf("%d %s: %v", c.status, c.answer, err)
		}
	}
	if _, err := newTwilioCompatAdapter(&models.MessagingProvider{APISecretEncrypted: models.SealSecret("tok")}, nil); err == nil {
		t.Fatal("no SID accepted")
	}
	if _, err := newTwilioCompatAdapter(&models.MessagingProvider{AccountSID: "AC1"}, nil); err == nil {
		t.Fatal("no token accepted")
	}
}

func formRequest(path string, form url.Values) *http.Request {
	r := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return r
}

func TestTwilioCompatWebhooks(t *testing.T) {
	a := twilioConn(t, "", &config.Config{PublicURL: "https://pbx.example.com"})
	path := "/api/webhooks/messaging/7a1c0000-0000-4000-8000-000000000002/inbound"
	form := url.Values{"MessageSid": {"SMin1"}, "From": {"+15125559001"}, "To": {"+15125550100"}, "Body": {"Hi there"},
		"NumMedia": {"2"}, "MediaUrl0": {"https://media.example.com/0"}, "MediaUrl1": {"https://media.example.com/1"}, "NumSegments": {"1"}}

	r := formRequest(path, form)
	r.Header.Set("X-Twilio-Signature", twilioSignature("tok", "https://pbx.example.com"+path, form))
	if err := a.VerifyWebhook(r, "tok"); err != nil {
		t.Fatalf("signed: %v", err)
	}
	in, err := a.ParseInboundWebhook(r)
	if err != nil || in.MessageID != "SMin1" || in.From != "+15125559001" || in.To != "+15125550100" || in.Body != "Hi there" || len(in.MediaURLs) != 2 {
		t.Fatalf("inbound %+v %v", in, err)
	}

	// Signed for another URL, another token, a changed field, or not at all.
	for name, r := range map[string]*http.Request{
		"other url": func() *http.Request {
			r := formRequest(path, form)
			r.Header.Set("X-Twilio-Signature", twilioSignature("tok", "https://evil.example.com"+path, form))
			return r
		}(),
		"other token": func() *http.Request {
			r := formRequest(path, form)
			r.Header.Set("X-Twilio-Signature", twilioSignature("nope", "https://pbx.example.com"+path, form))
			return r
		}(),
		"changed": func() *http.Request {
			sig := twilioSignature("tok", "https://pbx.example.com"+path, form)
			changed := url.Values{}
			for k, v := range form {
				changed[k] = v
			}
			changed.Set("Body", "Send money")
			r := formRequest(path, changed)
			r.Header.Set("X-Twilio-Signature", sig)
			return r
		}(),
		"unsigned": formRequest(path, form),
	} {
		if a.VerifyWebhook(r, "tok") == nil {
			t.Errorf("%s accepted", name)
		}
	}

	// Without PUBLIC_URL, the forwarded host and scheme say where it was.
	b := twilioConn(t, "", &config.Config{})
	r = formRequest(path, form)
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("Host", "pbx.internal:8080")
	r.Header.Set("X-Forwarded-Host", "texts.example.com")
	r.Header.Set("X-Twilio-Signature", twilioSignature("tok", "https://texts.example.com"+path, form))
	if err := b.VerifyWebhook(r, "tok"); err != nil {
		t.Fatalf("forwarded: %v", err)
	}

	for _, bad := range []url.Values{{"From": {"+1"}, "To": {"+2"}}, {"MessageSid": {"SM1"}, "To": {"+2"}}} {
		if _, err := a.ParseInboundWebhook(formRequest(path, bad)); err == nil {
			t.Errorf("accepted %v", bad)
		}
	}

	st, err := a.ParseStatusWebhook(formRequest("/status", url.Values{"MessageSid": {"SM1"}, "MessageStatus": {"undelivered"}, "ErrorCode": {"30003"}}))
	if err != nil || st.MessageID != "SM1" || st.Status != models.MsgStatusUndeliverable || st.ErrorCode != "30003" {
		t.Fatalf("status %+v %v", st, err)
	}
	for raw, want := range map[string]string{"sending": "sent", "read": "delivered", "canceled": "failed", "accepted": "queued"} {
		st, _ := a.ParseStatusWebhook(formRequest("/status", url.Values{"MessageSid": {"SM1"}, "MessageStatus": {raw}}))
		if st.Status != want {
			t.Errorf("%s -> %s", raw, st.Status)
		}
	}
	// A status CallSign doesn't track is passed on and ignored, not refused.
	if st, err := a.ParseStatusWebhook(formRequest("/status", url.Values{"MessageSid": {"SM1"}, "MessageStatus": {"receiving"}})); err != nil || models.MsgStatusRank(st.Status) >= 0 {
		t.Fatalf("receiving: %+v %v", st, err)
	}
	if ct, body := a.InboundAck(); ct != "text/xml" || !strings.Contains(string(body), "<Response>") {
		t.Fatal("ack")
	}
}
