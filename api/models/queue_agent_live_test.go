package models

import "testing"

func TestLiveContact(t *testing.T) {
	for name, want := range map[string]string{
		"1001@one.test":                 "user/1001@one.test",
		"2001@two.test":                 "", // another tenant's agent
		"":                              "",
		"1001":                          "",
		"1001@one.test\n\napi shutdown": "",
		"1 1@one.test":                  "",
		"1001@one.test@one.test":        "",
	} {
		got, ok := QueueAgent{AgentName: name, Contact: "sofia/gateway/x/900"}.LiveContact("one.test")
		if got != want || ok != (want != "") {
			t.Errorf("%q: %q %v, want %q", name, got, ok, want)
		}
	}
	if _, ok := (QueueAgent{AgentName: "1001@"}).LiveContact(""); ok {
		t.Error("no domain must not match")
	}
	if s := (QueueAgent{Status: "Available'\n\napi x"}).LiveStatus(); s != AgentStatusLoggedOut {
		t.Errorf("status %q", s)
	}
}
