package models

import (
	"reflect"
	"testing"
)

func TestLampNames(t *testing.T) {
	if got := LampUser(LampDND, "1003", "pbx.test"); got != "dnd+1003@pbx.test" {
		t.Errorf("LampUser: %s", got)
	}
	for _, slot := range []int{1, 9, 42} {
		n, ok := ParkLampSlot(ParkLampTarget(slot))
		if !ok || n != slot {
			t.Errorf("park slot %d round trip: %d %v", slot, n, ok)
		}
	}
	for _, bad := range []string{"", "*57", "*58 01", "1001", "*57x"} {
		if _, ok := ParkLampSlot(bad); ok {
			t.Errorf("ParkLampSlot(%q) accepted", bad)
		}
	}
	f := &CallFlow{FeatureCode: "*30", Extension: "6300"}
	if got := CallFlowLampTargets(f); !reflect.DeepEqual(got, []string{"*30", "6300"}) {
		t.Errorf("CallFlowLampTargets: %v", got)
	}
	if got := CallFlowLampTargets(&CallFlow{}); got != nil {
		t.Errorf("empty flow: %v", got)
	}
}
