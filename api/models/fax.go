package models

import (
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"gorm.io/gorm"
)

// FaxBox represents a virtual fax machine assigned to a tenant
type FaxBox struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	TenantID  uint   `json:"tenant_id" gorm:"index;not null"`
	Name      string `json:"name" gorm:"not null"` // e.g. "Sales Fax", "HR Confidential"
	DID       string `json:"did" gorm:"not null"`  // Phone number (10-digit after transforms)
	Extension string `json:"extension"`            // Internal extension number
	// InboundMode is what a call to the box's number does: "receive"
	// (the PBX takes the fax into the inbox) or "ring_extension" (the
	// call is passed through to the fax machine on Extension).
	InboundMode string `json:"inbound_mode" gorm:"size:16;default:'receive'"`

	// Caller ID & Fax Header (from gofaxserver TenantNumber)
	CallerIDName string `json:"caller_id_name"` // CID name displayed on the fax
	Header       string `json:"header"`         // Header text at the top of fax pages

	// Notification settings (from gofaxserver notify pattern)
	NotifyEmails   pq.StringArray `json:"notify_emails" gorm:"type:text[]"` // Emails to notify on receive
	NotifyWebhook  string         `json:"notify_webhook"`                   // Webhook URL for notifications
	EmailOnReceive bool           `json:"email_on_receive" gorm:"default:true"`
	// NotifySender is when the person who sent a fax is emailed about it:
	// "failure" (default), "always" or "off".
	NotifySender string `json:"notify_sender" gorm:"size:16;default:'failure'"`

	// Retention
	// RetentionDays is the box's own fax.retention_days (0 = for good); nil
	// inherits the tenant's.
	RetentionDays *int `json:"retention_days"`
	Enabled       bool `json:"enabled" gorm:"default:true"`

	// Relations
	Endpoints []FaxEndpoint `json:"endpoints,omitempty" gorm:"foreignKey:FaxBoxID"`
	Jobs      []FaxJob      `json:"jobs,omitempty" gorm:"foreignKey:FaxBoxID"`
}

func (f *FaxBox) BeforeCreate(tx *gorm.DB) error {
	if f.UUID == uuid.Nil {
		f.UUID = uuid.New()
	}
	return nil
}

// Inbound modes of a fax box.
const (
	FaxInboundReceive       = "receive"
	FaxInboundRingExtension = "ring_extension"
)

// FaxPhaseBridged marks a job that passed a fax through between a
// carrier and a fax machine: there is no document.
const FaxPhaseBridged = "BRIDGED"

// FaxEndpoint is a place a fax box's faxes are delivered or reported
// to: an email address list, a webhook, or an extension (a fax machine
// the PBX sends received faxes on to). Endpoints of a box replace the
// tenant's; see services/fax/delivery for the ladder.
type FaxEndpoint struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	// Scope: "box" (one fax box) or "tenant" (every box of the tenant).
	// "global" is kept for bridging (F2c) and isn't used for delivery.
	Type     string `json:"type" gorm:"not null;default:'tenant'"`
	TypeID   uint   `json:"type_id" gorm:"index"` // FaxBox ID or Tenant ID
	FaxBoxID *uint  `json:"fax_box_id,omitempty" gorm:"index"`
	TenantID *uint  `json:"tenant_id,omitempty" gorm:"index"`

	Name         string `json:"name"`
	EndpointType string `json:"endpoint_type" gorm:"not null"` // email, webhook, extension (gateway: F2c)
	Endpoint     string `json:"endpoint" gorm:"not null"`      // addresses (comma-separated), URL, or extension number
	// Priority orders the ladder, lowest first; 666 never delivers and
	// 999 is the last resort.
	Priority uint `json:"priority" gorm:"default:0"`
	// Events is which faxes it hears about: "received", "sent" (a sent
	// fax's outcome) or "all".
	Events string `json:"events" gorm:"size:16;default:'received'"`
	// EmailKind: "full" (report and document), "report" (report only) or
	// "full_failure" (report and document, only when sending failed).
	EmailKind string `json:"email_kind,omitempty" gorm:"size:16"`
	// Webhooks: the signing secret, and whether the document goes inline
	// (base64) rather than as a download link.
	Secret string `json:"-"`
	Inline bool   `json:"inline"`
	Bridge bool   `json:"bridge" gorm:"default:false"` // F2c

	Enabled bool `json:"enabled" gorm:"default:true"`
}

