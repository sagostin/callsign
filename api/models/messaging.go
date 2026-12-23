package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// SMSNumberAssignment maps a DID (Destination) to an extension for dedicated SMS
type SMSNumberAssignment struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	TenantID uint `json:"tenant_id" gorm:"index;not null"`

	// The SMS-enabled DID
	DestinationID uint `json:"destination_id" gorm:"index;not null"`

	// The user/extension this number is dedicated to
	ExtensionID uint `json:"extension_id" gorm:"index;not null"`

	// Whether this is the user's default outbound SMS number
	IsDefault bool `json:"is_default" gorm:"default:false"`

	Enabled bool `json:"enabled" gorm:"default:true"`
}

func (a *SMSNumberAssignment) BeforeCreate(tx *gorm.DB) error {
	a.UUID = uuid.New()
	return nil
}

// MessageQueueItem represents an outbound message in the delivery queue
type MessageQueueItem struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	TenantID uint `json:"tenant_id" gorm:"index;not null"`

	// Source message (one of these will be set)
	MessageID     *uint `json:"message_id" gorm:"index"`      // FK to Message (SMS model)
	ChatMessageID *uint `json:"chat_message_id" gorm:"index"` // FK to ChatMessage

	// Provider to use
	ProviderID uint `json:"provider_id" gorm:"index;not null;index:idx_mqi_conversation,priority:1"`

	// Destination info. One conversation (connector, from, to) sends in
	// order: see the queue's claim rule.
	FromNumber string `json:"from_number" gorm:"not null;index:idx_mqi_conversation,priority:2"`
	ToNumber   string `json:"to_number" gorm:"not null;index:idx_mqi_conversation,priority:3"`
	Body       string `json:"body" gorm:"type:text"`
	HasMedia   bool   `json:"has_media" gorm:"default:false"`
	// AutoReply: CallSign's answer to STOP, START or HELP. It doesn't
	// count toward the tenant's plan.
	AutoReply bool `json:"auto_reply" gorm:"default:false"`

	// Delivery status
	Status      string `json:"status" gorm:"default:'pending'"` // pending, processing, sent, delivered, failed, retry
	Attempts    int    `json:"attempts" gorm:"default:0"`
	MaxAttempts int    `json:"max_attempts" gorm:"default:3"`

	// Retry scheduling
	NextRetryAt *time.Time `json:"next_retry_at"`
	LastError   string     `json:"last_error" gorm:"type:text"`

	// Provider response
	ProviderMessageID string `json:"provider_message_id"`
	ProviderResponse  string `json:"provider_response" gorm:"type:text"` // Raw JSON response

	// Processing metadata
	ProcessedAt *time.Time `json:"processed_at"`

	// ClaimedUntil is the worker's lease: while it is in the future no other
	// worker (or API replica) takes the item.
	ClaimedUntil *time.Time `json:"-" gorm:"index"`
}

// Message statuses, in the order they can move. Delivered, failed and
// undeliverable are final: a late or repeated report never moves a
// message back.
const (
	MsgStatusPending       = "pending"
	MsgStatusProcessing    = "processing"
	MsgStatusRetry         = "retry"
	MsgStatusSent          = "sent"
	MsgStatusDelivered     = "delivered"
	MsgStatusFailed        = "failed"
	MsgStatusUndeliverable = "undeliverable"
)

// MsgStatusRank orders statuses for MsgStatusAdvances.
func MsgStatusRank(s string) int {
	switch s {
	case MsgStatusPending, "queued":
		return 0
	case MsgStatusProcessing, MsgStatusRetry:
		return 1
	case MsgStatusSent:
		return 2
	case MsgStatusDelivered, MsgStatusFailed, MsgStatusUndeliverable:
		return 3
	}
	return -1
}

// MsgStatusAdvances reports whether a message may move from one status
// to another: forward only, and never out of a final status.
func MsgStatusAdvances(from, to string) bool {
	rf, rt := MsgStatusRank(from), MsgStatusRank(to)
	if rt < 0 || rf == 3 {
		return false
	}
	return rt > rf || (rf < 2 && rt == rf)
}

