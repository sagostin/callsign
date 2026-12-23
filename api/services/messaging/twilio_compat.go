package messaging

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"callsign/config"
	"callsign/models"
	"callsign/utils/egress"
)

// The Twilio-compatible connector speaks the 2010-04-01 Messages API
// that several carriers offer (Twilio's own, and others' "compatible"
// endpoints at their own address):
//
//   - Out: a form POST to {base}/2010-04-01/Accounts/{sid}/Messages.json
//     with basic auth (account SID and auth token).
//   - In: the carrier posts form-encoded inbound texts and status
//     callbacks, signed with X-Twilio-Signature: base64 HMAC-SHA1, keyed
//     with the auth token, of the URL it called followed by every form
//     field's name and value, sorted by name.

const twilioAPIBase = "https://api.twilio.com"

func init() {
	RegisterAdapter(models.ProviderTwilioCompat, newTwilioCompatAdapter)
}

// TwilioCompat is the adapter for a twilio_compat connector.
type TwilioCompat struct {
	base       string
	accountSID string
	authToken  string
	statusURL  string
	publicBase string // this server's public URL, for checking signatures
	client     *http.Client
}

func newTwilioCompatAdapter(c *models.MessagingProvider, cfg *config.Config) (SMSProvider, error) {
	if strings.TrimSpace(c.AccountSID) == "" {
		return nil, errors.New("no account SID")
	}
	token := models.OpenSecret(c.APISecretEncrypted)
	if token == "" {
		return nil, errors.New("no auth token")
	}
	a := &TwilioCompat{base: twilioAPIBase, accountSID: strings.TrimSpace(c.AccountSID), authToken: token}
	if c.BaseURL != "" {
		a.base = strings.TrimRight(c.BaseURL, "/")
		// A custom address may be private (a lab or a local gateway):
		// the egress guard decides.
		a.client = egress.Client(30 * time.Second)
	} else {
		a.client = &http.Client{Timeout: 30 * time.Second}
	}
	if cfg != nil && cfg.PublicURL != "" {
		a.publicBase = cfg.PublicURL
		a.statusURL = cfg.PublicURL + "/api/webhooks/messaging/" + c.UUID.String() + "/status"
	}
	return a, nil
}

func (a *TwilioCompat) Name() string { return models.ProviderTwilioCompat }

func (a *TwilioCompat) SendSMS(ctx context.Context, req SendRequest) (*SendResponse, error) {
	return a.send(ctx, req)
}

func (a *TwilioCompat) SendMMS(ctx context.Context, req SendRequest) (*SendResponse, error) {
	return a.send(ctx, req)
}

func (a *TwilioCompat) send(ctx context.Context, req SendRequest) (*SendResponse, error) {
	form := url.Values{}
	form.Set("From", req.From)
	form.Set("To", req.To)
	if req.Body != "" {
		form.Set("Body", req.Body)
	}
	for _, u := range req.MediaURLs {
		form.Add("MediaUrl", u)
	}
	if a.statusURL != "" {
		form.Set("StatusCallback", a.statusURL)
	}
	endpoint := a.base + "/2010-04-01/Accounts/" + url.PathEscape(a.accountSID) + "/Messages.json"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, &SendError{Status: 400, Msg: "the connector's API address is invalid"}
	}
	httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	httpReq.Header.Set("Accept", "application/json")
	httpReq.SetBasicAuth(a.accountSID, a.authToken)
	resp, err := a.client.Do(httpReq)
	if err != nil {
		if errors.Is(err, egress.ErrBlocked) {
			return nil, &SendError{Status: 400, Msg: "the connector's API address is a private address, which this server doesn't allow"}
		}
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, httpMaxBody))
	var out struct {
		SID         string          `json:"sid"`
		Status      string          `json:"status"`
		NumSegments json.RawMessage `json:"num_segments"` // a string, or a number on some carriers
		Code        json.RawMessage `json:"code"`
		Message     string          `json:"message"`
		ErrorCode   json.RawMessage `json:"error_code"`
	}
	_ = json.Unmarshal(raw, &out)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		why := http.StatusText(resp.StatusCode)
		if out.Message != "" {
			why = out.Message
			if code := rawText(out.Code); code != "" {
				why = code + ": " + why
			}
		}
		return nil, &SendError{Status: resp.StatusCode, Msg: why}
	}
	if out.SID == "" {
		return nil, &SendError{Status: 502, Msg: "the carrier accepted the text but returned no sid"}
	}
	segments, _ := strconv.Atoi(rawText(out.NumSegments))
	if segments == 0 {
		segments, _ = Segments(req.Body)
	}
	status := out.Status
	if status == "" {
		status = "queued"
	}
	return &SendResponse{MessageID: out.SID, Status: status, Segments: segments, SubmittedAt: time.Now()}, nil
}

// rawText is a JSON string or number as text ("" for null).
func rawText(r json.RawMessage) string {
	s := strings.Trim(strings.TrimSpace(string(r)), `"`)
	if s == "null" {
		return ""
	}
	return s
}

