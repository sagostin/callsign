package messaging

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"callsign/config"
	"callsign/models"
	"callsign/services/events"
	"callsign/utils/egress"
)

// The CallSign HTTP connector speaks CallSign's own JSON format
// (docs/MESSAGING_CONNECTORS_DESIGN.md §3), so any gateway, aggregator
// or small shim in front of a carrier can carry a tenant's texts:
//
//   - Out: CallSign POSTs each text to the connector's URL, signed with
//     CallSign-Signature (the connector's signing secret) and, if set,
//     with "Authorization: Bearer <token>". 2xx accepts it; 4xx refuses
//     it for good; 408, 429, 5xx and timeouts are retried.
//   - In: the gateway POSTs inbound texts and delivery reports to the
//     connector's inbound and status URLs, signed the same way, or with
//     "Authorization: Bearer <signing secret>" if it can't sign.

// httpSignatureTolerance is how far a signed request's time may be from
// ours: it limits replaying a captured request.
const httpSignatureTolerance = 5 * time.Minute

// httpMaxBody caps a gateway's answer and its webhooks.
const httpMaxBody = 1 << 20

func init() {
	RegisterAdapter(models.ProviderCallSignHTTP, newCallSignHTTPAdapter)
}

// CallSignHTTP is the adapter for a callsign_http connector.
type CallSignHTTP struct {
	url       string
	token     string
	secret    string
	statusURL string
	client    *http.Client
	now       func() time.Time
}

func newCallSignHTTPAdapter(c *models.MessagingProvider, cfg *config.Config) (SMSProvider, error) {
	if c.BaseURL == "" {
		return nil, errors.New("no URL to send texts to")
	}
	secret := models.OpenSecret(c.WebhookSecret)
	if secret == "" {
		return nil, errors.New("no signing secret")
	}
	a := &CallSignHTTP{
		url:    c.BaseURL,
		token:  models.OpenSecret(c.APIKeyEncrypted),
		secret: secret,
		client: egress.Client(15 * time.Second),
		now:    time.Now,
	}
	if cfg != nil && cfg.PublicURL != "" {
		a.statusURL = cfg.PublicURL + "/api/webhooks/messaging/" + c.UUID.String() + "/status"
	}
	return a, nil
}

func (a *CallSignHTTP) Name() string { return models.ProviderCallSignHTTP }

// HTTPMedia is one attachment in the format.
type HTTPMedia struct {
	URL         string `json:"url"`
	ContentType string `json:"content_type,omitempty"`
	Size        int    `json:"size,omitempty"`
	Filename    string `json:"filename,omitempty"`
	Data        string `json:"data,omitempty"` // base64; not accepted inbound yet
}

// HTTPMessage is a text in the format, as CallSign sends it.
type HTTPMessage struct {
	ID             string      `json:"id,omitempty"`
	Direction      string      `json:"direction"`
	From           string      `json:"from"`
	To             []string    `json:"to"`
	Text           string      `json:"text"`
	Media          []HTTPMedia `json:"media"`
	Segments       int         `json:"segments"`
	Encoding       string      `json:"encoding"`
	Tenant         *HTTPTenant `json:"tenant,omitempty"`
	StatusCallback string      `json:"status_callback,omitempty"`
	CreatedAt      time.Time   `json:"created_at"`
}

// HTTPTenant says which tenant a text is for, for a gateway shared by
// several tenants.
type HTTPTenant struct {
	ID uint `json:"id"`
}

func (a *CallSignHTTP) SendSMS(ctx context.Context, req SendRequest) (*SendResponse, error) {
	return a.send(ctx, req)
}

func (a *CallSignHTTP) SendMMS(ctx context.Context, req SendRequest) (*SendResponse, error) {
	return a.send(ctx, req)
}

