package featurecodes

import "testing"

func TestRingingLegFor(t *testing.T) {
	rows := `{"row_count":6,"rows":[
	 {"uuid":"a-leg","direction":"inbound","callstate":"RINGING","presence_id":"","created_epoch":"100"},
	 {"uuid":"late","direction":"outbound","callstate":"RINGING","presence_id":"1001@pbx.test","created_epoch":"300"},
	 {"uuid":"early","direction":"outbound","callstate":"EARLY","presence_id":"1001@PBX.test","created_epoch":"200"},
	 {"uuid":"talking","direction":"outbound","callstate":"ACTIVE","presence_id":"1001@pbx.test","created_epoch":"50"},
	 {"uuid":"other-tenant","direction":"outbound","callstate":"RINGING","presence_id":"1002@other.test","created_epoch":"10"},
	 {"uuid":"mine","direction":"outbound","callstate":"RINGING","presence_id":"1002@pbx.test","created_epoch":"20","call_uuid":"me"}
	]}`
	cases := []struct {
		exts []string
		want string
	}{
		{[]string{"1001"}, "early"}, // longest ringing; answered legs ignored
		{[]string{"1002"}, ""},      // the caller's own call, other tenant's leg
		{[]string{"1003"}, ""},      // nothing ringing there
		{[]string{"1003", "1001"}, "early"},
	}
	for _, c := range cases {
		if got := ringingLegFor(rows, c.exts, "pbx.test", "me"); got != c.want {
			t.Errorf("%v: got %q, want %q", c.exts, got, c.want)
		}
	}
	if got := ringingLegFor(`{"row_count": 0}`, []string{"1001"}, "pbx.test", ""); got != "" {
		t.Errorf("no channels: %q", got)
	}
}
