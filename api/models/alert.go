package models

import (
	"net/mail"
	"strings"
	"time"

	"gorm.io/gorm"
)

// What an alert is about.
const (
	AlertQueueWait  = "queue_wait"       // someone waits too long
	AlertQueueShare = "queue_share"      // too few answered in time today
	AlertTrunk      = "trunk"            // calls can't go by it
	AlertAttack     = "attack"           // addresses were banned
	AlertGuessing   = "attack_extension" // one tried an extension there is
)

// Alert is something wrong that admins are told of when it starts and when
// it is over (services/alerts). The bell shows it for as long as it lasts.
// Trouble with the servers themselves is a ServerAlert.
type Alert struct {
	ID       uint   `gorm:"primaryKey"`
	TenantID uint   `gorm:"not null;default:0;index"` // 0 is the provider's
	Kind     string `gorm:"size:32;not null;index:idx_alerts_subject,priority:1"`
	Ref      string `gorm:"size:255;not null;index:idx_alerts_subject,priority:2"` // which queue, trunk or extension
	Server   string `gorm:"size:255;not null;default:''"`                          // the one that sees it, "" when any does

	Title string `gorm:"size:300"`
	Text  string `gorm:"size:2000"`
	Over  string `gorm:"size:300"`  // what to say when it is over
	Link  string `gorm:"size:300"`  // the page about it, /admin/… or /system/…
	Also  string `gorm:"size:1000"` // who else gets the emails

	Since     time.Time  // when it was first seen
	Seen      time.Time  // when it was last seen
	FineSince *time.Time // when it was first seen to be right again
	RaisedAt  *time.Time `gorm:"index"` // when it had lasted long enough to tell
	OverAt    *time.Time `gorm:"index"`
	ToldAt    *time.Time // the email about it
	OverTold  *time.Time // and the one that it is over
}

// AlertDays is how long alerts that are over are kept.
const AlertDays = 7

// OpenAlerts are a tenant's alerts that last, or the provider's own (0).
func OpenAlerts(db *gorm.DB, tenantID uint) (out []Alert, err error) {
	return out, db.Where("tenant_id = ? AND raised_at IS NOT NULL AND over_at IS NULL", tenantID).Order("raised_at DESC").Find(&out).Error
}

// TenantAdminEmails are the addresses of a tenant's admins who may sign in.
func TenantAdminEmails(db *gorm.DB, tenantID uint) (to []string, err error) {
	return to, db.Model(&User{}).Distinct("email").Where("tenant_id = ? AND role = ? AND enabled = ? AND email <> ''", tenantID, RoleTenantAdmin, true).Pluck("email", &to).Error
}

// ReadEmails splits a list of addresses. bad is the first that isn't one.
func ReadEmails(list string) (out []string, bad string) {
	for _, s := range strings.FieldsFunc(list, func(r rune) bool { return strings.ContainsRune(",; \r\n\t", r) }) {
		a, err := mail.ParseAddress(s)
		if err != nil || a.Address != s {
			return nil, s
		}
		out = append(out, s)
	}
	return out, ""
}

// QueueShare is how many of a queue's calls today were answered in time.
type QueueShare struct {
	QueueID uint  `json:"-"`
	Calls   int64 `json:"calls"` // that ended, callbacks left out
	Within  int64 `json:"within"`
}

// Percent is the share of calls answered in time, as the reports round it.
func (s QueueShare) Percent() float64 {
	if s.Calls == 0 {
		return 0
	}
	return float64(s.Within*1000/s.Calls) / 10
}

// DayStart is when the tenant's day began.
func DayStart(db *gorm.DB, tenantID uint, now time.Time) time.Time {
	t := now.In(TenantLocation(db, tenantID))
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

// QueueShares is that of each of a tenant's queues that had calls since from,
// by each queue's own time to answer.
func QueueShares(db *gorm.DB, tenantID uint, from time.Time) (map[uint]QueueShare, error) {
	var rows []QueueShare
	err := db.Table("queue_visits").Joins("JOIN queues ON queues.id = queue_visits.queue_id").
		Where("queue_visits.tenant_id = ? AND joined_at >= ? AND outcome <> '' AND callback = ?", tenantID, from, false).
		Select("queue_id, COUNT(*) AS calls, COALESCE(SUM(CASE WHEN outcome = ? AND wait_sec <= queues.answer_within THEN 1 ELSE 0 END), 0) AS within", VisitAnswered).
		Group("queue_id").Scan(&rows).Error
	out := map[uint]QueueShare{}
	for _, r := range rows {
		out[r.QueueID] = r
	}
	return out, err
}