func (a *CallSignHTTP) send(ctx context.Context, req SendRequest) (*SendResponse, error) {
	segments, encoding := Segments(req.Body)
	msg := HTTPMessage{
		ID: req.Ref, Direction: "outbound", From: req.From, To: []string{req.To}, Text: req.Body,
		Media: []HTTPMedia{}, Segments: segments, Encoding: encoding,
		StatusCallback: a.statusURL, CreatedAt: a.now().UTC(),
	}
	if req.TenantID != 0 {
		msg.Tenant = &HTTPTenant{ID: req.TenantID}
	}
	if len(req.Media) == len(req.MediaURLs) {
		for _, md := range req.Media {
			ct := md.ContentType
			if ct == "application/octet-stream" {
				ct = ""
			}
			msg.Media = append(msg.Media, HTTPMedia{URL: md.URL, ContentType: ct, Size: md.Size, Filename: md.FileName})
		}
	} else {
		for _, u := range req.MediaURLs {
			msg.Media = append(msg.Media, HTTPMedia{URL: u})
		}
	}
	body, err := json.Marshal(msg)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.url, bytes.NewReader(body))
	if err != nil {
		return nil, &SendError{Status: 400, Msg: "the connector's URL is invalid"}
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("User-Agent", "CallSign-Messaging/1")
	httpReq.Header.Set(events.SignatureHeader, events.Sign(a.now(), body, a.secret))
	if req.Ref != "" {
		httpReq.Header.Set("Idempotency-Key", req.Ref)
	}
	if a.token != "" {
		httpReq.Header.Set("Authorization", "Bearer "+a.token)
	}
	resp, err := a.client.Do(httpReq)
	if err != nil {
		if errors.Is(err, egress.ErrBlocked) {
			return nil, &SendError{Status: 400, Msg: "the connector's URL is a private address, which this server doesn't allow"}
		}
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, httpMaxBody))

	var out struct {
		ExternalID string `json:"external_id"`
		Status     string `json:"status"`
		Segments   int    `json:"segments"`
		Error      *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &out)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		why := http.StatusText(resp.StatusCode)
		if out.Error != nil {
			why = strings.TrimSpace(strings.Trim(out.Error.Code+": "+out.Error.Message, ": "))
		}
		return nil, &SendError{Status: resp.StatusCode, Msg: why}
	}
	if out.ExternalID == "" {
		// Without an ID, delivery reports can't be matched to the text.
		return nil, &SendError{Status: 502, Msg: "the gateway accepted the text but returned no external_id"}
	}
	if out.Segments > 0 {
		segments = out.Segments
	}
	status := out.Status
	if status == "" {
		status = "queued"
	}
	return &SendResponse{MessageID: out.ExternalID, Status: status, Segments: segments, SubmittedAt: a.now()}, nil
}

// readBody reads a webhook's body and puts it back for the next reader.
func readBody(r *http.Request) ([]byte, error) {
	if r.Body == nil {
		return nil, nil
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, httpMaxBody+1))
	if err != nil {
		return nil, err
	}
	if len(b) > httpMaxBody {
		return nil, errors.New("request too large")
	}
	r.Body = io.NopCloser(bytes.NewReader(b))
	return b, nil
}

// VerifyWebhook accepts a request signed with the connector's secret
// (CallSign-Signature, within 5 minutes), or one carrying the secret as
// a bearer token.
func (a *CallSignHTTP) VerifyWebhook(r *http.Request, secret string) error {
	if secret == "" {
		return errors.New("no signing secret")
	}
	if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
		if subtle.ConstantTimeCompare([]byte(strings.TrimPrefix(auth, "Bearer ")), []byte(secret)) == 1 {
			return nil
		}
		return errors.New("wrong bearer token")
	}
	header := r.Header.Get(events.SignatureHeader)
	if header == "" {
		return errors.New("not signed")
	}
	body, err := readBody(r)
	if err != nil {
		return err
	}
	var ts string
	var sigs []string
	for _, part := range strings.Split(header, ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(part), "=")
		switch k {
		case "t":
			ts = v
		case "v1":
			sigs = append(sigs, v)
		}
	}
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return errors.New("signature has no time")
	}
	if d := a.now().Sub(time.Unix(sec, 0)); d > httpSignatureTolerance || d < -httpSignatureTolerance {
		return errors.New("signature too old or from the future")
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + "."))
	mac.Write(body)
	want := hex.EncodeToString(mac.Sum(nil))
	for _, s := range sigs {
		if hmac.Equal([]byte(s), []byte(want)) {
			return nil
		}
	}
	return errors.New("signature doesn't match")
}

