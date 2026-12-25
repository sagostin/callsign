package models

import "time"

// LiveStream is a call whose audio is (meant to be) streaming to CallSign
// through mod_ws_bridge. Rows outlive an API or FreeSWITCH restart so the
// stream can be started again; they go when the call ends or someone stops
// the stream.
type LiveStream struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	TenantID  uint      `json:"tenant_id" gorm:"index;not null"`
	CallUUID  string    `json:"call_uuid" gorm:"size:64;uniqueIndex;not null"`
	StartedBy string    `json:"started_by" gorm:"size:32"` // "automatic", "user", "api"
	StartedAt time.Time `json:"started_at"`
	// State: starting (waiting for the socket), streaming, failed.
	State string `json:"state" gorm:"size:16"`
	Error string `json:"error,omitempty" gorm:"size:255"`
}

// LiveStream states.
const (
	LiveStreamStarting  = "starting"
	LiveStreamStreaming = "streaming"
	LiveStreamFailed    = "failed"
)
