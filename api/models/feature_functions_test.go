package models

import (
	"errors"
	"strings"
	"testing"
)

// Every default code is stored typed, except the in-call transfer codes.
func TestDefaultTemplatesAreTyped(t *testing.T) {
	for _, mod := range allModules {
		for _, tmpl := range mod.Templates {
			fc := FeatureCode{Code: tmpl.Code, CodeRegex: tmpl.CodeRegex, Name: tmpl.Name,
				Action: tmpl.Action, ActionData: tmpl.ActionData, Function: tmpl.Function, Params: tmpl.Params}
			fnKey, params := fc.TypedFunction()
			if tmpl.Action == FCActionTransfer {
				if fnKey != "" {
					t.Errorf("%s: in-call transfer code mapped to %s", tmpl.Code, fnKey)
				}
				continue
			}
			if fnKey == "" {
				t.Errorf("%s (%s): no typed function", tmpl.Code, tmpl.Action)
				continue
			}
			fc.Function, fc.Params = fnKey, params
			if err := fc.Validate(); err != nil {
				t.Errorf("%s: default code doesn't validate: %v", tmpl.Code, err)
			}
		}
	}
}

func TestLegacyFeatureCodeMapping(t *testing.T) {
	cases := []struct {
		fc     FeatureCode
		fn     string
		params FeatureParams
	}{
		{FeatureCode{Code: "*72", Action: FCActionCallForward}, FnCallForwardSet, FeatureParams{"mode": "enable"}},
		{FeatureCode{Code: "*73", Action: FCActionCallForward}, FnCallForwardSet, FeatureParams{"mode": "disable"}},
		{FeatureCode{Code: "*74", Action: FCActionCallForward}, FnCallForwardSet, FeatureParams{"mode": "toggle"}},
		{FeatureCode{Code: "*44", Action: FCActionDND, ActionData: "disable"}, FnDNDSet, FeatureParams{"mode": "disable"}},
		{FeatureCode{Code: "*82", Action: FCActionRecord, ActionData: "enable"}, FnRecordingSet, FeatureParams{"mode": "enable"}},
		{FeatureCode{Code: "*8", Action: FCActionPickup}, FnPickupGroup, FeatureParams{}},
		{FeatureCode{Code: "**", CodeRegex: `^\*\*(\d+)$`, Action: FCActionPickup, ActionData: "directed"}, FnPickupDirected, FeatureParams{"extension": "from_digits"}},
		{FeatureCode{Code: "*80", Action: FCActionIntercom, ActionData: "1002"}, FnIntercom, FeatureParams{"extension": "fixed", "fixed_extension": "1002"}},
		{FeatureCode{Code: "*57", CodeRegex: `^\*57(\d{2})$`, Action: FCActionParkSlot, ParkLotName: "sales"}, FnParkSlot, FeatureParams{"slot": "from_digits", "lot": "sales"}},
		{FeatureCode{Code: "*56", Action: FCActionPark}, FnParkAuto, FeatureParams{"lot": "default", "announce": "no"}},
		{FeatureCode{Code: "*0", CodeRegex: `^\*0(\d)$`, Action: FCActionSpeedDial}, FnSpeedDial, FeatureParams{"target": "slot"}},
		{FeatureCode{Code: "*85", Action: FCActionConference}, FnConferenceJoin, FeatureParams{"room": "own"}},
		{FeatureCode{Code: "*67", Action: FCActionCallFlowToggle}, FnCallFlowToggle, FeatureParams{"call_flow": "ask"}},
		{FeatureCode{Code: "*5", Action: FCActionTransfer, TransferDest: "5000"}, FnGoTo, FeatureParams{"destination": "5000"}},
		{FeatureCode{Code: "*6", Action: FCActionCustom, ActionData: "answer|playback a.wav"}, FnCustomDialplan, FeatureParams{"commands": "answer\nplayback a.wav"}},
		{FeatureCode{Code: "*7", Action: FCActionWebhook, WebhookURL: "https://x.test/h"}, FnWebhook, FeatureParams{"url": "https://x.test/h", "method": "GET"}},
	}
	for _, c := range cases {
		fn, params := c.fc.TypedFunction()
		if fn != c.fn {
			t.Errorf("%s: function %q, want %q", c.fc.Code, fn, c.fn)
			continue
		}
		for k, v := range c.params {
			if params[k] != v {
				t.Errorf("%s: %s=%q, want %q", c.fc.Code, k, params[k], v)
			}
		}
	}
	if fn, _ := (&FeatureCode{Code: "*1", Action: FCActionTransfer, ActionData: "blind"}).TypedFunction(); fn != "" {
		t.Errorf("in-call transfer mapped to %q", fn)
	}
}

