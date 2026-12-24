package messaging

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// SendError is a carrier's refusal of a send, with its HTTP status.
type SendError struct {
	Status int
	Msg    string
}

func (e *SendError) Error() string {
	if e.Permanent() {
		return fmt.Sprintf("carrier refused the message (%d): %s", e.Status, e.Msg)
	}
	return fmt.Sprintf("carrier error (%d): %s", e.Status, e.Msg)
}

// Permanent reports whether retrying can't help: the carrier refused
// the request itself (4xx), except for timeouts and rate limits.
func (e *SendError) Permanent() bool {
	return e.Status >= 400 && e.Status < 500 && e.Status != 408 && e.Status != 429
}

// IsPermanent reports whether a send error is final. Network errors and
// carrier server errors (5xx) are worth retrying.
func IsPermanent(err error) bool {
	var se *SendError
	return errors.As(err, &se) && se.Permanent()
}

// SendRequest represents a request to send an SMS/MMS message
type SendRequest struct {
	From      string      `json:"from"`       // E.164 from number
	To        string      `json:"to"`         // E.164 to number
	Body      string      `json:"body"`       // Message text
	MediaURLs []string    `json:"media_urls"` // MMS media URLs
	Media     []MediaItem `json:"media"`      // MMS media items (if uploading)
	// Ref is CallSign's ID for the send (the queue item's UUID), the same
	// on every retry; TenantID is whose text it is. Adapters may pass them
	// on (the HTTP connector does).
	Ref      string `json:"ref,omitempty"`
	TenantID uint   `json:"tenant_id,omitempty"`
}

// MediaItem represents a single media attachment
type MediaItem struct {
	ContentType string `json:"content_type"` // image/jpeg, video/mp4, etc.
	Data        []byte `json:"data"`         // Raw media bytes
	FileName    string `json:"file_name"`
	URL         string `json:"url"` // External URL (alternative to Data)
	Size        int    `json:"size,omitempty"`
}

// SendResponse represents the result of sending a message
type SendResponse struct {
	MessageID   string    `json:"message_id"` // Provider message ID
	Status      string    `json:"status"`     // queued, sent, failed
	Segments    int       `json:"segments"`   // Number of SMS segments
	Cost        float64   `json:"cost"`       // Cost in USD
	SubmittedAt time.Time `json:"submitted_at"`
}

// InboundMessage represents an incoming SMS/MMS message from a carrier
type InboundMessage struct {
	MessageID string `json:"message_id"` // Provider message ID
	From      string `json:"from"`       // E.164 sender number
	To        string `json:"to"`         // E.164 recipient number (our DID)
	// Recipients is everyone a group text went to (ours among them),
	// when there's more than one. Group texts aren't supported: the text
	// goes to a one-to-one thread with the sender, with a note.
	Recipients []string    `json:"recipients,omitempty"`
	Body       string      `json:"body"`       // Message text
	MediaURLs  []string    `json:"media_urls"` // MMS media URLs
	Media      []MediaItem `json:"media"`      // Downloaded media
	ReceivedAt time.Time   `json:"received_at"`
	Segments   int         `json:"segments"`
	Direction  string      `json:"direction"` // inbound
}

// StatusUpdate represents a delivery status callback from a carrier
type StatusUpdate struct {
	MessageID string    `json:"message_id"` // Provider message ID
	Status    string    `json:"status"`     // queued, sent, delivered, failed, undeliverable
	ErrorCode string    `json:"error_code"`
	ErrorMsg  string    `json:"error_msg"`
	UpdatedAt time.Time `json:"updated_at"`
}

// InboundAcker is an adapter whose carrier wants a particular answer to
// an inbound webhook (content type and body), instead of CallSign's JSON.
type InboundAcker interface {
	InboundAck() (contentType string, body []byte)
}

// SMSProvider defines the interface for SMS/MMS carrier integrations
type SMSProvider interface {
	// Name returns the provider name (e.g., "telnyx", "twilio")
	Name() string

	// SendSMS sends a text-only SMS message
	SendSMS(ctx context.Context, req SendRequest) (*SendResponse, error)

	// SendMMS sends an MMS message with media attachments
	SendMMS(ctx context.Context, req SendRequest) (*SendResponse, error)

	// ParseInboundWebhook parses an inbound message webhook from the carrier
	ParseInboundWebhook(r *http.Request) (*InboundMessage, error)

	// ParseStatusWebhook parses a delivery status webhook from the carrier
	ParseStatusWebhook(r *http.Request) (*StatusUpdate, error)

	// VerifyWebhook verifies the webhook signature (returns error if invalid)
	VerifyWebhook(r *http.Request, secret string) error
}
