package models

import (
	"strings"
	"testing"
)

func TestHandlingStepsClean(t *testing.T) {
	call, noAnswer := CallHandlingEvents{AnyCall: true}, CallHandlingEvents{NoAnswer: true}
	nums := FollowMeTargets{{Number: "+447700900123"}}
	for _, c := range []struct {
		name   string
		events CallHandlingEvents
		steps  HandlingSteps
		err    string
	}{
		{"ring, numbers, voicemail", call, HandlingSteps{{Do: "ring", Timeout: 20}, {Do: "numbers", Numbers: nums}, {Do: "voicemail"}}, ""},
		{"voicemail, or a queue when it is off", noAnswer, HandlingSteps{{Do: "voicemail"}, {Do: "send", To: " 2000 "}}, ""},
		{"nothing", call, nil, "at least one"},
		{"own phones after they rang", noAnswer, HandlingSteps{{Do: "ring"}}, "only ring when a call comes in"},
		{"no destination", call, HandlingSteps{{Do: "send"}}, "where to send"},
		{"not a number", call, HandlingSteps{{Do: "send", To: "1002,set:x"}}, "where to send"},
		{"no numbers", call, HandlingSteps{{Do: "numbers"}}, "add a number"},
		{"a bad number", call, HandlingSteps{{Do: "numbers", Numbers: FollowMeTargets{{Number: "bob/x"}}}}, "can't be dialled|isn't a number"},
		{"numbers on voicemail", call, HandlingSteps{{Do: "voicemail", Numbers: nums}}, "only ringing"},
		{"unknown device", call, HandlingSteps{{Do: "ring", Devices: []string{"none"}}}, "kind of device"},
		{"after the end", call, HandlingSteps{{Do: "refuse"}, {Do: "voicemail"}}, "nothing can follow"},
		{"unknown step", call, HandlingSteps{{Do: "dance"}}, "isn't something"},
		{"too short", call, HandlingSteps{{Do: "ring", Timeout: 2}}, "5–300"},
	} {
		out, err := c.steps.Clean(c.events)
		if c.err == "" {
			if err != nil {
				t.Errorf("%s: %v", c.name, err)
			}
			for _, s := range out {
				if s.To != strings.TrimSpace(s.To) {
					t.Errorf("%s: %q not trimmed", c.name, s.To)
				}
			}
			continue
		}
		ok := false
		for _, want := range strings.Split(c.err, "|") {
			ok = ok || (err != nil && strings.Contains(err.Error(), want))
		}
		if !ok {
			t.Errorf("%s: got %v, want %q", c.name, err, c.err)
		}
	}
}
