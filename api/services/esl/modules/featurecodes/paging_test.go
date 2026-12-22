package featurecodes

import "testing"

func TestBusyExtensions(t *testing.T) {
	js := `{"rows":[
	 {"uuid":"a","callstate":"ACTIVE","presence_id":"1002@pbx.test","call_uuid":"a"},
	 {"uuid":"b","callstate":"RINGING","presence_id":"1003@pbx.test","call_uuid":"b"},
	 {"uuid":"me","callstate":"ACTIVE","presence_id":"1005@pbx.test","call_uuid":"me"},
	 {"uuid":"c","callstate":"ACTIVE","presence_id":"1004@other.test","call_uuid":"c"}]}`
	b := busyExtensions(js, "pbx.test", "me")
	if !b["1002"] || b["1003"] || b["1005"] || b["1004"] || len(b) != 1 {
		t.Fatalf("got %v", b)
	}
}
