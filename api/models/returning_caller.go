package models

import (
	"fmt"
	"time"

	"gorm.io/gorm"
)

// ReturningCallers sends someone who calls back to the person they last
// dealt with, before the call goes on as usual. A number and a queue have it.
type ReturningCallers struct {
	// ReturnHours is how long ago that may be. 0 turns it off.
	ReturnHours int `json:"return_hours" gorm:"not null;default:0"`
	// ReturnRingSec is how long they ring.
	ReturnRingSec int `json:"return_ring_sec" gorm:"not null;default:15"`
}

// Limits of ReturningCallers.
const (
	MaxReturnHours     = 90 * 24
	MinReturnRing      = 5
	MaxReturnRing      = 60
	defaultReturnRing  = 15
	minReturningDigits = 7 // an outside number, not a colleague
)

// Variables of a returning caller's call.
const (
	// ReturningVar is the id of the number whose callers are returning: call
	// control then only tries the person they last dealt with.
	ReturningVar = "callsign_returning"
	// ReturnTriedVar is the extension that was tried, so a queue doesn't
	// ring them again.
	ReturnTriedVar = "callsign_return_tried"
	// LastAgentVar is the agent a queue is ringing ahead of the others.
	LastAgentVar = "callsign_last_agent"
	// QueueSinceVar is when such a caller came to the queue (epoch). They
	// join mod_callcenter's later, once that agent didn't answer.
	QueueSinceVar = "callsign_queue_since"
)

// Clean checks the settings and fills in the ring time.
func (r *ReturningCallers) Clean() error {
	if r.ReturnHours < 0 || r.ReturnHours > MaxReturnHours {
		return fmt.Errorf("returning callers: choose up to %d days", MaxReturnHours/24)
	}
	if r.ReturnRingSec == 0 {
		r.ReturnRingSec = defaultReturnRing
	}
	if r.ReturnRingSec < MinReturnRing || r.ReturnRingSec > MaxReturnRing {
		return fmt.Errorf("returning callers: ring for %d to %d seconds", MinReturnRing, MaxReturnRing)
	}
	return nil
}

// ReturningNow reports whether the number looks for returning callers at
// this time.
func (d *Destination) ReturningNow(db *gorm.DB, at time.Time) bool {
	if d.ReturnHours <= 0 {
		return false
	}
	if d.ReturnTimeConditionID == nil {
		return true
	}
	c := CallHandlingCondition{Type: CondTimeCondition, Value: fmt.Sprint(*d.ReturnTimeConditionID)}
	return c.matchesSaved(db, RuleCall{At: at.In(TenantLocation(db, d.TenantID))}, d.TenantID)
}

// CheckReturning checks a number's settings for returning callers.
func (d *Destination) CheckReturning(db *gorm.DB, tenantID uint) error {
	if err := d.ReturningCallers.Clean(); err != nil {
		return err
	}
	if id := d.ReturnTimeConditionID; id != nil {
		if *id == 0 || d.ReturnHours == 0 {
			d.ReturnTimeConditionID = nil
			return nil
		}
		var n int64
		if err := db.Model(&TimeCondition{}).Where("id = ? AND tenant_id = ?", *id, tenantID).Count(&n).Error; err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("returning callers: time condition not found")
		}
	}
	return nil
}

// NumbersReturningBy lists the tenant's numbers that look for returning
// callers only during a time condition.
func NumbersReturningBy(db *gorm.DB, tenantID, id uint) []string {
	var numbers []string
	db.Model(&Destination{}).Where("tenant_id = ? AND return_time_condition_id = ?", tenantID, id).
		Order("id").Limit(5).Pluck("destination_number", &numbers)
	return numbers
}

// LastDealt is who a caller last dealt with.
type LastDealt struct {
	Extension string
	At        time.Time
	Called    bool // they called the caller; otherwise they took their call
}

// LastDealtWith finds the extension that last called the number, answered or
// not, or last took a call from it, since a time. among limits it to some
// extensions; nil is all of them. ok is false when there is none, or the
// number isn't an outside one.
func LastDealtWith(db *gorm.DB, tenantID uint, number string, since time.Time, among []string) (last LastDealt, ok bool, err error) {
	digits := nonDigits.ReplaceAllString(number, "")
	if tenantID == 0 || len(digits) < minReturningDigits || among != nil && len(among) == 0 {
		return last, false, nil
	}
	country := TenantCountry(db, tenantID)
	forms := contactForms(country, number)
	// The database finds numbers with the same end; the rest is looked at here.
	end := "%" + digits[len(digits)-minReturningDigits:]
	q := db.Select("id", "direction", "caller_id_number", "destination_number", "extension", "answered_by", "start_time").
		Where("tenant_id = ? AND start_time >= ?", tenantID, since)
	took := "direction = ? AND answered_by <> '' AND caller_id_number LIKE ?"
	// Without a trunk the call never left: nobody was called.
	called := "direction = ? AND extension <> '' AND gateway_name <> '' AND destination_number LIKE ?"
	args := []any{CallDirectionInbound, end}
	if among != nil {
		took += " AND answered_by IN ?"
		called += " AND extension IN ?"
		args = append(args, among)
	}
	args = append(args, CallDirectionOutbound, end)
	if among != nil {
		args = append(args, among)
	}
	var rows []CallRecord
	if err := q.Where("("+took+") OR ("+called+")", args...).Order("start_time DESC").Limit(50).Find(&rows).Error; err != nil {
		return last, false, err
	}
	for _, r := range rows {
		last = LastDealt{Extension: r.AnsweredBy, At: r.StartTime}
		other := r.CallerIDNumber
		if r.Direction == CallDirectionOutbound {
			last.Extension, last.Called, other = r.Extension, true, r.DestinationNumber
		}
		if sameContactNumber(country, forms, other) {
			return last, true, nil
		}
	}
	return LastDealt{}, false, nil
}

// RingsOwnPhones finds how an extension's phones ring for a call that comes
// in now. ok is false when its call handling does something else with it:
// forwards it, refuses it or plays a message.
func (h *CallHandling) RingsOwnPhones(call RuleCall, holidays HolidayLookup) (devices []string, ok bool) {
	for _, row := range h.Rows(RuleAnyCall) {
		if !row.Applies(call, holidays) {
			continue
		}
		if len(row.Steps) == 0 || row.Steps[0].Do != StepDoRing {
			return nil, false
		}
		return row.Steps[0].Devices, true
	}
	return nil, false
}
