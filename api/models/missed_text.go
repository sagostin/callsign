package models

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
)

// MissedCallText is a number's text to callers nobody answered.
type MissedCallText struct {
	MissedTextOn bool `json:"missed_text_on" gorm:"not null;default:false"`
	// The wording, empty for the default. Closed is for calls outside the
	// hours, when there are any.
	MissedTextOpen   string `json:"missed_text_open" gorm:"type:text"`
	MissedTextClosed string `json:"missed_text_closed" gorm:"type:text"`
	// MissedTextHoursID is the time condition that says when they're open.
	MissedTextHoursID *uint `json:"missed_text_hours_id"`
	// MissedTextFromID is the texting number it comes from, nil for the
	// number that was called.
	MissedTextFromID *uint `json:"missed_text_from_id"`
}

// Default wording. {name} is the tenant, {person} the caller's first name.
const (
	DefaultMissedText       = "Hi {person}, this is {name}. Sorry we missed your call. Reply to this text and we'll get back to you. Reply STOP to stop texts."
	DefaultMissedTextClosed = "Hi {person}, this is {name}. We're closed right now. Reply to this text and we'll get back to you when we open. Reply STOP to stop texts."
)

// SenderMissedCall is the sender type of a missed-call text.
const SenderMissedCall = "missed_call"

const (
	// MaxAutoText is how long an automatic text may be: two messages.
	MaxAutoText = 320
	// MissedTextEvery is how often one caller may get the text.
	MissedTextEvery = 24 * time.Hour
	// shortestMissed is how long a caller who hangs up must have waited:
	// anything less is a slip or a robot.
	shortestMissed = 4 * time.Second
)

// CheckMissedText checks a number's settings for the missed-call text.
func (d *Destination) CheckMissedText(db *gorm.DB, tenantID uint) error {
	for _, s := range []*string{&d.MissedTextOpen, &d.MissedTextClosed} {
		if *s = strings.TrimSpace(*s); utf8.RuneCountInString(*s) > MaxAutoText {
			return fmt.Errorf("missed-call text: use up to %d characters", MaxAutoText)
		}
	}
	for _, id := range []**uint{&d.MissedTextHoursID, &d.MissedTextFromID} {
		if *id != nil && (**id == 0 || !d.MissedTextOn) {
			*id = nil
		}
	}
	if !d.MissedTextOn {
		return nil
	}
	if id := d.MissedTextHoursID; id != nil {
		var n int64
		if err := db.Model(&TimeCondition{}).Where("id = ? AND tenant_id = ?", *id, tenantID).Count(&n).Error; err != nil {
			return err
		}
		if n == 0 {
			return errors.New("missed-call text: time condition not found")
		}
	}
	if d.MissedTextFromID != nil && *d.MissedTextFromID == d.ID {
		d.MissedTextFromID = nil
	}
	if d.MissedTextFromID == nil {
		if !d.SMSEnabled {
			return errors.New("missed-call text: this number can't send texts, so choose one that can")
		}
		return nil
	}
	var n int64
	if err := db.Model(&Destination{}).Where("id = ? AND tenant_id = ? AND sms_enabled = ?", *d.MissedTextFromID, tenantID, true).Count(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		return errors.New("missed-call text: choose one of your texting numbers to send from")
	}
	return nil
}

// MissedText is what a caller who rang at a time is told.
func (d *Destination) MissedText(db *gorm.DB, at time.Time, caller string) string {
	body, usual := d.MissedTextOpen, DefaultMissedText
	if id := d.MissedTextHoursID; id != nil && !timeConditionMatches(db, d.TenantID, *id, at) {
		body, usual = d.MissedTextClosed, DefaultMissedTextClosed
	}
	if body == "" {
		body = usual
	}
	var t Tenant
	db.Select("id", "name").First(&t, d.TenantID)
	return FillText(body, t.Name, FirstNameOf(db, d.TenantID, caller))
}

// timeConditionMatches reports whether a tenant's time condition applies at a
// time.
func timeConditionMatches(db *gorm.DB, tenantID, id uint, at time.Time) bool {
	c := CallHandlingCondition{Type: CondTimeCondition, Value: fmt.Sprint(id)}
	return c.matchesSaved(db, RuleCall{At: at.In(TenantLocation(db, tenantID))}, tenantID)
}

// personMark is {person} with the comma and space that only belong there
// with a name: "{person}, we're…", "Thanks, {person}!", "Hi {person},".
var personMark = regexp.MustCompile(`^\{person\}[,:]?\s*|,?\s*\{person\}([.!?]|$)|\s*\{person\}`)

