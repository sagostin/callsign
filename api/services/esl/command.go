package esl

import (
	"errors"
	"strings"
)

// ErrUnsafeCommand is returned instead of sending a command that contains
// a line break: FreeSWITCH reads a blank line as the end of a command, so
// a stored name or number with one in it could carry a second command.
// (go-eventsocket has this check commented out in Send, and its SendMsg
// check misses a line break at the very start of a value.)
var ErrUnsafeCommand = errors.New("command contains a line break")

// CheckCommand refuses a raw event socket command that would reach
// FreeSWITCH as more than one. Trailing line breaks are fine. "sendevent"
// carries headers on their own lines, so only a blank line is refused.
func CheckCommand(cmd string) error {
	cmd = strings.TrimRight(cmd, "\r\n")
	if strings.HasPrefix(cmd, "sendevent ") {
		if strings.Contains(cmd, "\n\n") || strings.Contains(cmd, "\r") {
			return ErrUnsafeCommand
		}
		return nil
	}
	if strings.ContainsAny(cmd, "\r\n") {
		return ErrUnsafeCommand
	}
	return nil
}

var headerValue = strings.NewReplacer("\r", " ", "\n", " ")

// HeaderValue makes s safe as one header's value in a "sendevent" command.
func HeaderValue(s string) string { return headerValue.Replace(s) }
