package featurecodes

import "testing"

func TestActiveLegFor(t *testing.T) {
	rows := `{"row_count":5,"rows":[
	 {"uuid":"a-1005","callstate":"ACTIVE","presence_id":"1005@pbx.test","call_uuid":"a-1005","created_epoch":"100"},
	 {"uuid":"b-1002","callstate":"ACTIVE","presence_id":"1002@pbx.test","call_uuid":"a-1005","created_epoch":"101"},
	 {"uuid":"r-1002","callstate":"RINGING","presence_id":"1002@pbx.test","call_uuid":"x","created_epoch":"200"},
	 {"uuid":"o-1002","callstate":"ACTIVE","presence_id":"1002@other.test","call_uuid":"y","created_epoch":"300"},
	 {"uuid":"me","callstate":"ACTIVE","presence_id":"1001@pbx.test","call_uuid":"me","created_epoch":"400"}]}`
	for _, c := range []struct{ ext, leg, call string }{
		{"1002", "b-1002", "a-1005"}, // the answered leg, in its call; not ringing, not another domain
		{"1005", "a-1005", "a-1005"},
		{"1001", "", ""}, // the monitor's own call
		{"1003", "", ""},
	} {
		leg, call := activeLegFor(rows, c.ext, "pbx.test", "me")
		if leg != c.leg || call != c.call {
			t.Errorf("%s: got %q %q, want %q %q", c.ext, leg, call, c.leg, c.call)
		}
	}
}
