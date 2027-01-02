package models

import (
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// CallEvent is one step of a call's journey: where it went (a number, an
// IVR, a ring group, an extension, voicemail) and what happened there
// (keys pressed, who rang, who answered, who hung up). Steps share the
// call's UUID, which a call keeps through transfers, so a call record
// (CallRecord.UUID) lists them in order.
//
// The PBX modules log the decisions they take (LogCallStep); call record
// intake adds what FreeSWITCH saw: the start, dialplan transfers and how
// the call ended (see handlers/freeswitch/cdr.go).
type CallEvent struct {
	ID       uint      `gorm:"primaryKey" json:"id"`
	TenantID uint      `gorm:"index" json:"-"`
	CallUUID string    `gorm:"size:64;index" json:"-"`
	At       time.Time `gorm:"index" json:"at"`
	// Seq orders steps logged in the same instant.
	Seq    int64  `json:"-"`
	Kind   string `gorm:"size:32" json:"kind"`
	Label  string `gorm:"size:255" json:"label"`
	Detail string `gorm:"size:255" json:"detail,omitempty"`

	// FromSwitch: added from the call record (what FreeSWITCH saw), not
	// by a module. Such a step may repeat a module's (see CallJourney).
	FromSwitch bool `json:"-"`
	// Number is the number a FromSwitch transfer dialled, or the extension
	// a StepExtension reached.
	Number string `gorm:"size:64" json:"-"`
}

// Kinds of call step: the UI picks an icon and colour by kind.
const (
	StepCall         = "call"          // the call started
	StepTransfer     = "transfer"      // sent somewhere else in the dialplan
	StepNumber       = "number"        // arrived on one of the tenant's numbers
	StepIVR          = "ivr"           // entered an IVR menu
	StepKey          = "key"           // caller pressed keys (or didn't)
	StepTime         = "time"          // a time condition chose a branch
	StepRingGroup    = "ring_group"    // entered a ring group
	StepExtension    = "extension"     // reached an extension
	StepRing         = "ring"          // phones rang
	StepAnswered     = "answered"      // someone answered
	StepNoAnswer     = "no_answer"     // rang out, busy or unreachable
	StepDND          = "dnd"           // do not disturb
	StepForward      = "forward"       // call forwarding / follow me
	StepVoicemail    = "voicemail"     // went to (or left) voicemail
	StepQueue        = "queue"         // call centre queue
	StepFeatureCode  = "feature_code"  // ran a feature code
	StepPark         = "park"          // parked from the operator panel
	StepParkReturned = "park_returned" // nobody picked it up from parking
	StepRule         = "rule"          // a call handling rule decided
	StepMonitor      = "monitor"       // listened to / whispered on / barged into
	StepHotDesk      = "hot_desk"      // logged in or out of a shared phone
	StepPage         = "page"          // paged a group of phones
	StepFax          = "fax"           // a fax was received or sent
	StepText         = "text"          // a text was sent because of the call
	StepRecording    = "recording"     // recording started or stopped during the call
	StepRoute        = "route"         // outbound route and gateway
	StepBlocked      = "blocked"       // barred, no route, not found
	StepHangup       = "hangup"        // the call ended
)

var callStepSeq atomic.Int64

// switchClockOffset is FreeSWITCH's clock minus ours, in nanoseconds.
// Call records carry FreeSWITCH's times, so steps the modules log use its
// clock too: otherwise a few seconds of skew between the two machines (or
// FreeSWITCH's clock drifting after a host sleep) would put steps out of
// order.
var switchClockOffset atomic.Int64

// SyncSwitchClock takes FreeSWITCH's time from an event's
// Event-Date-Timestamp (microseconds); the event is just in.
func SyncSwitchClock(eventTimestamp string) {
	us, err := strconv.ParseInt(eventTimestamp, 10, 64)
	if err != nil || us <= 0 {
		return
	}
	switchClockOffset.Store(int64(time.UnixMicro(us).Sub(time.Now())))
}

// SwitchNow is the time now on FreeSWITCH's clock.
func SwitchNow() time.Time {
	return time.Now().Add(time.Duration(switchClockOffset.Load()))
}

// NewCallStep is a step stamped now (on FreeSWITCH's clock).
func NewCallStep(tenantID uint, callUUID, kind, label, detail string) CallEvent {
	return CallEvent{TenantID: tenantID, CallUUID: callUUID, At: SwitchNow(),
		Seq: callStepSeq.Add(1), Kind: kind, Label: truncate(label, 255), Detail: truncate(detail, 255)}
}

// ReachedExtension is the step of a call reaching an extension; label names
// it. The reports count these for the calls an extension missed.
func ReachedExtension(tenantID uint, callUUID, number, label string) CallEvent {
	s := NewCallStep(tenantID, callUUID, StepExtension, label, "")
	s.Number = truncate(number, 64)
	return s
}

// LogCallStep records a step of a call in the background: the call never
// waits on it, and a failure is only logged.
func LogCallStep(db *gorm.DB, tenantID uint, callUUID, kind, label, detail string) {
	SaveCallSteps(db, NewCallStep(tenantID, callUUID, kind, label, detail))
}

// SaveCallSteps stores steps in the background (they carry their own
// times, so the order they land in doesn't matter).
func SaveCallSteps(db *gorm.DB, steps ...CallEvent) {
	if db == nil || len(steps) == 0 || steps[0].CallUUID == "" {
		return
	}
	go func() {
		if err := db.Create(&steps).Error; err != nil {
			log.WithError(err).WithField("uuid", steps[0].CallUUID).Warn("Call journey step not saved")
		}
	}()
}

// CallJourney is a call's steps in order.
func CallJourney(db *gorm.DB, tenantID uint, callUUID string) []CallEvent {
	var steps []CallEvent
	if callUUID == "" {
		return steps
	}
	db.Where("tenant_id = ? AND call_uuid = ?", tenantID, callUUID).
		Order("at ASC, seq ASC, id ASC").Find(&steps)
	return MergeJourney(steps)
}

// MergeJourney drops the call record's steps that a module's say better:
// a transfer the module explains (an IVR's "Sent to Ring group Sales
// (2000)" and the group's own step, for FreeSWITCH's transfer to 2000), a
// gateway or answer the module logged with names. The call record and the
// modules' steps arrive separately, so this is done when the journey is
// read, not when the record is stored.
func MergeJourney(steps []CallEvent) []CallEvent {
	has := map[string]bool{}
	for _, s := range steps {
		if !s.FromSwitch {
			has[s.Kind] = true
		}
	}
	explained := func(t CallEvent) bool {
		for _, s := range steps {
			if d := s.At.Sub(t.At); !s.FromSwitch && d > -3*time.Second && d < 3*time.Second && Mentions(s.Label, t.Number) {
				return true
			}
		}
		return false
	}
	out := steps[:0:0]
	var end []CallEvent
	for _, s := range steps {
		if s.FromSwitch && s.Kind == StepHangup {
			end = append(end, s) // how the call ended is the last step
			continue
		}
		if s.FromSwitch {
			switch {
			case s.Kind == StepTransfer && s.Number != "" && explained(s):
				continue
			case s.Kind == StepRoute && s.Number == "" && has[StepRoute]: // the gateway
				continue
			case s.Kind == StepAnswered && has[StepAnswered]:
				continue
			}
		}
		out = append(out, s)
	}
	return append(out, end...)
}

// Mentions reports whether label names number as a whole: "Ring group
// Sales (2000)" mentions 2000, "Extension 12000" doesn't.
func Mentions(label, number string) bool {
	if number == "" {
		return false
	}
	for from := 0; ; {
		i := strings.Index(label[from:], number)
		if i < 0 {
			return false
		}
		i += from
		end := i + len(number)
		if (i == 0 || !isDigit(label[i-1])) && (end == len(label) || !isDigit(label[end])) {
			return true
		}
		from = i + 1
	}
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// DestinationLabel names a destination for people: "Ring group Sales
// (2000)", "Extension 1001 (Alice)", "Voicemail 1001", "Outside number
// +442071234567". Items are found by extension or id, as destinations are
// stored.
func DestinationLabel(db *gorm.DB, tenantID uint, destType, target string) string {
	typeLabel := destType
	if t, ok := LookupDestinationType(destType); ok {
		typeLabel = t.Label
	}
	target = strings.TrimSpace(target)
	if target == "" {
		return typeLabel
	}
	table, nameCol, ok := destinationTable(destType)
	if ok && nameCol != "" {
		find := func(where string, arg interface{}) (destRow, bool) {
			var row destRow
			db.Table(table).Select("id, extension, "+nameCol+" AS name").
				Where("tenant_id = ? AND "+where, tenantID, arg).
				// Old calls name deleted items; a live one with the number wins.
				Order("CASE WHEN deleted_at IS NULL THEN 0 ELSE 1 END, id DESC").Limit(1).Scan(&row)
			return row, row.ID != 0
		}
		row, found := find("extension = ?", target)
		if id, isID := parseUintStrict(target); !found && isID {
			row, found = find("id = ?", id)
		}
		if found {
			if row.Name != "" && row.Name != row.Extension {
				return fmt.Sprintf("%s %s (%s)", typeLabel, row.Name, row.Extension)
			}
			return typeLabel + " " + row.Extension
		}
	}
	return typeLabel + " " + target
}

// DialTargetLabel names what a number dialled in the tenant's context
// is: "Time condition Hours (7000)", "Voicemail 1001", or "" when it is
// none of the tenant's items (an outside number, a feature code).
func DialTargetLabel(db *gorm.DB, tenantID uint, number string) string {
	if box, ok := strings.CutPrefix(number, "vmdeposit-"); ok {
		return "Voicemail " + box
	}
	for _, t := range []string{DestExtension, DestRingGroup, DestIVR, DestQueue, DestTimeCondition, DestCallFlow, DestConference, DestBridge} {
		table, _, _ := destinationTable(t)
		var n int64
		db.Table(table).Where("tenant_id = ? AND extension = ? AND deleted_at IS NULL", tenantID, number).Count(&n)
		if n > 0 {
			return DestinationLabel(db, tenantID, t, number)
		}
	}
	return ""
}

// ExtensionDisplayName is "Alice (1001)" for one of the tenant's
// extensions, "1001" if it has no name, and "" if number isn't one.
func ExtensionDisplayName(db *gorm.DB, tenantID uint, number string) string {
	table, nameCol, _ := destinationTable(DestExtension)
	var row destRow
	db.Table(table).Select("id, extension, "+nameCol+" AS name").
		Where("tenant_id = ? AND extension = ? AND deleted_at IS NULL", tenantID, number).Limit(1).Scan(&row)
	switch {
	case row.ID == 0:
		return ""
	case row.Name == "" || row.Name == row.Extension:
		return row.Extension
	}
	return row.Name + " (" + row.Extension + ")"
}

// EndpointDisplayName names a phone or app that signs in under its own
// name (d_<mac>, app_…): the device's name ("Hot desk A"), or the app's
// kind and extension ("1003's mobile app"). "" if user is neither.
func EndpointDisplayName(db *gorm.DB, tenantID uint, user string) string {
	if user == "" {
		return ""
	}
	var d Device
	if db.Select("name, mac").Where("tenant_id = ? AND registration_user = ?", tenantID, user).
		Limit(1).Find(&d).RowsAffected > 0 {
		if d.Name != "" {
			return d.Name
		}
		return "Phone " + d.MAC
	}
	var r ClientRegistration
	if db.Select("extension_id, endpoint_type").Where("tenant_id = ? AND registration_user = ?", tenantID, user).
		Limit(1).Find(&r).RowsAffected > 0 {
		kind := strings.ReplaceAll(string(r.EndpointType), "_", " ")
		if r.ExtensionID != nil {
			var e Extension
			if db.Select("extension").First(&e, *r.ExtensionID).Error == nil {
				return e.Extension + "'s " + kind
			}
		}
		return "A " + kind
	}
	return ""
}

func parseUintStrict(s string) (uint64, bool) {
	var n uint64
	if s == "" || len(s) > 19 {
		return 0, false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + uint64(c-'0')
	}
	return n, true
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// HangupCauseText is a hangup cause in plain words, for call journeys.
func HangupCauseText(cause string) string {
	switch cause {
	case "", "NORMAL_CLEARING", "SUCCESS":
		return ""
	case "NO_ANSWER", "ALLOTTED_TIMEOUT", "NO_USER_RESPONSE":
		return "no answer"
	case "USER_BUSY":
		return "busy"
	case "USER_NOT_REGISTERED", "SUBSCRIBER_ABSENT":
		return "phone not registered"
	case "ORIGINATOR_CANCEL":
		return "caller hung up"
	case "CALL_REJECTED":
		return "rejected"
	case "OUTGOING_CALL_BARRED":
		return "not allowed"
	case "NO_ROUTE_DESTINATION":
		return "no route"
	case "UNALLOCATED_NUMBER":
		return "number doesn't exist"
	case "NORMAL_TEMPORARY_FAILURE", "NETWORK_OUT_OF_ORDER", "DESTINATION_OUT_OF_ORDER":
		return "carrier or network failure"
	case LineCause:
		return "no line free"
	case "PICKED_OFF":
		return "picked up by another phone"
	case "LOSE_RACE":
		return "answered elsewhere"
	}
	return strings.ToLower(strings.ReplaceAll(cause, "_", " "))
}
