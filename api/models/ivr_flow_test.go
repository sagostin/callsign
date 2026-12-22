package models

import (
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
)

func ivrFlowDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := destinationsDB(t)
	if err := db.AutoMigrate(&Recording{}, &TimeCondition{}, &HolidayList{}); err != nil {
		t.Fatal(err)
	}
	mustCreate(t, db, &Recording{TenantID: 1, Name: "Welcome", FilePath: "/var/lib/callsign/audio/1_welcome.wav", Enabled: true})
	mustCreate(t, db, &Recording{TenantID: 2, Name: "Theirs", FilePath: "/var/lib/callsign/audio/2_x.wav", Enabled: true})
	mustCreate(t, db, &TimeCondition{TenantID: 1, Name: "Office hours", Extension: "7000", Enabled: true})
	mustCreate(t, db, &TimeCondition{TenantID: 2, Name: "Other", Extension: "7001", Enabled: true})
	mustCreate(t, db, &Destination{TenantID: 1, DestinationNumber: "+15550001111", SMSEnabled: true})
	mustCreate(t, db, &Destination{TenantID: 2, DestinationNumber: "+15550002222", SMSEnabled: true})
	return db
}

func node(id, typ string, config map[string]interface{}) IVRFlowNode {
	return IVRFlowNode{ID: id, Type: typ, Label: id, Config: config}
}

