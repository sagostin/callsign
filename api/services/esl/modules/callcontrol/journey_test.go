package callcontrol

import (
	"reflect"
	"testing"
)

func TestSplitLegs(t *testing.T) {
	got := splitLegs("[leg_timeout=12]user/1002@d,[leg_timeout=10,leg_delay_start=6]user/1001@d,{presence_id=1002@d}${sofia_contact(d_1@d)}")
	want := []string{"[leg_timeout=12]user/1002@d", "[leg_timeout=10,leg_delay_start=6]user/1001@d", "{presence_id=1002@d}${sofia_contact(d_1@d)}"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
}

func TestGroupCallerName(t *testing.T) {
	for _, c := range [][5]string{
		// saved, direction, effective, caller, want
		{"", "inbound", "Main - Bob", "Bob", "Bob"},
		{"", "", "Front Desk", "1002", "Front Desk"},
		{"", "", "", "1002", "1002"},
		{"Bob", "inbound", "Sales - Bob", "Bob", "Bob"},
		{"Front Desk", "", "Sales - Front Desk", "1002", "Front Desk"},
	} {
		if got := groupCallerName(c[0], c[1], c[2], c[3]); got != c[4] {
			t.Errorf("%q: got %q", c, got)
		}
	}
}
