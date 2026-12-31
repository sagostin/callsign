package wake

import "testing"

func TestDecline(t *testing.T) {
	s := New(nil)
	id, declined, done := s.start()
	other, _, over := s.start()
	if len(id) != 32 || id == other {
		t.Errorf("ids %q %q", id, other)
	}
	if s.Decline("") || s.Decline("x") {
		t.Error("an unknown ring was declined")
	}
	if !s.Decline(id) || s.Decline(id) {
		t.Error("a ring is declined once")
	}
	select {
	case <-declined:
	default:
		t.Error("the ring wasn't told")
	}
	done()
	over()
	if s.Decline(other) {
		t.Error("a ring that ended was declined")
	}
}

func TestInUse(t *testing.T) {
	chans := `{"rows":[{"name":"sofia/internal/6ei6qk9a@10.0.0.1:5060","callstate":"RINGING"},
		{"name":"sofia/internal/v6eg8ldh@10.0.0.1:5060","callstate":"DOWN"}]}`
	for user, want := range map[string]bool{"6ei6qk9a": true, "v6eg8ldh": false, "ei6qk9a": false, "": false} {
		if inUse(chans, []string{"sofia/internal/sip:old@10.0.0.1:5060", "sofia/internal/sip:" + user + "@10.0.0.1:5060;transport=ws"}) != want {
			t.Errorf("%s: %v", user, !want)
		}
	}
	if inUse("{}", []string{"x"}) || inUse("-ERR", nil) {
		t.Error("nothing is up")
	}
}

func TestAdded(t *testing.T) {
	old := []string{"a", "b"}
	for _, c := range []struct {
		now  []string
		want string
	}{{nil, ""}, {[]string{"b"}, ""}, {[]string{"b", "c"}, "c"}, {[]string{"c", "d"}, "c,d"}} {
		if got := added(old, c.now); got != c.want {
			t.Errorf("%v: %q", c.now, got)
		}
	}
}
