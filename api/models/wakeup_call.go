package models

import (
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Wake-up call recurrence.
const (
	WakeupOnce     = "once"
	WakeupDaily    = "daily"
	WakeupWeekdays = "weekdays"
)

// Wake-up call status. Pending and active calls are both waiting to ring;
// the form offers both, so both are honoured.
const (
	WakeupPending   = "pending"
	WakeupActive    = "active"
	WakeupCompleted = "completed"
	WakeupFailed    = "failed"
	WakeupCancelled = "cancelled"
)

// WakeupCall rings an extension (usually a guest room) at a set time and plays
// a wake-up message. It is stored, not handed to FreeSWITCH's in-memory
// scheduler, so it survives restarts. Time and Date are wall-clock values in
// the tenant's time zone; NextRunAt is the instant they resolve to.
type WakeupCall struct {
	ID         uint           `json:"id" gorm:"primaryKey"`
	UUID       uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex"`
	CreatedAt  time.Time      `json:"created_at"`
	UpdatedAt  time.Time      `json:"updated_at"`
	DeletedAt  gorm.DeletedAt `json:"-" gorm:"index"`
	TenantID   uint           `json:"tenant_id" gorm:"index;not null"`
	Extension  string         `json:"extension" gorm:"not null"`
	Time       string         `json:"time" gorm:"not null"` // HH:MM
	Date       *string        `json:"date"`                 // YYYY-MM-DD, first (or only) day; empty = next occurrence
	Recurrence string         `json:"recurrence" gorm:"default:'once'"`
	Status     string         `json:"status" gorm:"index;default:'pending'"`
	NextRunAt  *time.Time     `json:"next_run_at" gorm:"index"`
	LastRunAt  *time.Time     `json:"last_run_at"`
	LastResult string         `json:"last_result"`
}

func (w *WakeupCall) BeforeCreate(tx *gorm.DB) error {
	if w.UUID == uuid.Nil {
		w.UUID = uuid.New()
	}
	return nil
}

// Waiting reports whether the call is still due to ring.
func (w *WakeupCall) Waiting() bool {
	return w.Status == WakeupPending || w.Status == WakeupActive
}

// Validate checks the fields a client sends.
func (w *WakeupCall) Validate() error {
	if w.Extension == "" {
		return fmt.Errorf("extension is required")
	}
	for _, r := range w.Extension {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '-' || r == '_' || r == '.') {
			return fmt.Errorf("extension may only use letters, digits, '-', '_' and '.'")
		}
	}
	if _, err := time.Parse("15:04", w.Time); err != nil {
		return fmt.Errorf("time must be HH:MM")
	}
	if w.Date != nil && *w.Date != "" {
		if _, err := time.Parse("2006-01-02", *w.Date); err != nil {
			return fmt.Errorf("date must be YYYY-MM-DD")
		}
	}
	switch w.Recurrence {
	case WakeupOnce, WakeupDaily, WakeupWeekdays:
	default:
		return fmt.Errorf("recurrence must be once, daily or weekdays")
	}
	switch w.Status {
	case WakeupPending, WakeupActive, WakeupCompleted, WakeupFailed, WakeupCancelled:
	default:
		return fmt.Errorf("unknown status %q", w.Status)
	}
	return nil
}

// NextRun is the first time after `after` this call should ring, in loc.
// It answers nil when there is none (a one-time call whose moment has passed).
func (w *WakeupCall) NextRun(after time.Time, loc *time.Location) *time.Time {
	hm, err := time.Parse("15:04", w.Time)
	if err != nil {
		return nil
	}
	local := after.In(loc)
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	if w.Date != nil && *w.Date != "" {
		if d, err := time.ParseInLocation("2006-01-02", *w.Date, loc); err == nil && d.After(day) {
			day = d
		}
	}
	explicitDate := w.Date != nil && *w.Date != ""
	for i := 0; i < 8; i++ {
		at := time.Date(day.Year(), day.Month(), day.Day(), hm.Hour(), hm.Minute(), 0, 0, loc)
		if at.After(after) && w.ringsOn(at.Weekday()) {
			return &at
		}
		if w.Recurrence == WakeupOnce && explicitDate {
			return nil // the given day has passed
		}
		day = day.AddDate(0, 0, 1)
	}
	return nil
}

func (w *WakeupCall) ringsOn(d time.Weekday) bool {
	if w.Recurrence == WakeupWeekdays {
		return d != time.Saturday && d != time.Sunday
	}
	return true
}
