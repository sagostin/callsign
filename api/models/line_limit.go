package models

import (
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
)

// Outside lines: each call from outside takes one, and so does each call
// placed through a carrier (a call forwarded back out takes two). FreeSWITCH
// counts them per tenant, on the channel itself, so a line is free as soon
// as its call ends. A tenant's limit refuses calls over it. Emergency calls
// are counted but never refused.

const (
	lineRealm = "callsign_lines"
	// LineCause is how a call out is refused with no line free. Carriers
	// use it too.
	LineCause = "NORMAL_CIRCUIT_CONGESTION"
	// LineMaxVar holds the limit where a route also takes emergency numbers.
	LineMaxVar = "callsign_line_max"
	// LinesFullVar marks a call from outside refused with no line free.
	LinesFullVar = "callsign_lines_full"

	// emergencyCallbackTime is how long after an emergency call every call
	// from outside gets in: emergency services may be calling back.
	emergencyCallbackTime = time.Hour
)

// MaxLines is how many outside lines a tenant may use at once: its own
// limit, else its plan's. -1 is no limit.
func MaxLines(db *gorm.DB, tenantID uint) int {
	plan, err := tenantProfile(db, tenantID)
	if err != nil {
		return -1 // never lose calls to an error
	}
	n := tenantOverride(db, tenantID, "max_channels")
	if n == 0 && plan != nil {
		n = plan.MaxChannels
	}
	if n <= 0 {
		return -1
	}
	return n
}

// lineVars are the settings of a leg to a carrier that make it take a line,
// max being a number or a variable holding one.
func lineVars(tenantID uint, max string) string {
	return fmt.Sprintf("limit_ignore_transfer=true,execute_on_originate='limit hash %s %d %s !%s'", lineRealm, tenantID, max, LineCause)
}

// LineVars are the settings of a leg to a carrier that make it take one of
// the tenant's lines.
func LineVars(db *gorm.DB, tenantID uint, emergency bool) string {
	max := -1
	if !emergency {
		max = MaxLines(db, tenantID)
	}
	return lineVars(tenantID, fmt.Sprint(max))
}

// LineVarsFrom is LineVars with the limit in LineMaxVar.
func LineVarsFrom(tenantID uint) string { return lineVars(tenantID, "${"+LineMaxVar+"}") }

// InboundLineLimit is the argument of the limit application that takes a
// line for a call from outside. With none free the caller hears busy.
func InboundLineLimit(db *gorm.DB, tenantID uint, now time.Time) string {
	max := MaxLines(db, tenantID)
	var recent int64
	if max > 0 && db.Model(&EmergencyCall{}).Where("tenant_id = ? AND started_at > ?", tenantID, now.Add(-emergencyCallbackTime)).Count(&recent).Error == nil && recent > 0 {
		max = -1
	}
	return fmt.Sprintf("hash %s %d %d set:%s=true,hangup:USER_BUSY inline", lineRealm, tenantID, max, LinesFullVar)
}

// LinesInUse asks the switch, through api, how many lines a tenant has in
// use. ok is false when it can't say.
func LinesInUse(api func(string) (string, error), tenantID uint) (n int, ok bool) {
	out, err := api(fmt.Sprintf("limit_usage hash %s %d", lineRealm, tenantID))
	if err != nil {
		return 0, false
	}
	_, err = fmt.Sscanf(strings.TrimSpace(out), "%d", &n)
	return n, err == nil
}

// LinesFull reports that a tenant has a limit and no line free.
func LinesFull(db *gorm.DB, api func(string) (string, error), tenantID uint) bool {
	max := MaxLines(db, tenantID)
	if max < 0 {
		return false
	}
	n, ok := LinesInUse(api, tenantID)
	return ok && n >= max
}

// WithLegVars puts vars in front of a dial string's leg, in the same [...]
// as any it has.
func WithLegVars(vars, leg string) string {
	if strings.HasPrefix(leg, "[") {
		return "[" + vars + "," + leg[1:]
	}
	return "[" + vars + "]" + leg
}
