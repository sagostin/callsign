package models

import "time"

// A tenant's move from one server to another, when several share the load.
const (
	MoveCopying   = "copying"   // its files, while it still works on the old one
	MoveWaiting   = "waiting"   // for its calls to end
	MoveFinishing = "finishing" // it works on the new one; what the old one still has follows
	MoveDone      = "done"
	MoveFailed    = "failed" // it stays where it was
	MoveCancelled = "cancelled"
)

// MoveOpen are the states of a move that isn't over.
var MoveOpen = []string{MoveCopying, MoveWaiting, MoveFinishing}

// TenantMove is one move. The new server does the work.
type TenantMove struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	CreatedAt time.Time `json:"created_at"`
	CreatedBy uint      `json:"created_by"`
	TenantID  uint      `json:"tenant_id" gorm:"index;not null"`
	From      string    `json:"from" gorm:"column:from_server;size:255;not null"`
	To        string    `json:"to" gorm:"column:to_server;size:255;not null"`
	// WhenIdle waits until nobody is on a call. Otherwise calls are cut off.
	WhenIdle   bool       `json:"when_idle" gorm:"not null;default:false"`
	Status     string     `json:"status" gorm:"size:16;not null;index"`
	Files      int        `json:"files"`                    // copied so far
	Problem    string     `json:"problem" gorm:"type:text"` // why it failed, or what it is stuck on
	SwitchedAt *time.Time `json:"switched_at"`              // since when it works on the new one
	FinishedAt *time.Time `json:"finished_at"`
}
