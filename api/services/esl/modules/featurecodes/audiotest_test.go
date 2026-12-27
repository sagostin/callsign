package featurecodes

import (
	"callsign/models"
	"testing"
)

func TestAudioTestSteps(t *testing.T) {
	last := func(test, music string) [2]string {
		s := audioTestSteps(test, music)
		return s[len(s)-1]
	}
	for _, c := range []struct {
		test, music string
		want        [2]string
	}{
		{"echo", "", [2]string{"echo", ""}},
		{"", "", [2]string{"echo", ""}},
		{"tone", "", [2]string{"playback", testTone}},
		{"music", "", [2]string{"playback", "local_stream://default"}},
		{"music", "local_stream://tenant_7", [2]string{"playback", "local_stream://tenant_7"}},
	} {
		if got := last(c.test, c.music); got != c.want {
			t.Errorf("%q: got %v, want %v", c.test, got, c.want)
		}
	}
	if functionHandlers[models.FnAudioTest] == nil {
		t.Error("no handler")
	}
}
