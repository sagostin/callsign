package delivery

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"callsign/models"
	"callsign/utils/egress"
)

// WebhookTimeout is how long a webhook has to answer.
const WebhookTimeout = 10 * time.Second

// SignatureHeader carries the payload's signature:
// t=<unix seconds>,v1=<hex HMAC-SHA256 of "<t>.<body>" with the secret>.
const SignatureHeader = "CallSign-Signature"

// NewSecret makes a webhook signing secret.
func NewSecret() string {
	b := make([]byte, 24)
	rand.Read(b)
	return "whsec_" + hex.EncodeToString(b)
}

// Sign returns the signature header's value for body sent at t.
func Sign(secret string, t time.Time, body []byte) string {
	ts := strconv.FormatInt(t.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + "."))
	mac.Write(body)
	return "t=" + ts + ",v1=" + hex.EncodeToString(mac.Sum(nil))
}

// Payload is a webhook's JSON body.
type Payload struct {
	Event     string    `json:"event"` // fax.received, fax.sent, fax.failed, fax.test
	CreatedAt time.Time `json:"created_at"`
	Fax       FaxInfo   `json:"fax"`
	// The received call's result, flat, for receivers that only read these.
	CallSuccess    bool   `json:"call_success"`
	CallPartial    bool   `json:"call_partial"`
	CallTotalPages int    `json:"call_total_pages"`
	CallHangup     string `json:"call_hangup_cause"`
	CallResultText string `json:"call_result_text"`

	Legs     []LegInfo `json:"legs"`
	Document *DocInfo  `json:"document,omitempty"`
}

// FaxInfo describes the job.
type FaxInfo struct {
	ID               uint       `json:"id"`
	UUID             string     `json:"uuid"`
	Direction        string     `json:"direction"`
	Status           string     `json:"status"`
	From             string     `json:"from"`
	FromName         string     `json:"from_name,omitempty"`
	To               string     `json:"to"`
	BoxID            uint       `json:"box_id"`
	BoxName          string     `json:"box_name"`
	Pages            int        `json:"pages"`
	TransferredPages int        `json:"transferred_pages"`
	Attempts         int        `json:"attempts"`
	Subject          string     `json:"subject,omitempty"`
	ResultText       string     `json:"result_text,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	CompletedAt      *time.Time `json:"completed_at,omitempty"`
}

// LegInfo is one call of the job.
type LegInfo struct {
	Kind             string     `json:"kind"`
	Attempt          int        `json:"attempt"`
	CallUUID         string     `json:"call_uuid,omitempty"`
	Gateway          string     `json:"gateway,omitempty"`
	Outcome          string     `json:"outcome"`
	Pages            int        `json:"pages"`
	TransferredPages int        `json:"transferred_pages"`
	UsedT38          bool       `json:"used_t38"`
	ECM              bool       `json:"ecm"`
	TransferRate     int        `json:"transfer_rate,omitempty"`
	HangupCause      string     `json:"hangup_cause,omitempty"`
	ResultText       string     `json:"result_text,omitempty"`
	StartedAt        *time.Time `json:"started_at,omitempty"`
	EndedAt          *time.Time `json:"ended_at,omitempty"`
}

// DocInfo is the fax document: a link, or the bytes inline.
type DocInfo struct {
	Name        string     `json:"name"`
	ContentType string     `json:"content_type"`
	Bytes       int64      `json:"bytes"`
	SHA256      string     `json:"sha256"`
	URL         string     `json:"url,omitempty"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
	Data        string     `json:"data,omitempty"` // base64
}

