package models

import (
	"testing"
	"time"
)

func TestCallClassOf(t *testing.T) {
	us, gb := CountryByCode("US"), CountryByCode("GB")
	for _, c := range []struct {
		country     Country
		dir         CallDirection
		route, dest string
		want        string
	}{
		{us, CallDirectionLocal, "", "1002", CallClassInternal},
		{us, CallDirectionInbound, "domestic", "+15125550100", CallClassInbound},
		{us, CallDirectionOutbound, "", "911", CallClassEmergency},
		{gb, CallDirectionOutbound, "", "999", CallClassEmergency},
		{us, CallDirectionOutbound, "", "+18005551212", CallClassTollFree},
		{gb, CallDirectionOutbound, "", "+18005551212", "international"}, // toll-free only at home
		{us, CallDirectionOutbound, "", "+12125550199", "domestic"},
		{us, CallDirectionOutbound, "", "+442071234567", "international"},
		{gb, CallDirectionOutbound, "", "+442071234567", "domestic"},
		// One system route serves every country: its class doesn't decide.
		{gb, CallDirectionOutbound, "international", "+442071234567", "domestic"},
		{us, CallDirectionOutbound, "premium", "+19005550100", "premium"},
		{us, CallDirectionOutbound, "local,domestic,emergency", "+12125550199", "domestic"},
	} {
		if got := CallClassOf(c.country, c.dir, c.route, c.dest); got != c.want {
			t.Errorf("%s %s %q %s: %q, want %q", c.country.Code, c.dir, c.route, c.dest, got, c.want)
		}
	}
}

func TestCallOutcomeOf(t *testing.T) {
	now := time.Now()
	for cause, want := range map[string]string{"USER_BUSY": CallBusy, "NO_ANSWER": CallNoAnswer,
		"ORIGINATOR_CANCEL": CallCancelled, "UNALLOCATED_NUMBER": CallFailed, "OUTGOING_CALL_BARRED": CallFailed} {
		if got := CallOutcomeOf(&CallRecord{HangupCause: cause}); got != want {
			t.Errorf("%s: %s", cause, got)
		}
	}
	if CallOutcomeOf(&CallRecord{HangupCause: "NORMAL_CLEARING", AnswerTime: &now}) != CallAnswered {
		t.Error("answered")
	}
}
