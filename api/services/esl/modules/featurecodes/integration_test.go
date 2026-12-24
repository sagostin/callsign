package featurecodes

import (
	"testing"

	"callsign/models"
)

func TestParseAnswer(t *testing.T) {
	for body, want := range map[string]struct {
		ok     bool
		action string
	}{
		"":                             {true, ""},
		`{}`:                           {true, ""},
		`{"action":"say","text":"Hi"}`: {true, "say"},
		`{"action":"transfer","destination":{"type":"extension","target":"100"}}`: {true, "transfer"},
		`{"action":"hangup"}`:    {true, "hangup"},
		`{"action":"originate"}`: {false, "originate"},
		`thanks`:                 {false, ""},
	} {
		a, ok := parseAnswer(body)
		if ok != want.ok || a.Action != want.action {
			t.Errorf("%q: got %v %q", body, ok, a.Action)
		}
	}
	a, _ := parseAnswer(`{"action":"transfer","destination":{"type":"queue","target":"Sales"}}`)
	if a.Destination.Type != "queue" || a.Destination.Target != "Sales" {
		t.Errorf("destination: %+v", a.Destination)
	}
}

func TestRequestData(t *testing.T) {
	ctx := &ExecutionContext{FeatureCode: &models.FeatureCode{Code: "*22"}, Params: models.FeatureParams{"request_key": "minibar"},
		CallerID: "+15125550100", CallerName: "Room 2104", AuthExt: "2104", DestNumber: "*22145",
		Captures: map[string]string{"1": "145"}, UUID: "call-1"}
	d := requestData(ctx, map[string]string{"quantity": "2"})
	if d.RequestKey != "minibar" || d.Code != "*22" || d.Dialed != "*22145" || d.Captures["1"] != "145" ||
		d.Collected["quantity"] != "2" || d.Caller.Extension != "2104" || d.Caller.CallerID != "+15125550100" || d.CallID != "call-1" {
		t.Errorf("data: %+v", d)
	}
	if d := requestData(ctx, nil); d.Collected == nil {
		t.Error("collected is null")
	}
}

func TestSpokenText(t *testing.T) {
	if got := spokenText("Two items\r\nadded | thanks\x00"); got != "Two items added thanks" {
		t.Errorf("got %q", got)
	}
}

func TestTTSFile(t *testing.T) {
	if got := ttsFile("I'll call | you\nback"); got != "'tts://flite|kal|Ill call you back'" {
		t.Errorf("got %q", got)
	}
}