// webhookURL is the URL the carrier called, as it signed it: this
// server's public URL with the request's path and query. Without
// PUBLIC_URL, the forwarded or Host header says where it was.
func (a *TwilioCompat) webhookURL(r *http.Request) string {
	base := a.publicBase
	if base == "" {
		scheme := r.Header.Get("X-Forwarded-Proto")
		if scheme == "" {
			scheme = "https"
		}
		host := r.Header.Get("X-Forwarded-Host")
		if host == "" {
			host = r.Header.Get("Host")
		}
		if host == "" {
			host = r.Host
		}
		base = scheme + "://" + host
	}
	return base + r.URL.RequestURI()
}

// twilioSignature is the X-Twilio-Signature for a form posted to u.
func twilioSignature(token, u string, form url.Values) string {
	keys := make([]string, 0, len(form))
	for k := range form {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(u)
	for _, k := range keys {
		vals := append([]string(nil), form[k]...)
		sort.Strings(vals)
		for _, v := range vals {
			b.WriteString(k)
			b.WriteString(v)
		}
	}
	mac := hmac.New(sha1.New, []byte(token))
	mac.Write([]byte(b.String()))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// readForm parses a webhook's form body and puts the body back.
func readForm(r *http.Request) (url.Values, error) {
	body, err := readBody(r)
	if err != nil {
		return nil, err
	}
	return url.ParseQuery(string(body))
}

// VerifyWebhook checks X-Twilio-Signature with the auth token.
func (a *TwilioCompat) VerifyWebhook(r *http.Request, token string) error {
	if token == "" {
		return errors.New("no auth token")
	}
	sig := r.Header.Get("X-Twilio-Signature")
	if sig == "" {
		return errors.New("not signed")
	}
	form, err := readForm(r)
	if err != nil {
		return err
	}
	if hmac.Equal([]byte(sig), []byte(twilioSignature(token, a.webhookURL(r), form))) {
		return nil
	}
	return errors.New("signature doesn't match (is PUBLIC_URL the address the carrier calls?)")
}

func (a *TwilioCompat) ParseInboundWebhook(r *http.Request) (*InboundMessage, error) {
	form, err := readForm(r)
	if err != nil {
		return nil, &ErrBadPayload{"the body isn't a form"}
	}
	sid := form.Get("MessageSid")
	if sid == "" {
		sid = form.Get("SmsMessageSid")
	}
	switch {
	case sid == "":
		return nil, &ErrBadPayload{"MessageSid is required"}
	case form.Get("From") == "" || form.Get("To") == "":
		return nil, &ErrBadPayload{"From and To are required"}
	}
	msg := &InboundMessage{MessageID: sid, From: form.Get("From"), To: form.Get("To"), Body: form.Get("Body"),
		Direction: "inbound", ReceivedAt: time.Now()}
	n, _ := strconv.Atoi(form.Get("NumMedia"))
	for i := 0; i < n && i < 10; i++ {
		if u := form.Get(fmt.Sprintf("MediaUrl%d", i)); u != "" {
			msg.MediaURLs = append(msg.MediaURLs, u)
		}
	}
	msg.Segments, _ = strconv.Atoi(form.Get("NumSegments"))
	return msg, nil
}

// twilioStatuses maps the API's message statuses to CallSign's.
var twilioStatuses = map[string]string{
	"accepted":    "queued",
	"scheduled":   "queued",
	"queued":      "queued",
	"sending":     models.MsgStatusSent,
	"sent":        models.MsgStatusSent,
	"delivered":   models.MsgStatusDelivered,
	"read":        models.MsgStatusDelivered,
	"undelivered": models.MsgStatusUndeliverable,
	"failed":      models.MsgStatusFailed,
	"canceled":    models.MsgStatusFailed,
}

func (a *TwilioCompat) ParseStatusWebhook(r *http.Request) (*StatusUpdate, error) {
	form, err := readForm(r)
	if err != nil {
		return nil, &ErrBadPayload{"the body isn't a form"}
	}
	sid := form.Get("MessageSid")
	if sid == "" {
		sid = form.Get("SmsSid")
	}
	if sid == "" {
		return nil, &ErrBadPayload{"MessageSid is required"}
	}
	raw := strings.ToLower(form.Get("MessageStatus"))
	if raw == "" {
		raw = strings.ToLower(form.Get("SmsStatus"))
	}
	status, ok := twilioStatuses[raw]
	if !ok {
		// receiving, received and anything new: nothing to apply.
		return &StatusUpdate{MessageID: sid, Status: raw, UpdatedAt: time.Now()}, nil
	}
	u := &StatusUpdate{MessageID: sid, Status: status, UpdatedAt: time.Now(), ErrorCode: form.Get("ErrorCode"), ErrorMsg: form.Get("ErrorMessage")}
	return u, nil
}

// InboundAck: the carrier expects TwiML, so an empty response says
// "no reply" without a warning on its side.
func (a *TwilioCompat) InboundAck() (string, []byte) {
	return "text/xml", []byte(`<?xml version="1.0" encoding="UTF-8"?><Response></Response>`)
}
