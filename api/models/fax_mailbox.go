package models

import (
	"time"

	"github.com/lib/pq"
)

// FaxMailbox is a fax box's email-to-fax mailbox: CallSign checks it for
// new mail and faxes the attachments of messages from allowed senders to
// the numbers in the subject.
type FaxMailbox struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	TenantID  uint      `json:"tenant_id" gorm:"index;not null"`
	FaxBoxID  uint      `json:"fax_box_id" gorm:"uniqueIndex;not null"`
	Enabled   bool      `json:"enabled" gorm:"default:false"`

	// IMAP server
	Host     string `json:"host"`
	Port     int    `json:"port" gorm:"default:993"`
	Security string `json:"security" gorm:"size:16;default:'tls'"` // tls, starttls, none
	Username string `json:"username"`
	Password string `json:"-"` // sealed (encrypted when the server has a key)
	Folder   string `json:"folder" gorm:"default:'INBOX'"`

	// AllowedSenders are addresses (name@example.com) or whole domains
	// (@example.com) that may send faxes; mail from anyone else is ignored.
	AllowedSenders pq.StringArray `json:"allowed_senders" gorm:"type:text[]"`
	// CoverFromBody puts the email's text on a cover page.
	CoverFromBody bool `json:"cover_from_body" gorm:"default:true"`

	// Status
	LastCheckedAt *time.Time `json:"last_checked_at,omitempty"`
	LastError     string     `json:"last_error,omitempty"` // the last check's problem, "" when it worked
	LastNote      string     `json:"last_note,omitempty"`  // the last message handled, for the admin
	LastFaxAt     *time.Time `json:"last_fax_at,omitempty"`
}

// Mailbox security modes.
const (
	MailboxTLS      = "tls"
	MailboxStartTLS = "starttls"
	MailboxPlain    = "none"
)
