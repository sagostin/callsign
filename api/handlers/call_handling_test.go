package handlers

import (
	"encoding/json"
	"testing"

	"callsign/models"
)

func TestCallHandlingList(t *testing.T) {
	db := newTestDB(t, &models.Extension{}, &models.ExtensionProfile{}, &models.CallHandlingRule{}, &models.SettingValue{}, &models.Tenant{}, &models.TenantProfile{}, &models.NumberList{}, &models.HolidayList{}, &models.TimeCondition{},
		&models.ModuleState{}, &models.ClassOfService{}, &models.VoicemailBox{})
	h := &Handler{DB: db}
	app := tenantApp(1)
	do := func(method, path string, body any) (int, map[string]any) {
		in, _ := json.Marshal(body)
		st, raw := doJSON(t, app, method, path, string(in))
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return st, out
	}
	app.Get("/extensions/:ext/call-handling", h.GetCallHandling)
	app.Post("/extensions/:ext/call-rules", h.CreateCallHandlingRule)
	app.Put("/extensions/:ext/call-rules/:ruleId", h.UpdateCallHandlingRule)
	db.Create(&models.Extension{TenantID: 1, Extension: "1001", Enabled: true, ForwardAllEnabled: true, ForwardAllDestination: "1002"})
	db.Create(&models.Extension{TenantID: 2, Extension: "1001", Enabled: true})

	rule := func(steps ...map[string]any) map[string]any {
		return map[string]any{"name": "Nights", "enabled": true, "events": map[string]any{"any_call": true}, "action_type": "steps", "steps": steps}
	}
	if st, _ := do("POST", "/extensions/1/call-rules", rule()); st != 400 {
		t.Errorf("a rule that does nothing: %d", st)
	}
	st, b := do("POST", "/extensions/1/call-rules", rule(map[string]any{"do": "ring", "timeout": 15}, map[string]any{"do": "send", "to": "2000"}))
	if st != 201 {
		t.Fatalf("create: %d %v", st, b)
	}
	if st, b := do("PUT", "/extensions/1/call-rules/1", rule(map[string]any{"do": "send"})); st != 400 {
		t.Errorf("a step without a destination: %d %v", st, b)
	}

	st, b = do("GET", "/extensions/1/call-handling", nil)
	if st != 200 {
		t.Fatalf("list: %d %v", st, b)
	}
	rows := b["data"].(map[string]any)["rows"].(map[string]any)["any_call"].([]any)
	var got []string
	for _, r := range rows {
		m := r.(map[string]any)
		got = append(got, m["from"].(string)+"/"+m["source"].(string)+": "+m["summary"].(string))
	}
	want := []string{"extension/rule: ring the phones and apps, then send to 2000", "extension/forward_all: send to 1002, then voicemail", "built_in/default: ring the phones and apps"}
	if len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Errorf("rows: %q", got)
	}

	// Another tenant's extension isn't shown.
	if st, _ := do("GET", "/extensions/2/call-handling", nil); st != 404 {
		t.Errorf("another tenant's extension: %d", st)
	}
	// A switch changes nothing else about a rule.
	if st, b := do("PUT", "/extensions/1/call-rules/1", map[string]any{"enabled": false}); st != 200 {
		t.Fatalf("switch off: %d %v", st, b)
	}
	var off models.CallHandlingRule
	db.First(&off, 1)
	if off.Enabled || off.Name != "Nights" || len(off.Steps) != 2 || !off.Events.AnyCall {
		t.Errorf("switched off: %+v", off)
	}
	_, b = do("GET", "/extensions/1/call-handling", nil)
	d := b["data"].(map[string]any)
	if n := len(d["rows"].(map[string]any)["any_call"].([]any)); n != 2 || len(d["rules"].([]any)) != 1 {
		t.Errorf("a rule that's off: %d rows, rules %v", n, d["rules"])
	}

	// A rule made switched off stays off, and old kinds show as steps.
	st, b = do("POST", "/extensions/1/call-rules", map[string]any{"name": "Old", "enabled": false,
		"events": map[string]any{"no_answer": true}, "action_type": "forward", "action_target": "1003"})
	made := b["data"].(map[string]any)
	if st != 201 || made["enabled"] != false || made["priority"].(float64) != 20 || len(made["steps"].([]any)) != 3 {
		t.Errorf("made switched off: %d %v", st, b)
	}
	db.First(&off, uint(made["id"].(float64)))
	for _, bad := range []map[string]any{
		{"name": " ", "events": map[string]any{"any_call": true}},
		{"name": "x", "events": map[string]any{}},
		{"name": "x", "events": map[string]any{"any_call": true}, "conditions": []any{map[string]any{"type": "number_list", "op": "in", "value": "7"}}},
	} {
		bad["action_type"], bad["steps"] = "steps", []any{map[string]any{"do": "voicemail"}}
		if st, b := do("POST", "/extensions/1/call-rules", bad); st != 400 {
			t.Errorf("%v: %d %v", bad, st, b)
		}
	}

	// Trying a call.
	app.Post("/extensions/:ext/call-handling/try", h.TryCallHandling)
	st, b = do("POST", "/extensions/1/call-handling/try", map[string]any{"caller": "+447700900123", "at": "2026-12-29T14:30", "goes": "no_answer"})
	if st != 200 {
		t.Fatalf("try: %d %v", st, b)
	}
	stages := b["data"].(map[string]any)["stages"].([]any)
	first := stages[0].(map[string]any)["rows"].([]any)[0].(map[string]any)
	if first["source"] != "forward_all" || first["runs"] != true {
		t.Errorf("try: %v", first)
	}
	if st, _ := do("POST", "/extensions/1/call-handling/try", map[string]any{"goes": "sideways"}); st != 400 {
		t.Errorf("an unknown outcome: %d", st)
	}
	if st, _ := do("POST", "/extensions/2/call-handling/try", map[string]any{}); st != 404 {
		t.Errorf("another tenant's extension: %d", st)
	}

	// Choosing an old action again drops the steps.
	if st, _ := do("PUT", "/extensions/1/call-rules/1", map[string]any{"name": "Nights", "enabled": true,
		"events": map[string]any{"any_call": true}, "action_type": "voicemail", "steps": []any{map[string]any{"do": "end"}}}); st != 200 {
		t.Fatalf("update: %d", st)
	}
	var r models.CallHandlingRule
	db.First(&r, 1)
	if len(r.Steps) != 0 || r.ActionType != "voicemail" {
		t.Errorf("rule: %+v", r)
	}
}
