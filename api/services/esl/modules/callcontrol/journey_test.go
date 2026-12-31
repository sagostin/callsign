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

func TestAnsweredExtension(t *testing.T) {
	const own = "{presence_id=1001@d,execute_on_answer_calls=limit hash x -1}${sofia_contact(web_1001_a@d)},[callsign_app=wake]loopback/socket:127.0.0.1:9001 async full/default/inline"
	for _, c := range []struct{ dial, dialed, want string }{
		{"user/1001@d", "1001", "1001"},
		{"user/1001@d", "", "1001"},
		{own, "", "1001"},
		{own, "1002", "1001"}, // left over from an earlier bridge
		{"[leg_timeout=5]user/1001@d,user/1002@d,user/1003@d", "1002", "1002"},
		{"[leg_timeout=5]user/1001@d,user/1002@d,user/1001@d", "", ""},
		{"sofia/gateway/c/+15125550100", "1001", ""},
	} {
		if got := answeredExtension(c.dial, c.dialed); got != c.want {
			t.Errorf("%s, %q: %q, want %q", c.dial, c.dialed, got, c.want)
		}
	}
}
