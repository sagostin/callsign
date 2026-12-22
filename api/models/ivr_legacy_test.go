package models

import (
	"strings"
	"testing"
)

func legacyMenu() IVRMenu {
	return IVRMenu{
		TenantID: 1, Name: "Main", Extension: "5100", Enabled: true,
		GreetLong: "recording:1", GreetShort: "ivr/ivr-please_try_again.wav",
		InvalidSound: "ivr/ivr-that_was_an_invalid_entry.wav", ExitSound: "ivr/ivr-thank_you.wav",
		Timeout: 7, MaxFailures: 2, MaxTimeouts: 4, DigitLen: 4, InterDigitTime: 1500,
		Options: []IVRMenuOption{
			{Digits: "1", Action: IVRActionTransfer, ActionParam: "1001", Enabled: true, Description: "Alice"},
			{Digits: "2", Action: IVRActionQueue, ActionParam: "8000", Enabled: true},
			{Digits: "3", Action: IVRActionPlayback, ActionParam: "recording:1", Enabled: true},
			{Digits: "4", Action: IVRActionRepeat, Enabled: true},
			{Digits: "5", Action: IVRActionIVR, ActionParam: "5000", Enabled: true},
			{Digits: "0", Action: IVRActionExit, Enabled: true},
			{Digits: "7", Action: IVRActionVoicemail, ActionParam: "1001", Enabled: false}, // off: left out
			{Digits: "9", Action: "fax", ActionParam: "x", Enabled: true},                  // unknown
		},
	}
}

func connTo(f IVRFlowData, src, port string) string {
	for _, c := range f.Connections {
		if c.SourceID == src && c.SourceOutput == port {
			return c.TargetID
		}
	}
	return ""
}

func TestIVRFlowFromOptions(t *testing.T) {
	db := ivrFlowDB(t)
	m := legacyMenu()
	flow, skipped := IVRFlowFromOptions(&m)
	if len(skipped) != 1 || !strings.Contains(skipped[0], `key 9: unknown action "fax"`) {
		t.Fatalf("skipped = %v", skipped)
	}
	if err := ValidateIVRFlow(db, 1, &flow); err != nil {
		t.Fatalf("converted flow doesn't validate: %v", err)
	}
	if connTo(flow, "start", "next") != "menu" {
		t.Fatal("start isn't connected to the menu")
	}
	var menu *IVRFlowNode
	for i := range flow.Nodes {
		if flow.Nodes[i].ID == "menu" {
			menu = &flow.Nodes[i]
		}
	}
	c := menu.Config
	if c["audioFile"] != "recording:1" || c["retryAudioFile"] != m.GreetShort || c["invalidSound"] != m.InvalidSound ||
		c["timeout"] != 7 || c["maxRetries"] != 2 || c["maxTimeouts"] != 4 || c["maxDigits"] != 1 || c["interDigitTimeout"] != 1500 {
		t.Fatalf("menu settings: %v", c)
	}
	got := map[string]string{}
	for _, o := range IVRGatherOptions(c) {
		got[o.Digits] = o.DestType + ":" + o.DestTarget
	}
	want := map[string]string{"1": "extension:1001", "2": "queue:8000", "3": ":", "4": ":", "5": "ivr:5000", "0": "hangup:"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("key %s = %q, want %q", k, got[k], v)
		}
	}
	if _, ok := got["7"]; ok {
		t.Error("disabled key converted")
	}
	// Play and repeat come back to the menu; running out of tries says goodbye.
	for _, k := range []string{"3", "4"} {
		step := connTo(flow, "menu", "opt_"+k)
		if step == "" || connTo(flow, step, "next") != "menu" {
			t.Errorf("key %s: %q doesn't return to the menu", k, step)
		}
	}
	if connTo(flow, "menu", "invalid") != "exit" || connTo(flow, "menu", "timeout") != "exit" {
		t.Error("invalid/timeout don't play the exit sound")
	}

	// Direct dial keeps the longer digit count.
	m.DirectDial = true
	flow, _ = IVRFlowFromOptions(&m)
	if IVRConfigInt(flow.Nodes[1].Config, "maxDigits", 0) != 4 {
		t.Errorf("direct dial maxDigits = %v", flow.Nodes[1].Config["maxDigits"])
	}

	// A menu with no keys plays its greeting and ends.
	empty := IVRMenu{TenantID: 1, GreetLong: "recording:1"}
	flow, _ = IVRFlowFromOptions(&empty)
	if len(flow.Nodes) != 2 || connTo(flow, "start", "next") != "greeting" {
		t.Fatalf("empty menu: %+v", flow)
	}
	if err := ValidateIVRFlow(db, 1, &flow); err != nil {
		t.Fatal(err)
	}
}

