package models

import (
	"reflect"
	"testing"
)

func TestPageMembers(t *testing.T) {
	exts := []string{"1001", "1002", "1003", "1050", "1100", "0150", "150"}
	dests := []PageGroupDestination{
		{Destination: "1003"}, {Destination: "1000-1050"}, {Destination: "150"}, {Destination: "bad"}, {Destination: "1002"},
	}
	got := pageMatch(dests, exts)
	want := []string{"150", "1001", "1002", "1003", "1050"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for _, bad := range []string{"", "abc", "20-10", "1-5000", "-5"} {
		if _, _, err := PageMemberSpec(bad); err == nil {
			t.Errorf("%q should be refused", bad)
		}
	}
	if f, to, err := PageMemberSpec(" 1000 - 1099 "); err != nil || f != 1000 || to != 1099 {
		t.Errorf("range with spaces: %d %d %v", f, to, err)
	}
}
