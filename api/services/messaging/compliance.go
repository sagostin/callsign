package messaging

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"callsign/models"
	"callsign/services/events"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Keyword kinds.
const (
	KeywordStop  = "stop"
	KeywordStart = "start"
	KeywordHelp  = "help"
)

var keywords = map[string]string{
	"STOP": KeywordStop, "STOPALL": KeywordStop, "UNSUBSCRIBE": KeywordStop, "CANCEL": KeywordStop,
	"END": KeywordStop, "QUIT": KeywordStop, "OPTOUT": KeywordStop,
	"START": KeywordStart, "UNSTOP": KeywordStart, "OPTIN": KeywordStart,
	"HELP": KeywordHelp, "INFO": KeywordHelp,
}

// autoReplyCooldown: the same automatic reply goes from a number to a
// person at most once in this time, so two auto-responders can't loop.
const autoReplyCooldown = time.Hour

// Keyword reports whether a text is only a keyword ("Stop", "STOP.",
// " stop "), and which kind. Words inside a longer text don't count.
func Keyword(text string) (kind, word string) {
	w := strings.ToUpper(strings.TrimFunc(text, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsPunct(r) }))
	w = strings.ReplaceAll(w, " ", "")
	if k, ok := keywords[w]; ok {
		return k, w
	}
	return "", ""
}

// ErrOptedOut: the person texted STOP to this number.
var ErrOptedOut = errors.New("this person has opted out of texts from this number (they texted STOP); they can text START to opt back in")

// OptedOut reports whether peer opted out of texts from number.
func OptedOut(db *gorm.DB, tenantID uint, number, peer string) bool {
	var n int64
	db.Model(&models.MessagingOptOut{}).Where("tenant_id = ? AND number IN ? AND peer IN ?", tenantID, NumberCandidates(number), NumberCandidates(peer)).Count(&n)
	return n > 0
}

// TenantMessagingSettings are the tenant's texting rules, or the
// defaults. Empty reply texts fall back to the default wording.
func TenantMessagingSettings(db *gorm.DB, tenantID uint) models.MessagingSettings {
	d := models.DefaultMessagingSettings()
	var s models.MessagingSettings
	if db.Where("tenant_id = ?", tenantID).First(&s).Error != nil {
		return d
	}
	if strings.TrimSpace(s.StopReply) == "" {
		s.StopReply = d.StopReply
	}
	if strings.TrimSpace(s.StartReply) == "" {
		s.StartReply = d.StartReply
	}
	if strings.TrimSpace(s.HelpReply) == "" {
		s.HelpReply = d.HelpReply
	}
	return s
}

// handleKeyword acts on an inbound keyword: records or clears the
// opt-out, tells the tenant's integrations, and sends the automatic
// reply (unless the carrier answers these itself, the tenant turned
// replies off, or one went recently). The text itself is still
// delivered as usual. With quiet (texting is off) only the opt-out is kept.
func (m *Manager) handleKeyword(conn *models.MessagingProvider, tenantID uint, number, peer, text string, quiet bool) {
	kind, word := Keyword(text)
	if kind == "" {
		return
	}
	number = E164(m.DB, tenantID, number)
	switch kind {
	case KeywordStop:
		m.DB.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.MessagingOptOut{TenantID: tenantID, Number: number, Peer: peer, Keyword: word})
	case KeywordStart:
		m.DB.Where("tenant_id = ? AND number = ? AND peer = ?", tenantID, number, peer).Delete(&models.MessagingOptOut{})
	}
	if quiet {
		return
	}
	if kind != KeywordHelp {
		events.Publish(m.DB, tenantID, events.MessageOptOut, map[string]interface{}{
			"number": number, "peer": peer, "opted_out": kind == KeywordStop, "keyword": word, "at": time.Now().UTC(),
		}, events.Options{Numbers: []string{number}})
	}
	if conn != nil && conn.HandlesOptOut {
		return
	}
	s := TenantMessagingSettings(m.DB, tenantID)
	if !s.AutoReplies {
		return
	}
	body := map[string]string{KeywordStop: s.StopReply, KeywordStart: s.StartReply, KeywordHelp: s.HelpReply}[kind]
	if !m.claimAutoReply(tenantID, number, peer, kind, time.Now()) {
		return
	}
	var t models.Tenant
	m.DB.Select("id", "name").First(&t, tenantID)
	body = strings.ReplaceAll(body, "{name}", t.Name)
	if err := m.Send(Outbound{TenantID: tenantID, From: number, To: peer, Body: body, AutoReply: true}); err != nil {
		log.WithError(err).WithField("tenant_id", tenantID).Warn("Messaging: could not send the " + kind + " reply")
	}
}