func TestNormalizeIVRFlowDatabaseNode(t *testing.T) {
	db := ivrFlowDB(t)
	f := IVRFlowData{
		Nodes: []IVRFlowNode{
			node("start", IVRNodeStart, nil),
			node("db", "database", map[string]interface{}{"connection": "rest", "query": "https://api.example.com/x?n=${caller_id}", "result_variable": "acct"}),
			node("say", IVRNodeSayDigits, map[string]interface{}{"value": "${acct}", "format": "digits"}),
			node("bye", IVRNodeHangup, nil),
		},
		Connections: []IVRFlowConnection{
			{SourceID: "start", SourceOutput: "next", TargetID: "db"},
			{SourceID: "db", SourceOutput: "empty", TargetID: "say"},
			{SourceID: "db", SourceOutput: "error", TargetID: "bye"},
		},
	}
	if !NormalizeIVRFlow(&f) {
		t.Fatal("not changed")
	}
	if f.Nodes[1].Type != IVRNodeWebRequest || f.Nodes[1].Config["url"] != "https://api.example.com/x?n=${caller_id}" ||
		f.Nodes[1].Config["responseVar"] != "acct" || f.Nodes[1].Config["method"] != "GET" {
		t.Fatalf("node: %+v", f.Nodes[1])
	}
	if connTo(f, "db", "success") != "say" || connTo(f, "db", "error") != "bye" {
		t.Fatalf("connections: %+v", f.Connections)
	}
	if err := ValidateIVRFlow(db, 1, &f); err != nil {
		t.Fatal(err)
	}
	if NormalizeIVRFlow(&f) {
		t.Error("second pass changed it again")
	}
}

func TestPrepareIVRMenuForSave(t *testing.T) {
	m := legacyMenu()
	if err := PrepareIVRMenuForSave(&m); err == nil || !strings.Contains(err.Error(), "unknown action") {
		t.Fatalf("bad key accepted: %v", err)
	}
	m = legacyMenu()
	m.Options = m.Options[:6]
	if err := PrepareIVRMenuForSave(&m); err != nil {
		t.Fatal(err)
	}
	if m.Options != nil || len(m.FlowData.Nodes) == 0 {
		t.Fatalf("not converted: options %v, nodes %d", m.Options, len(m.FlowData.Nodes))
	}
	// A flow is kept as sent, and any key list beside it dropped.
	saved := m.FlowData
	m.Options = []IVRMenuOption{{Digits: "8", Action: IVRActionHangup, Enabled: true}}
	if err := PrepareIVRMenuForSave(&m); err != nil || m.Options != nil || len(m.FlowData.Nodes) != len(saved.Nodes) {
		t.Fatalf("flow replaced: %v", err)
	}
}

func TestMigrateIVRMenusToFlows(t *testing.T) {
	db := ivrFlowDB(t)
	if err := db.AutoMigrate(&AppMigration{}); err != nil {
		t.Fatal(err)
	}
	m := legacyMenu()
	opts := m.Options
	m.Options = nil
	mustCreate(t, db, &m)
	for i := range opts {
		opts[i].IVRMenuID, opts[i].TenantID = m.ID, 1
		mustCreate(t, db, &opts[i])
	}
	// gorm's default:true turns a created false into true.
	db.Model(&IVRMenuOption{}).Where("ivr_menu_id = ? AND digits = ?", m.ID, "7").Update("enabled", false)
	withDB := IVRMenu{TenantID: 1, Name: "Lookup", Extension: "5200", Enabled: true, FlowData: IVRFlowData{
		Nodes:       []IVRFlowNode{node("start", IVRNodeStart, nil), node("db", "database", map[string]interface{}{"connection": "rest", "query": "https://api.example.com/"})},
		Connections: []IVRFlowConnection{{SourceID: "start", SourceOutput: "next", TargetID: "db"}},
	}}
	mustCreate(t, db, &withDB)

	if err := MigrateIVRMenusToFlows(db); err != nil {
		t.Fatal(err)
	}
	var got IVRMenu
	db.Preload("Options").First(&got, m.ID)
	if len(got.Options) != 0 || len(got.FlowData.Nodes) < 4 {
		t.Fatalf("menu not converted: %d options, %d nodes", len(got.Options), len(got.FlowData.Nodes))
	}
	if err := ValidateIVRFlow(db, 1, &got.FlowData); err != nil {
		t.Fatalf("migrated flow invalid: %v", err)
	}
	var lookup IVRMenu
	db.First(&lookup, withDB.ID)
	if lookup.FlowData.Nodes[1].Type != IVRNodeWebRequest {
		t.Fatalf("database node kept: %+v", lookup.FlowData.Nodes[1])
	}
	// Runs once.
	mustCreate(t, db, &IVRMenuOption{IVRMenuID: m.ID, TenantID: 1, Digits: "6", Action: IVRActionHangup, Enabled: true})
	if err := MigrateIVRMenusToFlows(db); err != nil {
		t.Fatal(err)
	}
	var n int64
	db.Model(&IVRMenuOption{}).Count(&n)
	if n != 1 {
		t.Fatalf("migration ran twice (options = %d)", n)
	}
}