func TestFeatureFunctionValidation(t *testing.T) {
	tid := uint(1)
	code := func(code, regex, fn string, params FeatureParams) *FeatureCode {
		return &FeatureCode{TenantID: &tid, Code: code, CodeRegex: regex, Name: "x", Function: fn, Params: params}
	}

	// Digits after the code need a capture group.
	err := code("*80", "", FnIntercom, FeatureParams{"extension": "from_digits"}).Validate()
	if err == nil || !strings.Contains(err.Error(), "capture group") {
		t.Errorf("intercom without capture: %v", err)
	}
	if err := code("*80", `^\*80(\d+)$`, FnIntercom, FeatureParams{"extension": "from_digits"}).Validate(); err != nil {
		t.Errorf("intercom with capture: %v", err)
	}
	// A fixed number must be dialable.
	if err := code("*80", "", FnIntercom, FeatureParams{"extension": "fixed", "fixed_extension": "10;02"}).Validate(); err == nil {
		t.Error("bad fixed extension accepted")
	}
	// Hidden params are dropped; defaults filled in.
	fc := code("*72", "", FnCallForwardSet, FeatureParams{"destination": "ask", "fixed_destination": "5551234"})
	if err := fc.Validate(); err != nil {
		t.Fatal(err)
	}
	if _, ok := fc.Params["fixed_destination"]; ok || fc.Params["mode"] != "toggle" || fc.Params["type"] != "all" {
		t.Errorf("params not normalized: %v", fc.Params)
	}
	if fc.Action != FCActionCallForward {
		t.Errorf("action %q not taken from the function", fc.Action)
	}
	// Unknown options and values are refused.
	if err := code("*78", "", FnDNDSet, FeatureParams{"mode": "sometimes"}).Validate(); err == nil {
		t.Error("bad mode accepted")
	}
	if err := code("*7", "", FnWebhook, FeatureParams{"url": "file:///etc/passwd"}).Validate(); err == nil {
		t.Error("non-http webhook accepted")
	}

	// Custom dialplan rows go through the registered allowlist.
	old := CustomDialplanValidator
	defer func() { CustomDialplanValidator = old }()
	CustomDialplanValidator = func(app, data, domain string) error {
		if app != "playback" && app != "answer" {
			return errors.New(app + " is not allowed")
		}
		return nil
	}
	if err := code("*6", "", FnCustomDialplan, FeatureParams{"commands": "answer\nplayback ivr/a.wav"}).Validate(); err != nil {
		t.Errorf("allowed rows refused: %v", err)
	}
	if err := code("*6", "", FnCustomDialplan, FeatureParams{"commands": "answer\nsystem rm -rf /"}).Validate(); err == nil {
		t.Error("system row accepted")
	}
	CustomDialplanValidator = nil
	if err := code("*6", "", FnCustomDialplan, FeatureParams{"commands": "answer"}).Validate(); err == nil {
		t.Error("custom code accepted with no validator")
	}
}