func TestValidateIVRAudio(t *testing.T) {
	db := ivrFlowDB(t)
	for _, ok := range []string{"", "recording:1", "custom:en/us/callie/ivr/8000/hello.wav", "ivr/ivr-welcome.wav",
		"tone_stream://%(250,50,440)", "silence_stream://250", "/usr/share/freeswitch/sounds/en/us/callie/ivr/8000/x.wav",
		"/usr/share/freeswitch/sounds/tenants/1/custom/x.wav",
		"/usr/share/freeswitch/sounds/tenants/1/media/greeting/Main Greeting (v2).wav"} {
		if err := ValidateIVRAudio(db, 1, ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"recording:2", "recording:abc", "custom:../../etc/passwd", "http://evil.test/x.wav",
		"/etc/passwd", "/usr/share/freeswitch/sounds/tenants/2/x.wav", "/usr/share/freeswitch/sounds/../../x.wav",
		"ivr/../../x.wav", "${file}", "shout://x", "/usr/share/freeswitch/sounds/tenants/2/media/greeting/x.wav",
		"/usr/share/freeswitch/sounds/tenants/1/media/x\n.wav"} {
		if err := ValidateIVRAudio(db, 1, bad); err == nil {
			t.Errorf("%q: accepted", bad)
		}
	}
	if got := ResolveIVRAudio(db, 1, "recording:1"); got != "/var/lib/callsign/audio/1_welcome.wav" {
		t.Errorf("recording: %q", got)
	}
	if got := ResolveIVRAudio(db, 1, "custom:ivr/hi.wav"); got != "/usr/share/freeswitch/sounds/tenants/1/ivr/hi.wav" {
		t.Errorf("custom: %q", got)
	}
	if got := ResolveIVRAudio(db, 1, "recording:2"); got != "" {
		t.Errorf("another tenant's recording resolved to %q", got)
	}
}

func TestValidateIVRFlow(t *testing.T) {
	db := ivrFlowDB(t)
	good := IVRFlowData{
		Nodes: []IVRFlowNode{
			node("start", IVRNodeStart, nil),
			node("menu", IVRNodeGather, map[string]interface{}{
				"promptType": "audio", "audioFile": "recording:1", "minDigits": float64(1), "maxDigits": float64(4),
				"directDial": true,
				"options": []interface{}{
					map[string]interface{}{"digits": "1", "label": "Sales", "destType": "queue", "destTarget": "8000"},
					map[string]interface{}{"digits": "2", "label": "Hours"},
					map[string]interface{}{"digits": "0", "destType": "extension", "destTarget": "1001"},
				},
			}),
			node("hours", IVRNodeTimeCondition, map[string]interface{}{"timeConditionId": float64(1)}),
			node("say", IVRNodePlayTTS, map[string]interface{}{"text": "We are open", "engine": "flite", "voice": "slt"}),
			node("vm", IVRNodeVoicemail, map[string]interface{}{"mailboxId": "1001"}),
			node("dial", IVRNodeExtension, map[string]interface{}{"extension": "${caller_input}"}),
			node("go", IVRNodeTransfer, map[string]interface{}{"destType": "time_condition", "destTarget": "7000"}),
			node("api", IVRNodeWebRequest, map[string]interface{}{"method": "GET", "url": "https://api.example.com/x?c=${caller_id}"}),
			node("sms", IVRNodeSendSMS, map[string]interface{}{"from": "+15550001111", "to": "${caller_id}", "body": "hi"}),
			node("cond", IVRNodeCondition, map[string]interface{}{"variable": "caller_input", "operator": "regex", "value": "^9"}),
		},
		Connections: []IVRFlowConnection{
			{ID: "c1", SourceID: "start", TargetID: "menu", SourceOutput: "next"},
			{ID: "c2", SourceID: "menu", TargetID: "hours", SourceOutput: "opt_2"},
			{ID: "c3", SourceID: "hours", TargetID: "say", SourceOutput: "match"},
			{ID: "c4", SourceID: "hours", TargetID: "vm", SourceOutput: "nomatch"},
			{ID: "c5", SourceID: "menu", TargetID: "vm", SourceOutput: "timeout"},
		},
	}
	if err := ValidateIVRFlow(db, 1, &good); err != nil {
		t.Fatalf("valid flow rejected: %v", err)
	}

	bad := []struct {
		name string
		mut  func(f *IVRFlowData)
		want string
	}{
		{"unknown type", func(f *IVRFlowData) { f.Nodes = append(f.Nodes, node("x", "python", nil)) }, "unknown node type"},
		{"other tenant queue", func(f *IVRFlowData) {
			f.Nodes = append(f.Nodes, node("q", IVRNodeQueue, map[string]interface{}{"queueId": "8001"}))
		}, "doesn't exist"},
		{"empty destination", func(f *IVRFlowData) {
			f.Nodes = append(f.Nodes, node("q", IVRNodeRingGroup, map[string]interface{}{"groupId": ""}))
		}, "choose"},
		{"option to missing extension", func(f *IVRFlowData) {
			f.Nodes[1].Config["options"] = []interface{}{map[string]interface{}{"digits": "1", "destType": "extension", "destTarget": "9999"}}
		}, "key 1"},
		{"duplicate key", func(f *IVRFlowData) {
			f.Nodes[1].Config["options"] = []interface{}{map[string]interface{}{"digits": "1"}, map[string]interface{}{"digits": "1"}}
		}, "used twice"},
		{"bad key", func(f *IVRFlowData) {
			f.Nodes[1].Config["options"] = []interface{}{map[string]interface{}{"digits": "a"}}
		}, "keys must be"},
		{"other tenant recording", func(f *IVRFlowData) { f.Nodes[1].Config["audioFile"] = "recording:2" }, "doesn't exist"},
		{"min > max", func(f *IVRFlowData) { f.Nodes[1].Config["minDigits"] = float64(5) }, "less than minimum"},
		{"other tenant time condition", func(f *IVRFlowData) { f.Nodes[2].Config["timeConditionId"] = float64(2) }, "choose a time condition"},
		{"cloud tts", func(f *IVRFlowData) { f.Nodes[3].Config["engine"] = "google" }, "isn't available"},
		{"private url", func(f *IVRFlowData) { f.Nodes[7].Config["url"] = "http://169.254.169.254/latest" }, "private"},
		{"localhost url", func(f *IVRFlowData) { f.Nodes[7].Config["url"] = "http://localhost:8080/api" }, "local"},
		{"other tenant sms number", func(f *IVRFlowData) { f.Nodes[8].Config["from"] = "+15550002222" }, "SMS numbers"},
		{"bad regex", func(f *IVRFlowData) { f.Nodes[9].Config["value"] = "([" }, "pattern"},
		{"retired database node", func(f *IVRFlowData) {
			f.Nodes = append(f.Nodes, node("db", "database", map[string]interface{}{"connection": "default", "query": "SELECT * FROM users"}))
		}, "unknown node type"},
		{"variable outside number", func(f *IVRFlowData) {
			f.Nodes = append(f.Nodes, node("ext", IVRNodeExternal, map[string]interface{}{"number": "${caller_input}"}))
		}, "not a phone number"},
		{"dangling connection", func(f *IVRFlowData) {
			f.Connections = append(f.Connections, IVRFlowConnection{SourceID: "menu", TargetID: "gone", SourceOutput: "invalid"})
		}, "doesn't exist"},
		{"wrong port", func(f *IVRFlowData) {
			f.Connections = append(f.Connections, IVRFlowConnection{SourceID: "menu", TargetID: "say", SourceOutput: "opt_1"})
		}, `no "opt_1" output`},
		{"port connected twice", func(f *IVRFlowData) {
			f.Connections = append(f.Connections, IVRFlowConnection{SourceID: "menu", TargetID: "say", SourceOutput: "timeout"})
		}, "connected twice"},
		{"two starts", func(f *IVRFlowData) { f.Nodes = append(f.Nodes, node("start2", IVRNodeStart, nil)) }, "one start"},
	}
	for _, c := range bad {
		f := cloneFlow(good)
		c.mut(&f)
		err := ValidateIVRFlow(db, 1, &f)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want %q", c.name, err, c.want)
		}
	}
}