// FaxJob represents a fax send/receive job with full lifecycle tracking
// Ported from gofaxserver's FaxJob with DB persistence for results
type FaxJob struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	TenantID uint  `json:"tenant_id" gorm:"index;not null"`
	FaxBoxID *uint `json:"fax_box_id,omitempty" gorm:"index"` // nullable for inbound to unknown box

	// Direction
	Direction string `json:"direction" gorm:"not null;default:'inbound'"` // inbound, outbound

	// Call info (from gofaxserver FaxJob)
	CallerNumber string `json:"caller_number"`
	CalleeNumber string `json:"callee_number"`
	CallerIDName string `json:"caller_id_name"`
	Header       string `json:"header"` // Fax page header text

	// Status tracking (from gofaxserver queue phases)
	Status string `json:"status" gorm:"not null;default:'queued'"` // queued, routing, sending, receiving, bridging, complete, failed, waiting
	Phase  string `json:"phase"`                                   // ROUTED, BRIDGING, RECEIVING, SENDING, WAITING, DONE

	// File info
	FileName         string `json:"file_name"`     // Path to TIFF file on disk
	PDFFileName      string `json:"pdf_file_name"` // Path to converted PDF
	Pages            int    `json:"pages" gorm:"default:0"`
	TransferredPages int    `json:"transferred_pages" gorm:"default:0"`
	FileSize         int64  `json:"file_size"` // Bytes

	// Retry tracking (from gofaxserver queue retry logic)
	Attempts    int        `json:"attempts" gorm:"default:0"`
	MaxRetries  int        `json:"max_retries" gorm:"default:3"`
	LastError   string     `json:"last_error"`
	NextRetryAt *time.Time `json:"next_retry_at,omitempty"`

	// Result details (from gofaxlib FaxResult)
	CallUUID     *uuid.UUID `json:"call_uuid,omitempty" gorm:"type:uuid"`
	Success      bool       `json:"success" gorm:"default:false"`
	HangupCause  string     `json:"hangup_cause"`
	RemoteID     string     `json:"remote_id"`     // Remote station ID
	LocalID      string     `json:"local_id"`      // Local station ID
	TransferRate uint       `json:"transfer_rate"` // bps
	ECM          bool       `json:"ecm"`           // Error Correction Mode used
	T38Status    string     `json:"t38_status"`    // negotiated, rejected, etc.
	ResultCode   int        `json:"result_code"`
	ResultText   string     `json:"result_text"`

	// Timestamps
	StartedAt   *time.Time `json:"started_at,omitempty"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`

	// Source info (from gofaxserver)
	SourceType string `json:"source_type"` // gateway, api, webhook
	SourceID   string `json:"source_id"`   // gateway name, API user, etc.

	// Endpoint used
	EndpointType string `json:"endpoint_type"` // gateway, webhook, email
	EndpointName string `json:"endpoint_name"` // What endpoint was used for delivery

	// Sending: who sent it, the worker's lease, and a cancel request.
	SentBy *uint `json:"sent_by,omitempty" gorm:"index"`
	// SenderEmail is where notices about the fax go when it came in by
	// email (email-to-fax) rather than from a user.
	SenderEmail  string     `json:"sender_email,omitempty"`
	ClaimedUntil *time.Time `json:"-" gorm:"index"`
	Subject      string     `json:"subject,omitempty"`

	// Inbox state for received faxes
	ReadAt  *time.Time `json:"read_at,omitempty"`
	Partial bool       `json:"partial"` // some pages arrived, then the call failed

	// FaxBox relation
	FaxBox *FaxBox `json:"fax_box,omitempty" gorm:"foreignKey:FaxBoxID"`

	// Legs is every leg of the job, oldest first (GetFaxJob fills it).
	Legs []FaxAttempt `json:"legs,omitempty" gorm:"-"`
}

// Fax attempt kinds: one row per leg of a job.
const (
	FaxLegReception    = "reception"    // a fax call received into a box
	FaxLegTransmission = "transmission" // a txfax attempt
	FaxLegBridge       = "bridge"       // a T.38/G.711 gateway call (no file)
	FaxLegDelivery     = "delivery"     // email, webhook, inbox or extension delivery
	FaxLegNotify       = "notify"       // a status notification
)

// Fax attempt outcomes.
const (
	FaxOutcomeSuccess = "success"
	FaxOutcomeFailure = "failure"
	FaxOutcomePartial = "partial"
	FaxOutcomeSkipped = "skipped"
)