// Document is the file a job's recipients get: its PDF, else its TIFF.
func Document(job *models.FaxJob) string {
	for _, p := range []string{job.PDFFileName, job.FileName} {
		if p == "" {
			continue
		}
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// ContentType is a fax document's type.
func ContentType(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".pdf":
		return "application/pdf"
	case ".tif", ".tiff":
		return "image/tiff"
	}
	return "application/octet-stream"
}

// BuildPayload describes a job for a webhook. With publicURL and a
// document token the document is a link; otherwise it goes inline.
func BuildPayload(job *models.FaxJob, box *models.FaxBox, legs []models.FaxAttempt, d *models.FaxDelivery, publicURL string, now time.Time) (Payload, error) {
	p := Payload{
		Event:     "fax." + d.Event,
		CreatedAt: now,
		Fax: FaxInfo{
			ID: job.ID, UUID: job.UUID.String(), Direction: job.Direction, Status: job.Status,
			From: job.CallerNumber, FromName: job.CallerIDName, To: job.CalleeNumber,
			Pages: job.Pages, TransferredPages: job.TransferredPages, Attempts: job.Attempts,
			Subject: job.Subject, ResultText: job.ResultText, CreatedAt: job.CreatedAt, CompletedAt: job.CompletedAt,
		},
		Legs: []LegInfo{},
	}
	if box != nil {
		p.Fax.BoxID, p.Fax.BoxName = box.ID, box.Name
	}
	if job.Direction == "inbound" {
		p.CallSuccess, p.CallPartial = job.Success, job.Partial
		p.CallTotalPages, p.CallHangup, p.CallResultText = job.Pages, job.HangupCause, job.ResultText
	}
	for _, l := range legs {
		if l.Kind == models.FaxLegDelivery || l.Kind == models.FaxLegNotify {
			continue
		}
		li := LegInfo{Kind: l.Kind, Attempt: l.Attempt, Gateway: l.Gateway, Outcome: l.Outcome,
			Pages: l.Pages, TransferredPages: l.TransferredPages, UsedT38: l.UsedT38, ECM: l.ECM,
			TransferRate: l.TransferRate, HangupCause: l.HangupCause, ResultText: l.ResultText,
			StartedAt: l.StartedAt, EndedAt: l.EndedAt}
		if l.CallUUID != nil {
			li.CallUUID = l.CallUUID.String()
		}
		p.Legs = append(p.Legs, li)
	}

	path := Document(job)
	if path == "" {
		return p, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return p, fmt.Errorf("the fax document can't be read: %w", err)
	}
	sum := sha256.Sum256(data)
	doc := &DocInfo{Name: fmt.Sprintf("fax-%d%s", job.ID, filepath.Ext(path)), ContentType: ContentType(path),
		Bytes: int64(len(data)), SHA256: hex.EncodeToString(sum[:])}
	if publicURL != "" && d.DocToken != "" {
		doc.URL = publicURL + "/api/fax/documents/" + d.DocToken
		doc.ExpiresAt = d.DocExpires
	} else {
		doc.Data = base64.StdEncoding.EncodeToString(data)
	}
	p.Document = doc
	return p, nil
}

// Result is what a webhook call came to.
type Result struct {
	Status int    // HTTP status, 0 when there was no answer
	Retry  bool   // worth trying again
	Detail string // for the leg: the error, or the first 1 KB of the reply
}

// OK reports whether the receiver took it.
func (r Result) OK() bool { return r.Status >= 200 && r.Status < 300 }

// Post sends a payload to url, signed with secret.
func Post(url, secret string, p Payload, attempt int, callUUID string, now time.Time) Result {
	body, err := json.Marshal(p)
	if err != nil {
		return Result{Detail: err.Error()}
	}
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return Result{Detail: "The URL is not valid: " + err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "CallSign-Fax/1")
	req.Header.Set("X-Fax-UUID", p.Fax.UUID)
	req.Header.Set("X-Attempt", strconv.Itoa(attempt))
	if callUUID != "" {
		req.Header.Set("X-Call-UUID", callUUID)
	}
	if p.Document != nil {
		req.Header.Set("X-File-Bytes", strconv.FormatInt(p.Document.Bytes, 10))
		req.Header.Set("X-File-SHA256", p.Document.SHA256)
	}
	if secret != "" {
		req.Header.Set(SignatureHeader, Sign(secret, now, body))
	}
	if err := egress.CheckURL(url); err != nil {
		return Result{Detail: "The address isn't allowed: " + err.Error()}
	}
	client := egress.Client(WebhookTimeout)
	// Redirects aren't followed: the receiver's address is the one set.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		blocked := errors.Is(err, egress.ErrBlocked)
		return Result{Retry: !blocked, Detail: err.Error()}
	}
	defer resp.Body.Close()
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	r := Result{Status: resp.StatusCode}
	switch {
	case r.OK():
		r.Detail = resp.Status
	case resp.StatusCode == 408 || resp.StatusCode == 429 || resp.StatusCode >= 500:
		r.Retry = true
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		r.Detail = resp.Status + ": redirects aren't followed"
	}
	if r.Detail == "" {
		r.Detail = strings.TrimSpace(resp.Status + " " + string(snippet))
	}
	return r
}
