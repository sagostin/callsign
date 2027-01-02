package ivr

import (
	"testing"

	"callsign/models"
	"callsign/services/esl"
	"callsign/services/esl/esltest"
)

func TestCallInAMenu(t *testing.T) {
	db := esltest.DB(t, &models.IVRMenuOption{}, &models.TimeCondition{}, &models.HolidayList{})
	cfg := func(kv ...interface{}) map[string]interface{} {
		m := map[string]interface{}{}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	key := func(digits, typ, target string) map[string]interface{} {
		return cfg("digits", digits, "destType", typ, "destTarget", target)
	}
	urgent := key("1", "extension", "1001")
	urgent["queuePriority"], urgent["queueSkillId"] = "urgent", 3
	flow := models.IVRFlowData{
		Nodes: []models.IVRFlowNode{
			{ID: "s", Type: "ivr_start"},
			{ID: "menu", Type: "gather", Config: cfg("ttsText", "Hello ${caller_name}", "maxRetries", 2, "maxTimeouts", 2, "maxDigits", 4, "directDial", true,
				"options", []interface{}{urgent, key("2", "", ""), key("3", "ring_group", "6999")})},
			{ID: "set", Type: "set_variable", Config: cfg("name", "team", "value", "support")},
			{ID: "if", Type: "condition", Config: cfg("variable", "team", "operator", "==", "value", "support")},
			{ID: "two", Type: "extension", Config: cfg("extension", "1002")},
			{ID: "bye", Type: "play_audio", Config: cfg("audioFile", "ivr/ivr-thank_you.wav")},
		},
		Connections: []models.IVRFlowConnection{
			{SourceID: "s", SourceOutput: "next", TargetID: "menu"},
			{SourceID: "menu", SourceOutput: "opt_2", TargetID: "set"},
			{SourceID: "set", SourceOutput: "next", TargetID: "if"},
			{SourceID: "if", SourceOutput: "true", TargetID: "two"},
			{SourceID: "menu", SourceOutput: "invalid", TargetID: "bye"},
		},
	}
	esltest.Create(t, db, &models.Tenant{Name: "B", Domain: "b.test", Enabled: true},
		&models.IVRMenu{TenantID: 1, Name: "Main", Extension: "7000", Enabled: true, FlowData: flow},
		&models.IVRMenu{TenantID: 2, Name: "Theirs", Extension: "7001", Enabled: true, FlowData: flow})
	svc := New()
	if err := svc.Init(esl.NewManager(nil, db)); err != nil {
		t.Fatal(err)
	}
	call := func(to string, info esltest.Vars, keys ...string) []string {
		t.Helper()
		v := esltest.Vars{"Caller-Destination-Number": to}
		for k, x := range info {
			v[k] = x
		}
		return esltest.Call(t, v, esltest.Keys("ivr_digits", keys...), svc.Handle)
	}
	last := func(apps []string) string { return apps[len(apps)-1] }

	for _, c := range []struct {
		name string
		keys []string
		ends string
	}{
		{"a key's own destination", []string{"1"}, "transfer 1001 XML a.test"},
		{"a key that leads through steps", []string{"2"}, "transfer 1002 XML a.test"},
		{"wrong, then right", []string{"9", "1"}, "transfer 1001 XML a.test"},
		{"nothing, then right", []string{"", "1"}, "transfer 1001 XML a.test"},
		{"an extension dialled", []string{"1002"}, "transfer 1002 XML a.test"},
		{"wrong twice follows its way out", []string{"9", "9"}, "hangup"},
		{"nothing twice, and nowhere to go", []string{"", ""}, "hangup"},
	} {
		if apps := call("7000", nil, c.keys...); last(apps) != c.ends {
			t.Errorf("%s: %q", c.name, apps)
		}
	}
	if apps := call("7000", nil, "1"); !esltest.Has(apps, "set callsign_queue_priority=urgent") || !esltest.Has(apps, "set callsign_queue_skill=3") {
		t.Errorf("what a key says of its callers: %q", apps)
	}
	if apps := call("7000", nil, "2"); esltest.Has(apps, "callsign_queue") {
		t.Errorf("a key that says nothing: %q", apps)
	}
	if apps := call("7000", nil, "1"); !esltest.Has(apps, "Hello Ann") {
		t.Errorf("the greeting: %q", apps)
	}
	if apps := call("7000", nil, "9", "9"); !esltest.Has(apps, "playback ivr/ivr-thank_you.wav") {
		t.Errorf("wrong twice: %q", apps)
	}
	if apps := call("7000", nil, "3"); esltest.Has(apps, "transfer") {
		t.Errorf("a key to a ring group that is gone: %q", apps)
	}

	// Another tenant's menu, and a call that doesn't say whose it is.
	if apps := call("7001", nil, "1"); esltest.Has(apps, "play_and_get_digits") {
		t.Errorf("another tenant's menu: %q", apps)
	}
	if apps := call("7000", esltest.Vars{"Variable_tenant_id": "", "Variable_domain_name": ""}, "1"); esltest.Has(apps, "play_and_get_digits") {
		t.Errorf("no tenant: %q", apps)
	}
	if steps := esltest.Steps(t, db); !esltest.Has(steps, "Pressed 1") || !esltest.Has(steps, "Sent to") {
		t.Errorf("the journey: %q", steps)
	}
}
