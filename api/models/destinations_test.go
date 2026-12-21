package models

import "testing"

func TestParseLegacyDestinationAction(t *testing.T) {
	cases := []struct{ typ, action, wantType, wantTarget string }{
		{"extension", "transfer 1001 XML default", "extension", "1001"},
		{"ring_group", "transfer 6000 XML a.test", "ring_group", "6000"},
		{"ivr", "menu 3 default", "ivr", "3"},
		{"queue", "queue 2 default", "queue", "2"},
		{"queue", "callcenter sales@a.test", "queue", "sales"},
		{"voicemail", "voicemail 1001@default", "voicemail", "1001"},
		{"voicemail", "transfer vmdeposit-1002 XML a.test", "voicemail", "1002"},
		{"extension", "1001", "extension", "1001"},
		{"ring_group", "ivr:main", "ivr", "main"},
		{"", "hangup", "hangup", ""},
		{"extension", "bridge sofia/gateway/x/123", "custom", ""},
	}
	for _, c := range cases {
		typ, target := ParseLegacyDestinationAction(c.typ, c.action)
		if typ != c.wantType || target != c.wantTarget {
			t.Errorf("%q/%q → %q %q, want %q %q", c.typ, c.action, typ, target, c.wantType, c.wantTarget)
		}
	}
}

func TestNormalizeDestinationKeepsCustomAction(t *testing.T) {
	d := Destination{DestinationType: DestExtension, DestinationAction: "bridge sofia/gateway/x/1"}
	NormalizeDestination(&d)
	if d.DestinationType != DestCustom || d.DestinationAction == "" {
		t.Fatalf("unknown action should become custom and be kept: %+v", d)
	}
	d = Destination{DestinationType: DestExtension, DestinationTarget: "1001", DestinationAction: "transfer 9 XML x"}
	NormalizeDestination(&d)
	if d.DestinationTarget != "1001" || d.DestinationAction != "" {
		t.Fatalf("target wins and action is cleared: %+v", d)
	}
}