// httpInbound is an inbound text as a gateway sends it. "to" may be a
// number or a list with one number.
type httpInbound struct {
	ExternalID string          `json:"external_id"`
	From       string          `json:"from"`
	To         json.RawMessage `json:"to"`
	Text       string          `json:"text"`
	Media      []HTTPMedia     `json:"media"`
	ReceivedAt *time.Time      `json:"received_at"`
}

// ErrBadPayload: a gateway's webhook isn't in the format.
type ErrBadPayload struct{ Msg string }

func (e *ErrBadPayload) Error() string { return e.Msg }

func (a *CallSignHTTP) ParseInboundWebhook(r *http.Request) (*InboundMessage, error) {
	body, err := readBody(r)
	if err != nil {
		return nil, &ErrBadPayload{err.Error()}
	}
	var in httpInbound
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, &ErrBadPayload{"the body isn't JSON in the CallSign format"}
	}
	var to []string
	if len(in.To) > 0 && in.To[0] == '[' {
		_ = json.Unmarshal(in.To, &to)
	} else {
		var one string
		_ = json.Unmarshal(in.To, &one)
		if one != "" {
			to = []string{one}
		}
	}
	switch {
	case strings.TrimSpace(in.ExternalID) == "":
		return nil, &ErrBadPayload{"external_id is required, so a retried request is stored once"}
	case strings.TrimSpace(in.From) == "":
		return nil, &ErrBadPayload{"from is required"}
	case len(to) == 0 || strings.TrimSpace(to[0]) == "":
		return nil, &ErrBadPayload{"to is required"}
	case strings.TrimSpace(in.Text) == "" && len(in.Media) == 0:
		return nil, &ErrBadPayload{"text or media is required"}
	}
	msg := &InboundMessage{
		MessageID: in.ExternalID, From: in.From, To: to[0], Body: in.Text,
		Direction: "inbound", ReceivedAt: a.now(),
	}
	if len(to) > 1 { // a group text: kept one-to-one, with a note
		msg.Recipients = to
	}
	if in.ReceivedAt != nil {
		msg.ReceivedAt = *in.ReceivedAt
	}
	for _, m := range in.Media {
		if m.URL == "" {
			return nil, &ErrBadPayload{"each media item needs a url (inline data isn't supported yet)"}
		}
		msg.MediaURLs = append(msg.MediaURLs, m.URL)
	}
	msg.Segments, _ = Segments(in.Text)
	return msg, nil
}

// httpStatuses maps the format's statuses to CallSign's.
var httpStatuses = map[string]string{
	"queued":        "queued",
	"sent":          models.MsgStatusSent,
	"delivered":     models.MsgStatusDelivered,
	"read":          models.MsgStatusDelivered,
	"failed":        models.MsgStatusFailed,
	"undeliverable": models.MsgStatusUndeliverable,
}

func (a *CallSignHTTP) ParseStatusWebhook(r *http.Request) (*StatusUpdate, error) {
	body, err := readBody(r)
	if err != nil {
		return nil, &ErrBadPayload{err.Error()}
	}
	var in struct {
		ExternalID string `json:"external_id"`
		Status     string `json:"status"`
		Error      *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		At *time.Time `json:"at"`
	}
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, &ErrBadPayload{"the body isn't JSON in the CallSign format"}
	}
	if strings.TrimSpace(in.ExternalID) == "" {
		return nil, &ErrBadPayload{"external_id is required"}
	}
	status, ok := httpStatuses[strings.ToLower(in.Status)]
	if !ok {
		return nil, &ErrBadPayload{fmt.Sprintf("status %q isn't one of queued, sent, delivered, read, failed, undeliverable", in.Status)}
	}
	u := &StatusUpdate{MessageID: in.ExternalID, Status: status, UpdatedAt: a.now()}
	if in.At != nil {
		u.UpdatedAt = *in.At
	}
	if in.Error != nil {
		u.ErrorCode, u.ErrorMsg = in.Error.Code, in.Error.Message
	}
	return u, nil
}
