package route

import (
	"strings"
	"testing"
)

func TestSocketActions(t *testing.T) {
	SetAddress("127.0.0.1:9001")
	got := SocketActions(Queue, "  ")
	want := "  <action application=\"set\" data=\"callsign_app=queue\"/>\n" +
		"  <action application=\"socket\" data=\"127.0.0.1:9001 async full\"/>\n"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// A key pressed during a call needs a socket that isn't async.
func TestInCallSocketActions(t *testing.T) {
	SetAddress("127.0.0.1:9001")
	want := "<action application=\"set\" data=\"callsign_app=featurecodes\"/>\n" +
		"<action application=\"socket\" data=\"127.0.0.1:9001 full\"/>\n"
	if got := InCallSocketActions(FeatureCodes, ""); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestInfer(t *testing.T) {
	cases := []struct {
		vars map[string]string
		want string
	}{
		{map[string]string{"Variable_ring_group_uuid": "x"}, CallControl},
		{map[string]string{"Variable_feature_code_uuid": "x"}, FeatureCodes},
		{map[string]string{"Variable_conference_uuid": "x"}, Conference},
		{map[string]string{"Variable_queue_name": "sales"}, Queue},
		{map[string]string{"Caller-Destination-Number": "vmain"}, Voicemail},
		{map[string]string{"Caller-Destination-Number": "1001"}, CallControl},
	}
	for _, c := range cases {
		get := func(k string) string { return c.vars[k] }
		if got := Infer(get); got != c.want {
			t.Errorf("Infer(%v) = %s, want %s", c.vars, got, c.want)
		}
	}
}

func TestRewriteLegacy(t *testing.T) {
	SetAddress("127.0.0.1:9001")
	in := "<extension>\n    <action application=\"sleep\" data=\"1000\"/>\n    <action application=\"socket\" data=\"127.0.0.2:9001 async full\"/>\n</extension>"
	out, changed := RewriteLegacy(in)
	if !changed {
		t.Fatal("expected change")
	}
	want := "<extension>\n    <action application=\"sleep\" data=\"1000\"/>\n" +
		"    <action application=\"set\" data=\"callsign_app=voicemail\"/>\n" +
		"    <action application=\"socket\" data=\"127.0.0.1:9001 async full\"/>\n</extension>"
	if out != want {
		t.Fatalf("got\n%s\nwant\n%s", out, want)
	}

	// Idempotent: a second pass leaves it alone.
	if again, changed := RewriteLegacy(out); changed || again != out {
		t.Fatal("rewrite is not idempotent")
	}

	// Queue on the never-bound .3 address maps to the queue module.
	q, _ := RewriteLegacy(`<action application="socket" data="127.0.0.3:9001 async full"/>`)
	if !strings.Contains(q, "callsign_app=queue") {
		t.Fatalf("expected queue mapping, got %s", q)
	}

	// Unrelated XML is untouched.
	if _, changed := RewriteLegacy(`<action application="bridge" data="user/1001"/>`); changed {
		t.Fatal("unrelated XML changed")
	}
}

func TestVoicemailDepositExtension(t *testing.T) {
	ext := VoicemailDepositExtension("101")
	if ext != "vmdeposit-101" {
		t.Fatalf("ext = %q", ext)
	}
	for in, want := range map[string]string{ext: "101", "*99102": "102", "103": "103"} {
		if got := VoicemailDepositMailbox(in); got != want {
			t.Errorf("VoicemailDepositMailbox(%q) = %q, want %q", in, got, want)
		}
	}
}
