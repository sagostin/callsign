package models

import "time"

// Fax endpoint types, events and email kinds.
const (
	FaxEndpointEmail     = "email"
	FaxEndpointWebhook   = "webhook"
	FaxEndpointExtension = "extension"

	FaxEventReceived = "received" // a fax arrived in a box
	FaxEventSent     = "sent"     // a sent fax was delivered
	FaxEventFailed   = "failed"   // a sent fax failed for good

	FaxEmailFull        = "full"
	FaxEmailReport      = "report"
	FaxEmailFullFailure = "full_failure"

	// FaxPriorityNever keeps an endpoint without delivering to it.
	FaxPriorityNever = 666
)

// Fax delivery statuses.
const (
	FaxDeliveryWaiting = "waiting" // a later rung: runs only if every earlier one fails
	FaxDeliveryPending = "pending" // due at NextAt
	FaxDeliveryDone    = "done"
	FaxDeliveryFailed  = "failed"
	FaxDeliverySkipped = "skipped" // an earlier rung delivered
)

// FaxDelivery is one piece of delivery work for a fax: one endpoint (or
// one of the box's notify addresses, or the sender) for one event. Each
// try is also a delivery leg (FaxAttempt) on the job.
type FaxDelivery struct {
	ID         uint      `json:"id" gorm:"primaryKey"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
	TenantID   uint      `json:"tenant_id" gorm:"index;not null"`
	FaxJobID   uint      `json:"fax_job_id" gorm:"index;not null"`
	EndpointID *uint     `json:"endpoint_id,omitempty" gorm:"index"`

	Event     string `json:"event" gorm:"size:16;not null"`
	Channel   string `json:"channel" gorm:"size:16;not null"` // email, webhook, extension
	Target    string `json:"target"`
	EmailKind string `json:"email_kind,omitempty" gorm:"size:16"`
	// Ladder deliveries fall back rung by rung; the box's notify
	// addresses and the sender's email aren't on the ladder.
	Ladder bool `json:"ladder"`
	Level  uint `json:"level"`

	Status    string     `json:"status" gorm:"size:16;not null;index"`
	Attempts  int        `json:"attempts"`
	NextAt    *time.Time `json:"next_at,omitempty" gorm:"index"`
	LastError string     `json:"last_error,omitempty"`

	// DocToken signs the document link a webhook is given; it stops
	// working at DocExpires.
	DocToken   string     `json:"-" gorm:"size:64;index"`
	DocExpires *time.Time `json:"-"`

	ClaimedUntil *time.Time `json:"-" gorm:"index"`
}
