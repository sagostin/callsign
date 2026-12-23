package events

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"callsign/models"
	"callsign/utils/egress"
)

// SignatureHeader carries the body's signature:
// t=<unix seconds>,v1=<hex HMAC-SHA256 of "<t>.<body>">. During a secret
// rotation there are two v1 values, one per secret.
const SignatureHeader = "CallSign-Signature"

// NewSigningSecret makes a connector signing secret.
func NewSigningSecret() string {
	b := make([]byte, 24)
	rand.Read(b)
	return "whsec_" + hex.EncodeToString(b)
}

// Sign returns the signature header for body sent at t with secrets.
func Sign(t time.Time, body []byte, secrets ...string) string {
	ts := strconv.FormatInt(t.Unix(), 10)
	parts := []string{"t=" + ts}
	for _, s := range secrets {
		if s == "" {
			continue
		}
		mac := hmac.New(sha256.New, []byte(s))
		mac.Write([]byte(ts + "."))
		mac.Write(body)
		parts = append(parts, "v1="+hex.EncodeToString(mac.Sum(nil)))
	}
	return strings.Join(parts, ",")
}

// Request is one post through a connector.
type Request struct {
	Path      string // appended to the connector's URL
	Body      []byte
	EventID   string
	EventType string
	Attempt   int
	// Timeout, when set, replaces the connector's (a caller waiting).
	Timeout time.Duration
}

// Result is what a post came to.
type Result struct {
	Status   int    // HTTP status, 0 when there was no answer
	Retry    bool   // worth trying again
	Gone     bool   // 410: the receiver wants no more
	Error    string // why it failed
	Response string // the first 1 KB of the answer
	MS       int    // how long it took
	URL      string // where it went
	Headers  map[string]string
}

// OK reports whether the receiver took it.
func (r Result) OK() bool { return r.Status >= 200 && r.Status < 300 }

// JoinURL appends a subscription's path to a connector's URL.
func JoinURL(base, path string) string {
	if path == "" {
		return base
	}
	return strings.TrimRight(base, "/") + "/" + strings.TrimLeft(path, "/")
}

// Post sends a request through a connector: its auth, its signature,
// the egress rules, no redirects, and a capped answer.
func Post(c *models.Connector, r Request, now time.Time) Result {
	url := JoinURL(c.URL, r.Path)
	res := Result{URL: url, Headers: map[string]string{}}
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(r.Body))
	if err != nil {
		res.Error = "The URL isn't valid: " + err.Error()
		return res
	}
	set := func(k, v string) {
		req.Header.Set(k, v)
		res.Headers[k] = v
	}
	set("Content-Type", "application/json")
	set("User-Agent", "CallSign-Events/1")
	if r.EventID != "" {
		set("CallSign-Event-Id", r.EventID)
		set("Idempotency-Key", r.EventID)
	}
	if r.EventType != "" {
		set("CallSign-Event-Type", r.EventType)
	}
	set("CallSign-Delivery-Attempt", strconv.Itoa(r.Attempt))
	secrets := []string{models.OpenSecret(c.SigningSecretEnc)}
	if c.PrevSecretUntil != nil && now.Before(*c.PrevSecretUntil) {
		secrets = append(secrets, models.OpenSecret(c.PrevSigningSecretEnc))
	}
	set(SignatureHeader, Sign(now, r.Body, secrets...))
	secret := models.OpenSecret(c.AuthSecretEnc)
	switch c.AuthType {
	case "bearer":
		req.Header.Set("Authorization", "Bearer "+secret)
		res.Headers["Authorization"] = "Bearer ••••"
	case "basic":
		req.SetBasicAuth(c.AuthUsername, secret)
		res.Headers["Authorization"] = "Basic ••••"
	case "header":
		if c.AuthHeaderName != "" {
			req.Header.Set(c.AuthHeaderName, secret)
			res.Headers[c.AuthHeaderName] = "••••"
		}
	}
	if err := egress.CheckURL(url); err != nil {
		res.Error = "The address isn't allowed: " + err.Error()
		return res
	}
	timeout := time.Duration(c.TimeoutMS) * time.Millisecond
	if timeout <= 0 || timeout > 15*time.Second {
		timeout = 5 * time.Second
	}
	if r.Timeout > 0 {
		timeout = r.Timeout
	}
	client := egress.Client(timeout)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	start := time.Now()
	resp, err := client.Do(req)
	res.MS = int(time.Since(start).Milliseconds())
	if err != nil {
		res.Retry = !errors.Is(err, egress.ErrBlocked)
		res.Error = err.Error()
		return res
	}
	defer resp.Body.Close()
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	res.Status = resp.StatusCode
	res.Response = strings.TrimSpace(string(snippet))
	switch {
	case res.OK():
	case resp.StatusCode == http.StatusGone:
		res.Gone = true
		res.Error = "410 Gone: the receiver asked for no more events"
	case resp.StatusCode == 408 || resp.StatusCode == 429 || resp.StatusCode >= 500:
		res.Retry = true
		res.Error = resp.Status
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		res.Error = resp.Status + ": redirects aren't followed"
	default:
		res.Error = fmt.Sprintf("%s: the receiver refused it", resp.Status)
	}
	return res
}
