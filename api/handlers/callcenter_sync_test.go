package handlers

import (
	"callsign/models"
	"testing"
)

func TestParseTierList(t *testing.T) {
	out := "queue|agent|state|level|position\nsupport@pbx.test|1001@pbx.test|Ready|0|1\nbilling@pbx.test|1001@pbx.test|Ready|0|1\nsupport@pbx.test|1002@pbx.test|Ready|1|2\n+OK\n"
	got := parseTierList(out, "support@pbx.test")
	if len(got) != 2 || got["1001@pbx.test"] != (liveTier{0, 1}) || got["1002@pbx.test"] != (liveTier{1, 2}) {
		t.Fatalf("got %+v", got)
	}
}

func TestSwitchLevel(t *testing.T) {
	for in, want := range map[int]int{0: 0, 1: 0, 2: 1, 5: 4} {
		if got := (models.QueueAgent{TierLevel: in}).SwitchLevel(); got != want {
			t.Errorf("tier %d: got level %d, want %d", in, got, want)
		}
	}
}
