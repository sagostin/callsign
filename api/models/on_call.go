package models

import (
	"time"

	"gorm.io/gorm"
)

// How a person on an on-call list is told.
const (
	OnCallByCall = "call"
	OnCallByText = "text"
	OnCallByBoth = "both" // a text, and a call right after
)

// How often the list's first person changes.
const (
	OnCallRotateNever  = ""
	OnCallRotateDaily  = "daily"
	OnCallRotateWeekly = "weekly"
)

// OnCallContact is one person on a mailbox's on-call list.
type OnCallContact struct {
	Name   string `json:"name"`
	Number string `json:"number"` // an extension, or a full number
	By     string `json:"by"`
}

// OnCallList is who a mailbox tells about a new message, in order, until
// someone takes it.
type OnCallList struct {
	ID        uint      `json:"-" gorm:"primaryKey"`
	TenantID  uint      `json:"-" gorm:"index;not null"`
	BoxID     uint      `json:"-" gorm:"uniqueIndex;not null"`
	UpdatedAt time.Time `json:"updated_at"`

	Enabled  bool            `json:"enabled"`
	Contacts []OnCallContact `json:"contacts" gorm:"serializer:json"`
	// Rounds is how many times to go through the list.
	Rounds int `json:"rounds"`
	// WaitMinutes is how long a texted person has before the next one is
	// told, and the pause between rounds.
	WaitMinutes int `json:"wait_minutes"`

	// Rotation: the first person moves on by one each day or week, at
	// RotateHour in the tenant's time zone, counted from RotateFrom
	// (YYYY-MM-DD), the day the first person listed starts.
	Rotate     string `json:"rotate" gorm:"size:8"`
	RotateFrom string `json:"rotate_from" gorm:"size:10"`
	RotateHour int    `json:"rotate_hour"`

	// CallFrom and TextFrom are the tenant's numbers calls and texts to
	// outside numbers come from.
	CallFrom string `json:"call_from"`
	TextFrom string `json:"text_from"`
	// MissedEmail is told when nobody took a message.
	MissedEmail string `json:"missed_email"`
}

// OnCallListOf is a mailbox's list, with the defaults when it has none.
func OnCallListOf(db *gorm.DB, tenantID, boxID uint) (OnCallList, error) {
	l := OnCallList{TenantID: tenantID, BoxID: boxID, Rounds: 2, WaitMinutes: 5}
	err := db.Where("tenant_id = ? AND box_id = ?", tenantID, boxID).Limit(1).Find(&l).Error
	if l.Contacts == nil {
		l.Contacts = []OnCallContact{}
	}
	return l, err
}

// Order is the list as it stands at now (in the tenant's time zone): the
// person whose turn it is first, then those after them.
func (l *OnCallList) Order(now time.Time) []OnCallContact {
	n := len(l.Contacts)
	from, err := time.Parse("2006-01-02", l.RotateFrom)
	if n == 0 || err != nil || (l.Rotate != OnCallRotateDaily && l.Rotate != OnCallRotateWeekly) {
		return append([]OnCallContact{}, l.Contacts...)
	}
	// Calendar days, so clocks changing doesn't move the handover.
	y, m, d := now.Date()
	if now.Hour() < l.RotateHour {
		d--
	}
	shifts := int(time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Sub(from).Hours() / 24)
	if l.Rotate == OnCallRotateWeekly {
		if shifts < 0 {
			shifts -= 6 // round down
		}
		shifts /= 7
	}
	first := ((shifts % n) + n) % n
	return append(append([]OnCallContact{}, l.Contacts[first:]...), l.Contacts[:first]...)
}

// Where an alert stands.
const (
	OnCallWaiting   = "waiting" // for the next person's turn
	OnCallCalling   = "calling"
	OnCallTalking   = "talking"   // someone answered and is on the call
	OnCallTaken     = "taken"     // someone pressed 2
	OnCallListened  = "listened"  // someone opened or deleted the message
	OnCallMissed    = "missed"    // the whole list, and nobody took it
	OnCallCancelled = "cancelled" // stopped by hand, or turned off
)

// OnCallOpen are the states of an alert still going on.
var OnCallOpen = []string{OnCallWaiting, OnCallCalling, OnCallTalking}

// OnCallStep is one person told, and how it went.
type OnCallStep struct {
	At     time.Time `json:"at"`
	Name   string    `json:"name"`
	Number string    `json:"number"`
	By     string    `json:"by"`
	Result string    `json:"result"`
}

// OnCallAlert carries one message along the list. It keeps the list's order
// as it was when the message came in.
type OnCallAlert struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	CreatedAt time.Time `json:"created_at"`
	TenantID  uint      `json:"-" gorm:"index;not null"`
	BoxID     uint      `json:"-" gorm:"index;not null"`
	MessageID uint      `json:"message_id" gorm:"uniqueIndex;not null"`

	Mailbox     string    `json:"mailbox"`
	MailboxName string    `json:"mailbox_name"`
	From        string    `json:"from"`
	FromName    string    `json:"from_name"`
	Duration    int       `json:"duration"`
	RecordedAt  time.Time `json:"recorded_at"`

	Status string          `json:"status" gorm:"size:16;index"`
	Order  []OnCallContact `json:"-" gorm:"column:contact_order;serializer:json"`
	Rounds int             `json:"-"`
	// Step counts the people told so far, over all rounds.
	Step      int          `json:"step"`
	NextAt    *time.Time   `json:"next_at"`
	CallUUID  string       `json:"-" gorm:"index"`
	LineWaits int          `json:"-"` // tries put off for want of a free line
	Steps     []OnCallStep `json:"steps" gorm:"serializer:json"`
	TakenBy   string       `json:"taken_by"`
	ClosedAt  *time.Time   `json:"closed_at"`
	// DeleteMessage: the mailbox deletes messages once emailed, which waits
	// until the alert is over.
	DeleteMessage bool `json:"-"`
}

// Contact is whose turn it is.
func (a *OnCallAlert) Contact() (OnCallContact, bool) {
	if len(a.Order) == 0 || a.Step >= a.Rounds*len(a.Order) {
		return OnCallContact{}, false
	}
	return a.Order[a.Step%len(a.Order)], true
}
