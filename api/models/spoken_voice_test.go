package models

import "testing"

func TestStepVoice(t *testing.T) {
	for in, want := range map[string]string{"": "", "kal": "", "default": "", "slt": "flite|slt", "flite|kal": "flite|kal", "profile:3|alloy": "profile:3|alloy"} {
		if got := StepVoice(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	for _, v := range []string{"profile:3|", "profile:12|aura-2-thalia-en", "flite|awb"} {
		if _, _, ok := SplitVoice(v); !ok {
			t.Errorf("%q refused", v)
		}
	}
	for _, v := range []string{"", "profile:0|a", "profile:3", "profile:3|a|b", "profile:3|a\nb", "other|x", "flite|"} {
		if _, _, ok := SplitVoice(v); ok {
			t.Errorf("%q taken", v)
		}
	}
	if checkStepVoice(nil, 1, "kal") != nil || checkStepVoice(nil, 1, "shouting") == nil {
		t.Error("checkStepVoice")
	}
}