// claimAutoReply records that a reply goes now, unless the same reply
// went within the cooldown. Safe with several API replicas: only one
// update or insert wins.
func (m *Manager) claimAutoReply(tenantID uint, number, peer, kind string, now time.Time) bool {
	return m.claimReply(tenantID, number, peer, kind, autoReplyCooldown, now)
}

// ClaimMissedText records that a caller is sent the missed-call text now,
// unless they had it lately.
func (m *Manager) ClaimMissedText(tenantID uint, number, peer string, now time.Time) bool {
	return m.claimReply(tenantID, number, peer, "missed", models.MissedTextEvery, now)
}

func (m *Manager) claimReply(tenantID uint, number, peer, kind string, every time.Duration, now time.Time) bool {
	res := m.DB.Model(&models.MessagingAutoReply{}).
		Where("tenant_id = ? AND number = ? AND peer = ? AND kind = ? AND last_sent_at < ?", tenantID, number, peer, kind, now.Add(-every)).
		Update("last_sent_at", now)
	if res.RowsAffected == 1 {
		return true
	}
	res = m.DB.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.MessagingAutoReply{TenantID: tenantID, Number: number, Peer: peer, Kind: kind, LastSentAt: now})
	return res.Error == nil && res.RowsAffected == 1
}

// LimitError: the tenant's plan allows no more texts in this period.
type LimitError struct {
	Limit  int
	Period string // "a minute", "a day", "a month"
}

func (e *LimitError) Error() string {
	if e.Limit == 0 {
		return "Your plan doesn't include sending texts"
	}
	unit := "texts"
	if e.Limit == 1 {
		unit = "text"
	}
	return fmt.Sprintf("Your plan allows %d %s %s; try again later", e.Limit, unit, e.Period)
}

// TextUsage is how many texts the tenant sent this minute, day and
// month, with its plan's limits (-1 unlimited).
type TextUsage struct {
	Minute      int `json:"minute"`
	Day         int `json:"day"`
	Month       int `json:"month"`
	MinuteLimit int `json:"minute_limit"`
	DayLimit    int `json:"day_limit"`
	MonthLimit  int `json:"month_limit"`
}

// UsageOf counts the tenant's texts (queued sends, not replies to STOP
// or HELP) in its time zone.
func UsageOf(db *gorm.DB, tenantID uint, now time.Time) TextUsage {
	u := TextUsage{MinuteLimit: -1, DayLimit: -1, MonthLimit: -1}
	var t models.Tenant
	if db.Select("id", "profile_id").First(&t, tenantID).Error == nil && t.ProfileID != nil {
		var p models.TenantProfile
		if db.First(&p, *t.ProfileID).Error == nil {
			u.MinuteLimit, u.DayLimit, u.MonthLimit = limitOrNone(p.MaxTextsMinute), limitOrNone(p.MaxTextsDay), limitOrNone(p.MaxTextsMonth)
		}
	}
	local := now.In(models.TenantLocation(db, tenantID))
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, local.Location())
	month := time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, local.Location())
	count := func(since time.Time) int {
		var n int64
		// UTC bounds: the tenant's zone only picks where the day starts.
		db.Model(&models.MessageQueueItem{}).Where("tenant_id = ? AND created_at >= ? AND auto_reply = ?", tenantID, since.UTC(), false).Count(&n)
		return int(n)
	}
	u.Minute, u.Day, u.Month = count(now.Add(-time.Minute)), count(day), count(month)
	return u
}

func limitOrNone(n int) int {
	if n < 0 {
		return -1
	}
	return n
}

// checkLimits refuses a send that would take the tenant past its plan.
func checkLimits(db *gorm.DB, tenantID uint, now time.Time) error {
	u := UsageOf(db, tenantID, now)
	switch {
	case u.MinuteLimit >= 0 && u.Minute >= u.MinuteLimit:
		return &LimitError{u.MinuteLimit, "a minute"}
	case u.DayLimit >= 0 && u.Day >= u.DayLimit:
		return &LimitError{u.DayLimit, "a day"}
	case u.MonthLimit >= 0 && u.Month >= u.MonthLimit:
		return &LimitError{u.MonthLimit, "a month"}
	}
	return nil
}
