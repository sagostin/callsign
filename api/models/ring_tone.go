package models

import (
	"errors"
	"regexp"
	"strings"
)

// A ring tone name ("sales") is what a ring group or a number sends its
// phones in the Alert-Info header. A phone set up with a ring for that name
// plays it; any other phone rings as usual.

// NumberAlertInfoVar keeps the Alert-Info of the number a call came in on,
// for when the call leaves a ring group that has its own.
const NumberAlertInfoVar = "number_alert_info"

var ringToneNameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,40}$`)

// CheckRingTone checks a ring tone name; empty is none.
func CheckRingTone(name string) error {
	if name == "" {
		return nil
	}
	if !ringToneNameRe.MatchString(name) {
		return errors.New("a ring tone name can have up to 40 letters, digits, dots, dashes and underscores")
	}
	// Phones answer pages and intercom calls by themselves on such names.
	lower := strings.ToLower(name)
	for _, w := range []string{"answer", "paging", "intercom"} {
		if strings.Contains(lower, w) {
			return errors.New("a ring tone name can't contain \"" + w + "\": phones may answer the call by themselves")
		}
	}
	return nil
}

// AlertInfoHeader is the header value for a ring tone name, or "" for none.
func AlertInfoHeader(name string) string {
	if name == "" || CheckRingTone(name) != nil {
		return ""
	}
	return "<http://127.0.0.1>;info=" + name
}