// FaxAttempt is one leg of a fax job: a call (reception, transmission,
// bridge) or a delivery. A job's outcome is derived from its legs.
type FaxAttempt struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	CreatedAt time.Time `json:"created_at"`
	FaxJobID  uint      `json:"fax_job_id" gorm:"index;not null"`
	TenantID  uint      `json:"tenant_id" gorm:"index;not null"`

	Kind     string     `json:"kind" gorm:"size:16;not null"`
	Channel  string     `json:"channel,omitempty" gorm:"size:16"` // delivery: email, webhook, inbox, extension
	Target   string     `json:"target,omitempty"`                 // delivery: where it went
	Attempt  int        `json:"attempt"`
	CallUUID *uuid.UUID `json:"call_uuid,omitempty" gorm:"type:uuid;index"`
	Gateway  string     `json:"gateway,omitempty"`

	// Negotiation
	UsedT38       bool   `json:"used_t38"`
	T38Status     string `json:"t38_status,omitempty"`
	ECM           bool   `json:"ecm"`
	V17Disabled   bool   `json:"v17_disabled"`
	TransferRate  int    `json:"transfer_rate"`
	Negotiations  int    `json:"negotiations"`
	RemoteID      string `json:"remote_id,omitempty"`
	PolicyRuleIDs string `json:"policy_rule_ids,omitempty"` // comma-separated: the rules that decided this leg
	Policy        string `json:"policy,omitempty"`          // what was asked for, e.g. "t38 off (rule 4), ecm on, v17 on"
	T38Requested  bool   `json:"t38_requested"`

	// Result
	Outcome          string `json:"outcome" gorm:"size:16"`
	Pages            int    `json:"pages"`
	TransferredPages int    `json:"transferred_pages"`
	BadRows          int    `json:"bad_rows"`
	HangupCause      string `json:"hangup_cause,omitempty"`
	ResultCode       int    `json:"result_code"`
	ResultText       string `json:"result_text,omitempty"`
	ResultVars       string `json:"result_vars,omitempty" gorm:"type:text"`  // the call's fax_* variables, JSON
	PageResults      string `json:"page_results,omitempty" gorm:"type:text"` // one entry per page, JSON

	StartedAt *time.Time `json:"started_at,omitempty"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
}

func (f *FaxJob) BeforeCreate(tx *gorm.DB) error {
	if f.UUID == uuid.Nil {
		f.UUID = uuid.New()
	}
	return nil
}

// FaxPageResult stores per-page results from SpanDSP (from gofaxlib PageResult)
type FaxPageResult struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	CreatedAt time.Time `json:"created_at"`
	FaxJobID  uint      `json:"fax_job_id" gorm:"index;not null"`

	Page             uint   `json:"page"`
	BadRows          uint   `json:"bad_rows"`
	LongestBadRowRun uint   `json:"longest_bad_row_run"`
	EncodingName     string `json:"encoding_name"`
	ImageSize        uint   `json:"image_size"` // bytes
	ImageWidth       uint   `json:"image_width"`
	ImageHeight      uint   `json:"image_height"`
	ImageResX        uint   `json:"image_res_x"`
	ImageResY        uint   `json:"image_res_y"`
}

// FaxNotificationLog tracks notification delivery (email, webhook) for a fax
type FaxNotificationLog struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	CreatedAt time.Time `json:"created_at"`
	FaxJobID  uint      `json:"fax_job_id" gorm:"index;not null"`

	Type      string     `json:"type"`      // email, webhook
	Recipient string     `json:"recipient"` // Email address or webhook URL
	Status    string     `json:"status"`    // sent, failed, pending
	Attempts  int        `json:"attempts"`
	LastError string     `json:"last_error"`
	SentAt    *time.Time `json:"sent_at,omitempty"`
}

// FaxStats provides aggregated fax statistics for a tenant or fax box
type FaxStats struct {
	TotalInbound       int64 `json:"total_inbound"`
	TotalOutbound      int64 `json:"total_outbound"`
	SuccessfulInbound  int64 `json:"successful_inbound"`
	SuccessfulOutbound int64 `json:"successful_outbound"`
	FailedInbound      int64 `json:"failed_inbound"`
	FailedOutbound     int64 `json:"failed_outbound"`
	PendingJobs        int64 `json:"pending_jobs"`
	TotalPages         int64 `json:"total_pages"`
}

// Outbound fax job statuses.
const (
	FaxStatusQueued    = "queued"    // waiting for the worker
	FaxStatusSending   = "sending"   // a call is in progress
	FaxStatusRetry     = "retry"     // failed, will try again at next_retry_at
	FaxStatusComplete  = "complete"  // sent (or received)
	FaxStatusFailed    = "failed"    // gave up
	FaxStatusCancelled = "cancelled" // stopped by a user
)

// FaxPrepared is a document turned into fax pages, waiting to be sent: the
// first step of sending. It belongs to the user who prepared it and
// expires after an hour.
type FaxPrepared struct {
	ID        uint      `json:"-" gorm:"primaryKey"`
	UUID      uuid.UUID `json:"id" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time `json:"created_at"`
	TenantID  uint      `json:"-" gorm:"index;not null"`
	UserID    uint      `json:"-" gorm:"index"`
	Dir       string    `json:"-"`                 // folder with doc.pdf, fax.tif and page previews
	Pages     int       `json:"pages"`             // including the cover page
	PageSize  string    `json:"page_size"`         // letter or a4
	Names     string    `json:"names"`             // the uploaded file names, comma-separated
	Subject   string    `json:"subject,omitempty"` // from the cover page
	HasCover  bool      `json:"has_cover"`
	ExpiresAt time.Time `json:"expires_at" gorm:"index"`
}
