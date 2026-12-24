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
	// WakeupRinging: an attempt is under way. NextRunAt is then a lease:
	// if nothing reports back by then, the attempt counts as failed.
	WakeupRinging = "ringing"
)

// What a scheduled call is for. It picks the caller ID name and the
// default prompt.
const (
	PurposeWakeup   = "wakeup"
	PurposeReminder = "reminder"
	PurposeCheckIn  = "check_in"
)

// How an attempt, or a whole occurrence, ended.
const (
	OutcomeConfirmed = "confirmed" // answered and pressed 1
	OutcomeAnswered  = "answered"  // answered (without confirming, where asked to)
	OutcomeSnoozed   = "snoozed"
	OutcomeNoAnswer  = "no_answer"
	OutcomeBusy      = "busy"
	OutcomeFailed    = "failed" // the phone couldn't be reached
	OutcomeMissed    = "missed" // too late to ring (the PBX was down)
	OutcomeDND       = "dnd"    // skipped: the extension was on do not disturb
)

// Where a scheduled call was set.
const (
	SourcePortal      = "portal"
	SourceAPI         = "api"
	SourceFeatureCode = "feature_code"
)

// Limits on a scheduled call's settings.
const (
	MaxWakeupRetries = 5
	MaxWakeupSnoozes = 3
)

// WakeupCall rings an extension (usually a guest room) at a set time and plays
// a message: a wake-up call, a reminder or a lone-worker check-in. It can
// ask to press 1 to confirm or 2 to snooze, and tries again when nobody
// answers. It is stored, not handed to FreeSWITCH's in-memory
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

	Purpose string `json:"purpose" gorm:"default:'wakeup'"`
	// Prompt is a sound the tenant can play (IVR audio reference); empty
	// is the purpose's own message.
	Prompt     string `json:"prompt"`
	Confirm    bool   `json:"confirm"`     // press 1 to confirm, 2 to snooze
	SnoozeMin  int    `json:"snooze_min"`  // 0 = no snooze
	Retries    int    `json:"retries"`     // more tries when unanswered or unconfirmed
	RetryMin   int    `json:"retry_min"`   // minutes between tries
	RespectDND bool   `json:"respect_dnd"` // skip while the extension is on DND
	// The current occurrence: when it was due, tries and snoozes so far.
	OccurrenceAt *time.Time `json:"occurrence_at"`
	Attempts     int        `json:"attempts"`
	Snoozes      int        `json:"snoozes"`
	// Outcome is how the last finished occurrence ended.
	Outcome     string `json:"outcome"`
	Source      string `json:"source"`
	ExternalRef string `json:"external_ref" gorm:"index"` // the caller's own id, echoed in events
}

func (w *WakeupCall) BeforeCreate(tx *gorm.DB) error {
	if w.UUID == uuid.Nil {
		w.UUID = uuid.New()
	}
	return nil
}

// Waiting reports whether the call is still due to ring.
func (w *WakeupCall) Waiting() bool {
	return w.Status == WakeupPending || w.Status == WakeupActive || w.Status == WakeupRinging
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
	case WakeupPending, WakeupActive, WakeupCompleted, WakeupFailed, WakeupCancelled, WakeupRinging:
	default:
		return fmt.Errorf("unknown status %q", w.Status)
	}
	switch w.Purpose {
	case PurposeWakeup, PurposeReminder, PurposeCheckIn:
	default:
		return fmt.Errorf("purpose must be wakeup, reminder or check_in")
	}
	if w.Retries < 0 || w.Retries > MaxWakeupRetries {
		return fmt.Errorf("retries must be 0 to %d", MaxWakeupRetries)
	}
	if w.Retries > 0 && (w.RetryMin < 1 || w.RetryMin > 60) {
		return fmt.Errorf("minutes between tries must be 1 to 60")
	}
	if w.SnoozeMin < 0 || w.SnoozeMin > 60 {
		return fmt.Errorf("snooze must be 0 to 60 minutes")
	}
	if len(w.ExternalRef) > 100 {
		return fmt.Errorf("external_ref is at most 100 characters")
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
