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
