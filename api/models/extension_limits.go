package models

import (
	"encoding/json"
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// How many calls an extension may be on at once, and how many phones may be
// signed in with its phone password. Each is the extension's own, else its
// profile's; without one, or with 0, there is no limit.
//
// FreeSWITCH counts an extension's calls on the channels themselves, so one
// is free as soon as its call ends. A call it makes counts from the start, a
// call to it from when it's answered: it rings every phone the extension
// has, and that is still one call. At the limit it is busy, however the call
// got there, and can't make another except to an emergency number.

const (
	extensionCallsRealm = "callsign_calls"
	// ExtensionCallsVar and MaxCallsVar are on the calls an extension makes:
	// what they're counted under, and how many it may be on.
	ExtensionCallsVar = "callsign_calls_id"
	MaxCallsVar       = "callsign_max_calls"
	// CallsFullVar marks a call refused because its caller was at the limit.
	CallsFullVar = "callsign_calls_full"

	maxExtensionLimit = 1000
)

// ExtensionLimit is a limit as a number; 0 is none.
func ExtensionLimit(own *int) int {
	if own == nil {
		return 0
	}
	return *own
}

// ReadExtensionLimit reads a limit from a request: null for the profile's
// (or, on a profile, not set), 0 for none.
func ReadExtensionLimit(raw json.RawMessage, name string) (*int, error) {
	var n *int
	if json.Unmarshal(raw, &n) != nil || n != nil && (*n < 0 || *n > maxExtensionLimit) {
		return nil, fmt.Errorf("%s must be a whole number from 1 to %d, or 0 for no limit", name, maxExtensionLimit)
	}
	return n, nil
}

func extensionCallsID(ext *Extension) string { return fmt.Sprintf("%d_%d", ext.TenantID, ext.ID) }

// CallLimitVars are the directory variables for the calls an extension
// makes, or none without a limit. ext has its profile's values.
func CallLimitVars(ext *Extension) [][2]string {
	n := ExtensionLimit(ext.MaxCalls)
	if n <= 0 {
		return nil
	}
	return [][2]string{{ExtensionCallsVar, extensionCallsID(ext)}, {MaxCallsVar, fmt.Sprint(n)}}
}

// LegVars are the settings of a leg that rings an extension: its in-call
// codes, and its limit on calls.
func LegVars(db *gorm.DB, ext *Extension, domain string) [][2]string {
	vars := InCallVars(db, ext, domain)
	if db == nil || ext == nil {
		return vars
	}
	ext = WithProfile(db, ext)
	n := ExtensionLimit(ext.MaxCalls)
	if n <= 0 {
		return vars
	}
	what := "hash " + extensionCallsRealm + " " + extensionCallsID(ext)
	// Read once, as the call to all its phones is set up: at the limit none
	// of them is rung. A phone's leg can't check for itself: FreeSWITCH
	// doesn't take a variable in these settings.
	return append(vars,
		[2]string{"execute_on_originate_calls", fmt.Sprintf("${cond(${limit_usage(%s)} >= %d ? hangup USER_BUSY : set callsign_ring=1)}", what, n)},
		[2]string{"execute_on_answer_calls", "limit " + what + " -1"},
		[2]string{"limit_ignore_transfer", "true"})
}

// CallLimitGuard counts the calls extensions make, and refuses those over
// the limit with a busy signal. Emergency calls are only counted. Star codes
// always work: they are for what the caller is already on.
func CallLimitGuard(c Country) string {
	calls := "hash " + extensionCallsRealm + " ${" + ExtensionCallsVar + "} "
	esc := strings.NewReplacer("&", "&amp;", "<", "&lt;", `"`, "&quot;").Replace
	return `      <extension name="call_limit" continue="true">
        <condition field="${` + MaxCallsVar + `}" expression="^\d+$"/>
        <condition field="destination_number" expression="^[^*#]"/>
        <condition field="destination_number" expression="` + esc(c.EmergencyExpression()) + `">
          <action application="set" data="limit_ignore_transfer=true"/>
          <action application="limit" data="` + calls + `-1"/>
          <anti-action application="set" data="limit_ignore_transfer=true"/>
          <anti-action application="limit" data="` + calls + `${` + MaxCallsVar + `} set:` + CallsFullVar + `=true,hangup:USER_BUSY inline"/>
        </condition>
      </extension>
`
}
