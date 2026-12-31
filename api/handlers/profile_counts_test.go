package handlers

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"callsign/services/esl"
)

func TestCountProfiles(t *testing.T) {
	connected, api := fsConnected, fsAPIFunc
	t.Cleanup(func() { fsConnected, fsAPIFunc = connected, api })
	fsConnected = func(*Handler) bool { return true }
	channels := `{"row_count":4,"rows":[
		{"uuid":"a","call_uuid":"a","name":"sofia/internal/1001@one.test"},
		{"uuid":"b","call_uuid":"a","name":"sofia/internal/1002@192.0.2.1:5060"},
		{"uuid":"c","call_uuid":"","name":"sofia/internal/1003@one.test"},
		{"uuid":"d","call_uuid":"c","name":"sofia/external/16045550100"},
		{"uuid":"e","call_uuid":"e","name":"loopback/9000-a"}]}`
	fsAPIFunc = func(_ *Handler, cmd string) (string, error) {
		switch cmd {
		case "show channels as json":
			return channels, nil
		case "sofia xmlstatus profile internal reg":
			return `<?xml version="1.0" encoding="ISO-8859-1"?><profile><registrations>
				<registration><user>1001@one.test</user><status>Registered(UDP)(unknown) exp(2026-12-30 10:06:57) expsecs(47)</status></registration>
				<registration><user>1002@one.test</user><status>Registered(UDP)(unknown) exp(2026-12-01 10:06:57) expsecs(-90000)</status></registration>
				</registrations></profile>`, nil
		}
		return "", errors.New("no answer")
	}
	h := &Handler{ESLManager: &esl.Manager{}}
	status := strings.Join([]string{
		"   Name\t   Type\t   Data\tState", "====",
		"   one.test\t  alias\t  internal\tALIASED",
		"   external\tprofile\t  sip:mod_sofia@192.0.2.1:5080\tRUNNING (1)",
		"   external::carrier\tgateway\t  sip:x@192.0.2.9\tREGED",
		"   external::second\tgateway\t  sip:y@192.0.2.8\tNOREG",
		"   internal\tprofile\t  sip:mod_sofia@192.0.2.1:5060\tRUNNING (3)",
		"   old\tprofile\t  sip:mod_sofia@192.0.2.1:5070\tDOWN (0)",
	}, "\n")
	see := func(want string) {
		t.Helper()
		got, _ := json.Marshal(h.countProfiles(status))
		if string(got) != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
	// Phones that are gone don't count, two legs are one call, and what
	// can't be read isn't 0.
	see(`{"external":{"trunks":2,"calls":1},"internal":{"registrations":1,"trunks":0,"calls":2}}`)
	channels = "-ERR"
	see(`{"external":{"trunks":2},"internal":{"registrations":1,"trunks":0}}`)
}