func TestMigrateFeatureCodeFunctions(t *testing.T) {
	db := modulesDB(t, "fcmigrate")
	tid := uint(1)
	rows := []FeatureCode{
		{TenantID: &tid, Code: "*72", Name: "fwd", Action: FCActionCallForward, ActionData: "enable", Enabled: true},
		{TenantID: &tid, Code: "*1", Name: "xfer", Action: FCActionTransfer, ActionData: "blind", Enabled: true},
		{TenantID: &tid, Code: "*78", Name: "dnd", Action: FCActionDND, Function: FnDNDSet, Params: FeatureParams{"mode": "toggle"}, Enabled: true},
	}
	for i := range rows {
		if err := db.Create(&rows[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := MigrateFeatureCodeFunctions(db); err != nil {
		t.Fatal(err)
	}
	var fwd, xfer, dnd FeatureCode
	db.First(&fwd, rows[0].ID)
	db.First(&xfer, rows[1].ID)
	db.First(&dnd, rows[2].ID)
	if fwd.Function != FnCallForwardSet || fwd.Params["mode"] != "enable" || fwd.ActionData != "" {
		t.Errorf("forward not migrated: %+v %v", fwd.Function, fwd.Params)
	}
	if xfer.Function != "" || xfer.ActionData != "blind" {
		t.Errorf("in-call transfer changed: %q %q", xfer.Function, xfer.ActionData)
	}
	if dnd.Params["mode"] != "toggle" {
		t.Errorf("typed code changed: %v", dnd.Params)
	}
}

func TestIntegrationRequestParams(t *testing.T) {
	fn, ok := LookupFeatureFunction(FnIntegrationRequest)
	if !ok {
		t.Fatal("not registered")
	}
	p, err := fn.NormalizeParams(FeatureParams{"connector": "3", "request_key": "room_status"})
	if err != nil || p["mode"] != "fire_and_forget" || p["path"] != "" || p["collect"] != "" {
		t.Fatalf("defaults: %v %v", p, err)
	}
	if _, has := p["timeout_ms"]; has {
		t.Error("the wait is kept when not waiting")
	}
	collect := `[{"name":"item","prompt":"Enter the item","min":1,"max":4,"terminator":"#"},{"name":"quantity","prompt":"How many","min":1,"max":2,"terminator":""}]`
	if _, err := fn.NormalizeParams(FeatureParams{"connector": "3", "request_key": "minibar", "collect": collect,
		"mode": "wait", "path": "/rooms/${extension}", "on_success": "Thanks"}); err != nil {
		t.Errorf("full: %v", err)
	}
	for name, in := range map[string]FeatureParams{
		"no connector":    {"request_key": "x"},
		"bad key":         {"connector": "3", "request_key": "Room Status"},
		"bad path":        {"connector": "3", "request_key": "x", "path": "/a/../b"},
		"query in path":   {"connector": "3", "request_key": "x", "path": "/a?b=1"},
		"bad collect":     {"connector": "3", "request_key": "x", "collect": "nope"},
		"twice":           {"connector": "3", "request_key": "x", "collect": `[{"name":"a","prompt":"p","min":1,"max":2},{"name":"a","prompt":"p","min":1,"max":2}]`},
		"too many digits": {"connector": "3", "request_key": "x", "collect": `[{"name":"a","prompt":"p","min":1,"max":30}]`},
		"no prompt":       {"connector": "3", "request_key": "x", "collect": `[{"name":"a","prompt":"","min":1,"max":2}]`},
	} {
		if _, err := fn.NormalizeParams(in); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// The wait is limited when saved.
	fc := FeatureCode{Code: "*22", Name: "Minibar", Function: FnIntegrationRequest,
		Params: FeatureParams{"connector": "3", "request_key": "minibar", "mode": "wait", "timeout_ms": "20000"}}
	if err := fc.Validate(); err == nil || !strings.Contains(err.Error(), "500 to 8000") {
		t.Errorf("long wait: %v", err)
	}
	fc.Params["timeout_ms"] = "3000"
	if err := fc.Validate(); err != nil || fc.Action != FCActionWebhook {
		t.Errorf("wait: %v %s", err, fc.Action)
	}
}
