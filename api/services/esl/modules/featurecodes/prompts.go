package featurecodes

import (
	"fmt"
	"strconv"
)

// Prompts feature codes play. Each is a file in the stock FreeSWITCH sound
// pack; several codes used to name files that don't exist, so callers
// heard nothing.
const (
	promptInvalid        = "ivr/ivr-that_was_an_invalid_entry.wav"
	promptCannotComplete = "ivr/ivr-call_cannot_be_completed_as_dialed.wav"
	promptError          = "misc/error.wav"
	promptNotAuthorized  = "misc/phone_not_auth.wav"
	promptEnterExt       = "ivr/ivr-enter_ext_pound.wav"
	promptEnterNumber    = "ivr/ivr-enter_destination_telephone_number.wav"
	promptBeep           = "tone_stream://%(250,50,440)"
	promptConfirm        = "tone_stream://%(100,0,600);%(100,0,800)"
	promptForwardOn      = "ivr/ivr-call_forwarding_has_been_set.wav"
	promptForwardOff     = "ivr/ivr-call_forwarding_has_been_cancelled.wav"
	promptDNDOn          = "ivr/ivr-dnd_activated.wav"
	promptDNDOff         = "ivr/ivr-dnd_cancelled.wav"
	promptRecordOn       = "ivr/ivr-recording_started.wav"
	promptRecordOff      = "ivr/ivr-recording_stopped.wav"
	promptDayMode        = "ivr/ivr-day_mode.wav"
	promptNightMode      = "ivr/ivr-night_mode.wav"
	promptLoggedIn       = "ivr/ivr-you_are_now_logged_in.wav"
	promptLoggedOut      = "ivr/ivr-you_are_now_logged_out.wav"
)

// capture is the digits the code's pattern captured: its first group, or
// a named group when the pattern only has named ones.
func (ctx *ExecutionContext) capture() string {
	if v := ctx.GetCapture("1"); v != "" {
		return v
	}
	for _, k := range []string{"ext", "slot", "mailbox", "number"} {
		if v := ctx.GetCapture(k); v != "" {
			return v
		}
	}
	return ""
}

// ask plays prompt and reads up to max digits, ended by #.
func (ctx *ExecutionContext) ask(prompt string, max int) string {
	ev, err := ctx.Conn.Execute("read",
		fmt.Sprintf("1 %d %s fc_digits 6000 #", max, prompt), true)
	if err != nil || ev == nil {
		return ""
	}
	return ev.Get("Variable_fc_digits")
}

// target resolves a "which number" param (see targetParams in
// models/feature_functions.go): dialled after the code, asked for, or
// fixed. With no setting it takes a capture if there is one.
func (ctx *ExecutionContext) target(key, prompt string, max int) string {
	switch ctx.Params[key] {
	case "from_digits", "slot":
		return ctx.capture()
	case "fixed":
		return ctx.Params["fixed_"+key]
	case "ask":
		return ctx.ask(prompt, max)
	}
	return ctx.capture()
}

// setMode applies an enable/disable/toggle param to the current state.
func setMode(mode string, current bool) bool {
	switch mode {
	case "enable":
		return true
	case "disable":
		return false
	}
	return !current
}

func atoiOr(s string, def int) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return n
}