// InboundReceipt records a carrier's inbound message once, so a webhook
// the carrier retries isn't stored twice.
type InboundReceipt struct {
	ID         uint      `gorm:"primaryKey"`
	CreatedAt  time.Time `gorm:"index"`
	Provider   string    `gorm:"uniqueIndex:idx_inbound_receipt;size:32;not null"`
	ExternalID string    `gorm:"uniqueIndex:idx_inbound_receipt;size:128;not null"`
}

// MessageStatusPending holds a delivery report that arrived before the
// send recorded the carrier's message ID; it's applied once it has.
type MessageStatusPending struct {
	ID                uint      `gorm:"primaryKey"`
	CreatedAt         time.Time `gorm:"index"`
	ConnectorID       uint      `gorm:"index"`
	ProviderMessageID string    `gorm:"index;size:128;not null"`
	Status            string
	ErrorCode         string
	ErrorMessage      string
}

func (q *MessageQueueItem) BeforeCreate(tx *gorm.DB) error {
	q.UUID = uuid.New()
	return nil
}

// MediaTranscodeJob tracks image/video transcoding for MMS delivery
type MediaTranscodeJob struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	TenantID uint `json:"tenant_id" gorm:"index;not null"`

	// Source reference
	AttachmentID *uint `json:"attachment_id" gorm:"index"` // FK to ChatAttachment or MessageMedia

	// Source media
	SourceContentType string `json:"source_content_type" gorm:"not null"` // image/jpeg, video/mp4, etc
	SourceSizeBytes   int64  `json:"source_size_bytes"`
	SourceURL         string `json:"source_url"`         // If from external URL
	SourceData        string `json:"-" gorm:"type:text"` // Base64 original if stored locally

	// Output
	OutputContentType string `json:"output_content_type"`
	OutputSizeBytes   int64  `json:"output_size_bytes"`
	OutputData        string `json:"-" gorm:"type:text"` // Base64 transcoded result
	OutputURL         string `json:"output_url"`         // If stored externally
	ThumbnailData     string `json:"-" gorm:"type:text"` // Base64 thumbnail

	// Transcoding config
	TargetSizeKB int `json:"target_size_kb" gorm:"default:600"` // Carrier limit (Tier 2 = 600KB)
	MaxWidth     int `json:"max_width" gorm:"default:1920"`
	MaxHeight    int `json:"max_height" gorm:"default:1920"`
	Quality      int `json:"quality" gorm:"default:85"`

	// Status
	Status       string `json:"status" gorm:"default:'pending'"` // pending, processing, complete, failed
	ErrorMessage string `json:"error_message"`

	// Debug info
	FFmpegCommand string `json:"ffmpeg_command,omitempty" gorm:"type:text"`

	ProcessedAt *time.Time `json:"processed_at"`
}

func (j *MediaTranscodeJob) BeforeCreate(tx *gorm.DB) error {
	j.UUID = uuid.New()
	return nil
}

// Message event kinds.
const (
	MsgEventAccepted = "accepted" // queued for sending
	MsgEventAttempt  = "attempt"  // one try at the carrier
	MsgEventStatus   = "status"   // a delivery report (applied or not)
	MsgEventReceived = "received" // an inbound message
	MsgEventEmail    = "email"    // an inbound message emailed on
)

// MessageEvent is one step in a message's history: queued, each send
// attempt, every delivery report the carrier sent (whether it changed
// the message or not), or its arrival.
type MessageEvent struct {
	ID            uint      `json:"id" gorm:"primaryKey"`
	CreatedAt     time.Time `json:"at" gorm:"index"`
	TenantID      uint      `json:"-" gorm:"index"`
	QueueItemID   *uint     `json:"-" gorm:"index"`
	MessageID     *uint     `json:"message_id,omitempty" gorm:"index"`
	ChatMessageID *uint     `json:"chat_message_id,omitempty" gorm:"index"`
	ConnectorID   uint      `json:"connector_id,omitempty"`
	Kind          string    `json:"kind" gorm:"size:16"`
	Status        string    `json:"status,omitempty" gorm:"size:32"`
	Detail        string    `json:"detail,omitempty"`
	Applied       bool      `json:"applied"` // a report that changed the message
}
