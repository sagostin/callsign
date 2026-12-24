package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Call request states.
const (
	CallReqRinging  = "ringing"  // the "from" phone is ringing
	CallReqAnswered = "answered" // it answered: connecting, or the message is playing
	CallReqFailed   = "failed"   // it never answered
	CallReqEnded    = "ended"
)

// Call request sources.
const (
	CallSourceAPI    = "api"
	CallSourcePortal = "portal"
)

// CallRequest is a call the PBX placed on request (POST /v1/calls, the
// portal's click-to-call): ring "from", then connect it to "to", or play
// it a message. UUID is the call_id, and the first leg's channel UUID, so
// its call record and the request share an id.
type CallRequest struct {
	ID        uint      `json:"-" gorm:"primaryKey"`
	UUID      uuid.UUID `json:"call_id" gorm:"type:uuid;uniqueIndex"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	TenantID  uint      `json:"-" gorm:"index;not null"`
	APIKeyID  uint      `json:"-" gorm:"index"`
	UserID    uint      `json:"-"`
	Source    string    `json:"source"`

	FromExtension string `json:"from_extension"`
	ToType        string `json:"to_type,omitempty"` // extension | number; empty: a message call
	ToTarget      string `json:"to_target,omitempty"`
	CallerIDName  string `json:"caller_id_name,omitempty"`
	AutoAnswer    bool   `json:"auto_answer"`
	TimeoutS      int    `json:"timeout_s"`
	Play          string `json:"play,omitempty"`
	Say           string `json:"say,omitempty"`

	Status     string     `json:"status" gorm:"index"`
	Cause      string     `json:"cause,omitempty"` // FreeSWITCH hangup cause
	AnsweredAt *time.Time `json:"answered_at,omitempty"`
	EndedAt    *time.Time `json:"ended_at,omitempty"`
	DurationS  int        `json:"duration_s,omitempty"`
}

func (r *CallRequest) BeforeCreate(tx *gorm.DB) error {
	if r.UUID == uuid.Nil {
		r.UUID = uuid.New()
	}
	return nil
}