func cloneFlow(f IVRFlowData) IVRFlowData {
	out := IVRFlowData{Connections: append([]IVRFlowConnection{}, f.Connections...)}
	for _, n := range f.Nodes {
		c := map[string]interface{}{}
		for k, v := range n.Config {
			c[k] = v
		}
		n.Config = c
		out.Nodes = append(out.Nodes, n)
	}
	return out
}

func TestValidateIVRMenuSettings(t *testing.T) {
	db := ivrFlowDB(t)
	if err := ValidateIVRMenu(db, 1, &IVRMenu{Ringback: "uk-ring", CallerIDPrefix: "IVR:", GreetLong: "recording:1"}); err != nil {
		t.Fatal(err)
	}
	for _, m := range []IVRMenu{
		{Ringback: "${evil}"},
		{CallerIDPrefix: "x\nexecute-app-name: hangup"},
		{CallerIDPrefix: "${system(rm)}"},
		{GreetLong: "/etc/shadow"},
	} {
		if err := ValidateIVRMenu(db, 1, &m); err == nil {
			t.Errorf("%+v accepted", m)
		}
	}
}

func TestIVRNodeOutputsAndDestinations(t *testing.T) {
	menu := node("m", IVRNodeGather, map[string]interface{}{"options": []interface{}{
		map[string]interface{}{"digits": "1", "destType": "queue", "destTarget": "8000"},
		map[string]interface{}{"digits": "2"},
	}})
	outs := strings.Join(IVRNodeOutputs(&menu), ",")
	if outs != "match,timeout,invalid,opt_2" {
		t.Errorf("outputs %s", outs)
	}
	f := IVRFlowData{Nodes: []IVRFlowNode{menu,
		node("q", IVRNodeQueue, map[string]interface{}{"queueId": "8000"}),
		node("tc", IVRNodeTimeCondition, map[string]interface{}{"timeConditionId": float64(1)}),
		node("h", IVRNodeHangup, nil)}}
	refs := IVRFlowDestinations(&f)
	if len(refs) != 3 || refs[0].Field != "key 1 of m" || refs[1].Type != DestQueue || refs[2].Type != DestTimeCondition {
		t.Errorf("refs %+v", refs)
	}
}

func TestDestinationUsageFindsFlowNodes(t *testing.T) {
	db := ivrFlowDB(t)
	mustCreate(t, db, &IVRMenu{TenantID: 1, Name: "Flow", Extension: "5001", Enabled: true, FlowData: IVRFlowData{
		Nodes: []IVRFlowNode{
			node("m", IVRNodeGather, map[string]interface{}{"options": []interface{}{
				map[string]interface{}{"digits": "1", "destType": "queue", "destTarget": "8000"}}}),
			node("tc", IVRNodeTimeCondition, map[string]interface{}{"timeConditionId": float64(1)}),
		}}})
	uses := DestinationUsage(db, 1, DestQueue, "8000")
	if len(uses) != 1 || uses[0].Name != "Flow" || uses[0].Field != "key 1 of m" {
		t.Errorf("queue usage %+v", uses)
	}
	if uses := DestinationUsage(db, 1, DestTimeCondition, "7000"); len(uses) != 1 {
		t.Errorf("time condition usage %+v", uses)
	}
}

func TestTimeConditionStateAt(t *testing.T) {
	tc := TimeCondition{Timezone: "America/New_York", Rules: TimeRules{
		{Weekdays: []int{1, 2, 3, 4, 5}, StartTime: "09:00", EndTime: "17:00"},
		{Weekdays: []int{6}, StartTime: "22:00", EndTime: "02:00"},
	}}
	ny, _ := time.LoadLocation("America/New_York")
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, ny)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	cases := map[string]string{
		"2026-12-21 10:00": TimeStateMatch,   // Monday
		"2026-12-21 17:00": TimeStateNoMatch, // end is exclusive
		"2026-12-20 10:00": TimeStateNoMatch, // Sunday
		"2026-12-26 23:30": TimeStateMatch,   // Saturday, window crosses midnight
		"2026-12-25 10:00": TimeStateHoliday,
	}
	for when, want := range cases {
		if got := tc.StateAt([]string{"2026-12-25"}, at(when).UTC()); got != want {
			t.Errorf("%s: %s, want %s", when, got, want)
		}
	}
	if got := (&TimeCondition{}).StateAt(nil, time.Now()); got != TimeStateMatch {
		t.Errorf("no schedule: %s", got)
	}
}