// FillText puts the tenant's name and the person's first name in a text.
// Without a first name, "Hi {person}," becomes "Hi,". The inbox does the
// same (ui/src/utils/textReplies.js).
func FillText(body, tenant, person string) string {
	if person == "" {
		body = strings.TrimSpace(personMark.ReplaceAllString(body, "$1"))
	}
	return strings.NewReplacer("{name}", tenant, "{person}", person).Replace(body)
}

// FirstNameOf is the first name of the shared contact with a number, "" when
// it isn't known or several have it.
func FirstNameOf(db *gorm.DB, tenantID uint, number string) string {
	shared, _, err := findContacts(db, tenantID, nil, ContactsShared, number)
	if err != nil || len(shared) != 1 {
		return ""
	}
	return strings.TrimSpace(shared[0].FirstName)
}

// MayGetMissedText reports whether a caller's number is one to text: a full
// number of the tenant's own country, and not a toll-free one. Texts abroad
// cost more, and made-up foreign callers are a known fraud.
func MayGetMissedText(country Country, caller string) bool {
	n := country.ToE164(caller)
	return strings.HasPrefix(n, "+") && len(n) > 8 && CallClassOf(country, CallDirectionOutbound, "", n) == "domestic"
}

// NobodyAnswered reports whether an outside caller reached no person: nobody
// was connected to them, and they didn't hang up at once. A menu or voicemail
// isn't a person. hungUp is whether the caller ended the call.
func (r *CallRecord) NobodyAnswered(hungUp bool) bool {
	if r.Direction != CallDirectionInbound || r.BridgeTime != nil || r.AnsweredBy != "" {
		return false
	}
	return !hungUp || r.EndTime == nil || r.EndTime.Sub(r.StartTime) >= shortestMissed
}

// WaitsForCallback reports whether a caller asked a queue to ring them back,
// and that is still to happen.
func WaitsForCallback(db *gorm.DB, tenantID uint, caller string) bool {
	country := TenantCountry(db, tenantID)
	var open []QueueCallback
	db.Select("id", "caller_number", "callback_number").Where("tenant_id = ? AND status IN ?", tenantID,
		[]string{CallbackPending, CallbackCalling, CallbackConnected}).Find(&open)
	n := country.ToE164(caller)
	for _, cb := range open {
		if country.ToE164(cb.CallerNumber) == n || country.ToE164(cb.CallbackNumber) == n {
			return true
		}
	}
	return false
}

// TextReply is one of a tenant's ready-made replies.
type TextReply struct {
	ID       uint   `json:"id" gorm:"primaryKey"`
	TenantID uint   `json:"-" gorm:"index;not null"`
	Title    string `json:"title" gorm:"size:60;not null"`
	Body     string `json:"body" gorm:"type:text;not null"`
	Position int    `json:"position"`
}

// What the list of ready-made replies can hold.
const (
	MaxTextReplies    = 100
	MaxTextReplyTitle = 60
	MaxTextReplyBody  = 1000
)

// TextReplies is the tenant's list, in its order.
func TextReplies(db *gorm.DB, tenantID uint) ([]TextReply, error) {
	out := []TextReply{}
	err := db.Where("tenant_id = ?", tenantID).Order("position, id").Find(&out).Error
	return out, err
}

// SaveTextReplies makes list the tenant's ready-made replies. What is wrong
// with it comes back as a NoteProblem.
func SaveTextReplies(db *gorm.DB, tenantID uint, list []TextReply) error {
	if len(list) > MaxTextReplies {
		return noteProblem("up to %d replies", MaxTextReplies)
	}
	seen := map[string]bool{}
	for i := range list {
		title, body := strings.Join(strings.Fields(list[i].Title), " "), strings.TrimSpace(list[i].Body)
		switch key := strings.ToLower(title); {
		case title == "":
			return noteProblem("a reply needs a title")
		case body == "":
			return noteProblem("%q has no text", title)
		case utf8.RuneCountInString(title) > MaxTextReplyTitle:
			return noteProblem("%q is too long: use up to %d characters", title, MaxTextReplyTitle)
		case utf8.RuneCountInString(body) > MaxTextReplyBody:
			return noteProblem("the text of %q is too long: use up to %d characters", title, MaxTextReplyBody)
		case seen[key]:
			return noteProblem("%q is on the list twice", title)
		default:
			seen[key] = true
		}
		list[i] = TextReply{TenantID: tenantID, Title: title, Body: body, Position: i}
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("tenant_id = ?", tenantID).Delete(&TextReply{}).Error; err != nil {
			return err
		}
		if len(list) == 0 {
			return nil
		}
		return tx.Create(&list).Error
	})
}
