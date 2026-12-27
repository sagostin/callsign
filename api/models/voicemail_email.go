package models

import "time"

// How a voicemail email went.
const (
	VoicemailEmailSent   = "sent" // the mail server took it
	VoicemailEmailFailed = "failed"
)

// VoicemailEmailKeep is how long the record of an email is kept.
const VoicemailEmailKeep = 90 * 24 * time.Hour

// VoicemailEmail records the email about one voice message: its last try,
// and how many there were.
type VoicemailEmail struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	CreatedAt time.Time `json:"created_at"`
	TenantID  uint      `json:"-" gorm:"index:idx_vm_emails_tenant_tried;not null"`
	TriedAt   time.Time `json:"tried_at" gorm:"index:idx_vm_emails_tenant_tried"`
	MessageID uint      `json:"message_id" gorm:"uniqueIndex;not null"`

	Mailbox     string    `json:"mailbox"`
	MailboxName string    `json:"mailbox_name"`
	From        string    `json:"from"`
	FromName    string    `json:"from_name"`
	Duration    int       `json:"duration"`
	RecordedAt  time.Time `json:"recorded_at"`

	To     string `json:"to"`
	Status string `json:"status" gorm:"size:8"`
	Error  string `json:"error,omitempty"`
	Tries  int    `json:"tries"`
}
