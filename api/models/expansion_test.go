package models

import (
	"strings"
	"testing"
)

func TestSafeExpansion(t *testing.T) {
	const phones = "{presence_id=${dialed_user}@${dialed_domain}}${sofia_contact(${dialed_user}@${dialed_domain})}"
	const limit = "${cond(${limit_usage(hash callsign_calls 1_2)} >= 3 ? hangup USER_BUSY : set callsign_ring=1)}"
	for in, want := range map[string]string{
		"Sales: ":              "Sales: ",
		"costs $5 {net}":       "costs $5 {net}",
		"Hi ${caller_id_name}": "Hi ${caller_id_name}",
		"${us-ring}":           "${us-ring}",
		"${destination:0:3}":   "${destination:0:3}",
		"$" + "${hold_music}":  "$" + "${hold_music}",
		"x${create_uuid()}y":   "x%{create_uuid()}y",
		"${create_uuid }":      "%{create_uuid }", // a space works as well as (
		// A variable inside the name hid the command from the old check.
		"${create_${no}uuid()}":                "%{create_${no}uuid()}",
		"$" + "${create_uuid()}":               "$%{create_uuid()}",
		"${unfinished ":                        "%{unfinished ",
		"${a}${reload x}${b}":                  "${a}%{reload x}${b}",
		"${sofia_contact(1001@a.test)}/x":      "${sofia_contact(1001@a.test)}/x",
		phones:                                 phones,
		"/r/${strftime(%Y/%m/%d)}/${uuid}.wav": "/r/${strftime(%Y/%m/%d)}/${uuid}.wav",
		"${sofia_contact(${create_uuid()})}":   "%{sofia_contact(%{create_uuid()})}",
		limit:                                  limit,
		strings.Replace(limit, "hangup USER_BUSY", "system x", 1):                              strings.Replace(strings.Replace(limit, "${cond", "%{cond", 1), "hangup USER_BUSY", "system x", 1),
		strings.Replace(limit, "limit_usage(hash callsign_calls", "limit_usage(hash other", 1): "%{cond(%{limit_usage(hash other 1_2)} >= 3 ? hangup USER_BUSY : set callsign_ring=1)}",
	} {
		if got := SafeExpansion(in); got != want {
			t.Errorf("SafeExpansion(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]bool{
		"a ${b} $c": false, "${b x}": true, "${b()}": true, "${a${b}(c)}": true,
		"${sofia_contact(1001@other.test)}": true,
	} {
		if got := RunsCommand(in); got != want {
			t.Errorf("RunsCommand(%q) = %v", in, got)
		}
	}
}
