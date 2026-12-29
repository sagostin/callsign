package handlers

import "testing"

func TestCheckDialplanAction(t *testing.T) {
	const domain = "pbx.test"
	allowed := []struct{ app, data string }{
		{"bridge", "user/1001@${domain_name}"},
		{"transfer", "1001 XML pbx.test"},
		{"transfer", "1001"},
		{"set", "hangup_after_bridge=true"},
		{"playback", "ivr/ivr-welcome.wav"},
	}
	for _, a := range allowed {
		if err := checkDialplanAction(a.app, a.data, domain, 3); err != nil {
			t.Errorf("%s %q rejected: %v", a.app, a.data, err)
		}
	}
	rejected := []struct{ app, data string }{
		{"system", "touch /tmp/x"},
		{"bgsystem", "id"},
		{"lua", "evil.lua"},
		{"socket", "10.0.0.1:9001 async full"},
		{"set", "x=${system(id)}"},
		{"set", "x=${system id}"},
		{"set", "x=${sys${none}tem(id)}"},
		{"set", "execute_on_answer=system id"},
		{"set", "api_hangup_hook=system id"},
		{"bridge", "{execute_on_answer=lua x}user/1001"},
		{"transfer", "1001 XML other.tenant"},
		{"bridge", "loopback/1001/other.tenant"},
		{"playback", "`id`"},
	}
	for _, r := range rejected {
		if checkDialplanAction(r.app, r.data, domain, 3) == nil {
			t.Errorf("%s %q accepted", r.app, r.data)
		}
	}
}

func TestFilterChannelsJSON(t *testing.T) {
	raw := `{"row_count":3,"rows":[{"uuid":"a","context":"pbx.test"},{"uuid":"b","presence_id":"1001@pbx.test"},{"uuid":"c","context":"other.test"}]}`
	got := filterChannelsJSON(raw, liveScope{domain: "pbx.test"})
	want := `{"row_count":2,"rows":[{"context":"pbx.test","uuid":"a"},{"presence_id":"1001@pbx.test","uuid":"b"}]}`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestFilterSofiaRegistrations(t *testing.T) {
	raw := "Registrations:\n====\n\nCall-ID: 1\nUser: 1001@pbx.test\n\nCall-ID: 2\nUser: 2001@other.test\n\nTotal items returned: 2\n"
	got := filterSofiaRegistrations(raw, liveScope{domain: "pbx.test"})
	if want := "Registrations:\n====\n\nCall-ID: 1\nUser: 1001@pbx.test\n\nTotal items returned: 2\n"; got != want {
		t.Fatalf("got %q", got)
	}
}
