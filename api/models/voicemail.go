package models

import (
	"os"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// VoicemailBox represents a voicemail box for an extension
type VoicemailBox struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	// Ownership
	TenantID    uint   `json:"tenant_id" gorm:"index;not null"`
	ExtensionID uint   `json:"extension_id" gorm:"index"`
	Extension   string `json:"extension" gorm:"index;not null"` // Extension number

	// Authentication
	Password string `json:"-"` // PIN (plain digits, like FusionPBX; entered on the phone)

	// Notifications
	Email string `json:"email"`
	// Per-mailbox values below are this mailbox's own settings; nil inherits
	// the tenant, plan or system value (settings.go).
	AttachFile       *bool `json:"attach_file"`
	EmailNotify      *bool `json:"email_notify"`
	DeleteAfterEmail *bool `json:"delete_after_email"`
	// TranscribeMode is transcription.voicemail_mode for this box.
	TranscribeMode     *string `json:"transcribe_mode" gorm:"size:16"`
	TranscriptionEmail bool    `json:"transcription_email" gorm:"default:false"`

	// Settings
	Enabled          bool   `json:"enabled" gorm:"default:true"`
	GreetingPath     string `json:"greeting_path"` // Custom greeting file
	GreetingType     string `json:"greeting_type"` // name, unavailable, busy
	MaxMessages      *int   `json:"max_messages"`
	MaxMessageSecs   *int   `json:"max_message_secs"`
	SkipInstructions *bool  `json:"skip_instructions"`
	// PinFromOwnEndpoint is voicemail.pin_from_own_endpoint for this box
	// ("required" or "skip"); nil inherits.
	PinFromOwnEndpoint *string `json:"pin_from_own_endpoint" gorm:"size:16"`

	// Stats
	NewMessages   int `json:"new_messages" gorm:"default:0"`
	SavedMessages int `json:"saved_messages" gorm:"default:0"`

	// Relations
	Messages []VoicemailMessage `json:"messages,omitempty" gorm:"foreignKey:BoxID"`
}

// BeforeCreate generates UUID
func (v *VoicemailBox) BeforeCreate(tx *gorm.DB) error {
	v.UUID = uuid.New()
	return nil
}

// VoicemailMessage represents a voicemail message
type VoicemailMessage struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	// Ownership
	BoxID    uint `json:"box_id" gorm:"index;not null"`
	TenantID uint `json:"tenant_id" gorm:"index;not null"`

	// Caller Info
	CallerIDName   string `json:"caller_id_name"`
	CallerIDNumber string `json:"caller_id_number"`

	// Message Info
	Duration      int       `json:"duration"` // Seconds
	FilePath      string    `json:"file_path"`
	FileSize      int64     `json:"file_size"`
	Transcription string    `json:"transcription,omitempty"`
	RecordedAt    time.Time `json:"recorded_at"`

	// Transcript state: "" (never transcribed), or an AI job state
	// (queued, running, done, failed, skipped). See services/transcription.
	TranscriptionStatus   string     `json:"transcription_status" gorm:"size:16;default:''"`
	TranscriptionError    string     `json:"transcription_error,omitempty"`
	TranscriptionLanguage string     `json:"transcription_language,omitempty" gorm:"size:16"`
	TranscribedAt         *time.Time `json:"transcribed_at,omitempty"`
	// TranscriptionSegments is the transcript's timed segments as JSON.
	TranscriptionSegments string `json:"-" gorm:"type:text"`

	// AI summary state, as for the transcript. Summary is the gist and
	// SummaryUrgency low, normal or high; the whole summary is a
	// TranscriptSummary row.
	SummaryStatus  string     `json:"summary_status" gorm:"size:16;default:''"`
	SummaryError   string     `json:"summary_error,omitempty"`
	Summary        string     `json:"summary,omitempty" gorm:"type:text"`
	SummaryUrgency string     `json:"summary_urgency,omitempty" gorm:"size:8"`
	SummarizedAt   *time.Time `json:"summarized_at,omitempty"`

	// Status
	IsNew       bool       `json:"is_new" gorm:"default:true;index"`
	IsUrgent    bool       `json:"is_urgent" gorm:"default:false"`
	ReadAt      *time.Time `json:"read_at,omitempty"`
	ForwardedTo string     `json:"forwarded_to,omitempty"`

	// FreeSWITCH reference
	ChannelUUID string `json:"channel_uuid"` // For correlation
}

// BeforeCreate generates UUID
func (v *VoicemailMessage) BeforeCreate(tx *gorm.DB) error {
	v.UUID = uuid.New()
	return nil
}

// MarkAsRead marks the message as read
func (v *VoicemailMessage) MarkAsRead(db *gorm.DB) error {
	now := time.Now()
	v.IsNew = false
	v.ReadAt = &now
	return db.Save(v).Error
}

// Recount sets the box's new/saved counters from its messages and returns
// them. Counters are derived rather than incremented so they can't drift
// (deletes, forwards and the portal all change messages).
func (b *VoicemailBox) Recount(db *gorm.DB) (newMsgs, savedMsgs int) {
	var n, s int64
	db.Model(&VoicemailMessage{}).Where("box_id = ? AND is_new = ?", b.ID, true).Count(&n)
	db.Model(&VoicemailMessage{}).Where("box_id = ? AND is_new = ?", b.ID, false).Count(&s)
	b.NewMessages, b.SavedMessages = int(n), int(s)
	db.Model(&VoicemailBox{}).Where("id = ?", b.ID).
		Updates(map[string]interface{}{"new_messages": b.NewMessages, "saved_messages": b.SavedMessages})
	return b.NewMessages, b.SavedMessages
}

// RemoveVoicemailFileIfUnused deletes a message's audio file unless another
// message still points at it (forwarded copies share the file). Call it
// after deleting the message row.
func RemoveVoicemailFileIfUnused(db *gorm.DB, path string) {
	if path == "" {
		return
	}
	var n int64
	db.Model(&VoicemailMessage{}).Where("file_path = ?", path).Count(&n)
	if n == 0 {
		os.Remove(path)
	}
}
