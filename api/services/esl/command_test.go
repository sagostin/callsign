package esl

import (
	"errors"
	"testing"
)

func TestCheckCommand(t *testing.T) {
	for cmd, ok := range map[string]bool{
		"api status":     true,
		"api status\n\n": true,
		"api callcenter_config agent add a\n\napi shutdown callback": false,
		"api x\nHeader: y":                 false,
		"api x\r\n\r\napi y":               false,
		"\n\napi y":                        false,
		"sendevent CUSTOM\nA: b\nC: d\n\n": true,
		"sendevent CUSTOM\nA: b\n\napi shutdown\nC: d\n\n": false,
		"sendevent CUSTOM\nA: b\r\n\r\napi shutdown\n\n":   false,
	} {
		if err := CheckCommand(cmd); (err == nil) != ok {
			t.Errorf("%q: err=%v, want ok=%v", cmd, err, ok)
		}
	}
	if got := HeaderValue("Sales\r\n\napi x"); got != "Sales   api x" {
		t.Errorf("HeaderValue = %q", got)
	}
}

// The check runs before the connection is used, on every way to send.
func TestUnsafeCommandIsNotSent(t *testing.T) {
	c := &Call{}
	if _, err := c.Send("api x\n\napi y"); !errors.Is(err, ErrUnsafeCommand) {
		t.Errorf("Call.Send: %v", err)
	}
	for _, arg := range []string{"\n\napi y", "a\nb", "a\r"} {
		if _, err := c.Execute("set", arg, true); !errors.Is(err, ErrUnsafeCommand) {
			t.Errorf("Call.Execute(%q): %v", arg, err)
		}
	}
	cl := &Client{}
	if _, err := cl.API("x\n\napi y"); !errors.Is(err, ErrUnsafeCommand) {
		t.Errorf("Client.API: %v", err)
	}
	if _, err := cl.BgAPI("x\n\napi y"); !errors.Is(err, ErrUnsafeCommand) {
		t.Errorf("Client.BgAPI: %v", err)
	}
}
