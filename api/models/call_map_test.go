package models

import (
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
)

func callMapDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := destinationsDB(t)
	if err := db.AutoMigrate(&Dialplan{}, &DialplanDetail{}, &RingGroupDestination{}, &QueueAgent{},
		&CallHandlingRule{}, &ExtensionProfile{}, &FaxBox{}, &HolidayList{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func buildMap(t *testing.T, db *gorm.DB, at time.Time) *CallMap {
	t.Helper()
	m, err := BuildCallMap(db, 1, at)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, n := range m.Nodes {
		if ids[n.ID] {
			t.Errorf("node %s is listed twice", n.ID)
		}
		ids[n.ID] = true
	}
	for _, e := range m.Edges {
		if !ids[e.From] || !ids[e.To] {
			t.Errorf("edge %s has an end that isn't in the map", e.ID)
		}
	}
	return m
}

func mapNode(m *CallMap, id string) *CallMapNode {
	for _, n := range m.Nodes {
		if n.ID == id {
			return n
		}
	}
	return nil
}

func mapEdge(t *testing.T, m *CallMap, from, to string) *CallMapEdge {
	t.Helper()
	for _, e := range m.Edges {
		if e.From == from && e.To == to {
			return e
		}
	}
	var all []string
	for _, e := range m.Edges {
		all = append(all, e.ID+" "+strings.Join(e.Labels, "|"))
	}
	t.Fatalf("no way from %s to %s in:\n%s", from, to, strings.Join(all, "\n"))
	return nil
}

func wantLabels(t *testing.T, e *CallMapEdge, want string) {
	t.Helper()
	if got := strings.Join(e.Labels, "|"); got != want {
		t.Errorf("%s: labels %q, want %q", e.ID, got, want)
	}
}

// A number through hours and a day/night switch to a menu, a group and
// voicemail, each branch marked with whether calls take it now.
func TestCallMapFollowsANumber(t *testing.T) {
	db := callMapDB(t)
	mustCreate(t, db, &Destination{TenantID: 1, DestinationNumber: "+15550001", DestinationType: DestTimeCondition, DestinationTarget: "1", Enabled: true})
	tc := &TimeCondition{TenantID: 1, Name: "Hours", Extension: "7000", Timezone: "UTC", Enabled: true,
		Rules:         TimeRules{{Weekdays: []int{1, 2, 3, 4, 5}, StartTime: "09:00", EndTime: "17:00"}},
		MatchDestType: DestCallFlow, MatchDestValue: "7100", NoMatchDestType: DestVoicemail, NoMatchDestValue: "1001"}
	mustCreate(t, db, tc)
	mustCreate(t, db, &CallFlow{TenantID: 1, Name: "Office", Extension: "7100", Enabled: true, CurrentState: 1, Destinations: CallFlowDestinations{
		{Label: "Day", DestType: DestIVR, DestValue: "5000"}, {Label: "Night", DestType: DestRingGroup, DestValue: "6000"}}})
	mustCreate(t, db, &RingGroupDestination{RingGroupID: 1, TenantID: 1, DestinationType: "extension", Destination: "1001"})
	db.Model(&RingGroup{}).Where("id = 1").Updates(map[string]interface{}{"timeout_destination_type": DestQueue, "timeout_destination": "1"})

	m := buildMap(t, db, time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)) // a Wednesday
	mapEdge(t, m, "number:1", "time_condition:1")
	if e := mapEdge(t, m, "time_condition:1", "call_flow:1"); e.Live == nil || !*e.Live {
		t.Error("within hours: the matched branch should be live")
	}
	if e := mapEdge(t, m, "time_condition:1", "voicemail:1001"); e.Live == nil || *e.Live {
		t.Error("within hours: the other branch should not be live")
	}
	if e := mapEdge(t, m, "call_flow:1", "ivr:1"); e.Live == nil || *e.Live {
		t.Error("the day state isn't the current one")
	}
	if e := mapEdge(t, m, "call_flow:1", "ring_group:1"); e.Live == nil || !*e.Live {
		t.Error("the night state is the current one")
	}
	wantLabels(t, mapEdge(t, m, "ring_group:1", "queue:1"), "No answer")
	if n := mapNode(m, "ring_group:1"); len(n.Members) != 1 || n.Members[0].Label != "1001 Alice" {
		t.Errorf("group members: %+v", n.Members)
	}
	if d := mapNode(m, "time_condition:1").Details; len(d) == 0 || d[0] != "Mon–Fri 09:00–17:00" {
		t.Errorf("schedule: %v", d)
	}
	if len(m.Unreached) != 0 {
		t.Errorf("everything is reached, got unreached %v", m.Unreached)
	}

	m = buildMap(t, db, time.Date(2026, 12, 23, 20, 0, 0, 0, time.UTC))
	if e := mapEdge(t, m, "time_condition:1", "voicemail:1001"); !*e.Live {
		t.Error("after hours: voicemail should be live")
	}
}

func TestCallMapMenu(t *testing.T) {
	db := callMapDB(t)
	flow := IVRFlowData{
		Nodes: []IVRFlowNode{
			{ID: "s", Type: IVRNodeStart},
			{ID: "g", Type: IVRNodeGather, Config: map[string]interface{}{"directDial": true, "options": []interface{}{
				map[string]interface{}{"digits": "1", "label": "Sales", "destType": DestRingGroup, "destTarget": "6000"},
				map[string]interface{}{"digits": "2", "label": "More"},
				map[string]interface{}{"digits": "9", "label": "Repeat"},
			}}},
			{ID: "g2", Type: IVRNodeGather, Config: map[string]interface{}{"options": []interface{}{
				map[string]interface{}{"digits": "1", "destType": DestQueue, "destTarget": "8000"}}}},
			{ID: "r", Type: IVRNodeSetVariable},
			{ID: "vm", Type: IVRNodeVoicemail, Config: map[string]interface{}{"mailboxId": "1001"}},
		},
		Connections: []IVRFlowConnection{
			{SourceID: "s", SourceOutput: "next", TargetID: "g"},
			{SourceID: "g", SourceOutput: "opt_2", TargetID: "g2"},
			{SourceID: "g", SourceOutput: "opt_9", TargetID: "r"},
			{SourceID: "r", SourceOutput: "next", TargetID: "g"},
			{SourceID: "g", SourceOutput: "timeout", TargetID: "vm"},
			{SourceID: "g2", SourceOutput: "timeout", TargetID: "vm"},
			// Still connected to a step that was deleted, so its other
			// port isn't used either.
			{SourceID: "g2", SourceOutput: "invalid", TargetID: "gone"},
			{SourceID: "g2", SourceOutput: "next", TargetID: "vm"},
		},
	}
	db.Model(&IVRMenu{}).Where("id = 1").Update("flow_data", flow)
	mustCreate(t, db, &Destination{TenantID: 1, DestinationNumber: "+15550001", DestinationType: DestIVR, DestinationTarget: "5000", Enabled: true})

	m := buildMap(t, db, time.Now())
	wantLabels(t, mapEdge(t, m, "ivr:1", "ring_group:1"), "Key 1 Sales")
	wantLabels(t, mapEdge(t, m, "ivr:1", "queue:1"), "Key 2 More › Key 1")
	wantLabels(t, mapEdge(t, m, "ivr:1", "voicemail:1001"), "Key 2 More › No key pressed|No key pressed")
	wantLabels(t, mapEdge(t, m, "ivr:1", "dialed@ivr:1"), "Dials an extension")
	// Ports that aren't connected end the call, as the engine does.
	wantLabels(t, mapEdge(t, m, "ivr:1", "hangup@ivr:1"), "Key 2 More › Invalid key|Invalid key")
}

// Items share numbers in practice; the first in dialplan order gets the call.
func TestCallMapShowsWhoReallyAnswers(t *testing.T) {
	db := callMapDB(t)
	mustCreate(t, db, &IVRMenu{TenantID: 1, Name: "Clash", Extension: "8000", Enabled: true})
	mustCreate(t, db, &Destination{TenantID: 1, DestinationNumber: "+15550001", DestinationType: DestIVR, DestinationTarget: "2", Enabled: true})
	m := buildMap(t, db, time.Now())
	mapEdge(t, m, "number:1", "queue:1")
	if p := strings.Join(mapNode(m, "number:1").Problems, " "); !strings.Contains(p, "Clash") || !strings.Contains(p, `queue "Support"`) {
		t.Errorf("the clash should be reported, got %q", p)
	}
	if n := mapNode(m, "ivr:2"); n == nil || len(n.Problems) == 0 || !strings.Contains(n.Problems[0], "answers first") {
		t.Errorf("the menu that never gets calls should say so: %+v", n)
	}
}

func TestCallMapBrokenTargets(t *testing.T) {
	db := callMapDB(t)
	mustCreate(t, db, &Destination{TenantID: 1, DestinationNumber: "1", DestinationType: DestQueue, DestinationTarget: "8001", Enabled: true}) // tenant 2's
	mustCreate(t, db, &Destination{TenantID: 1, DestinationNumber: "2", DestinationType: DestRingGroup, DestinationTarget: "6000", Enabled: true})
	mustCreate(t, db, &Destination{TenantID: 1, DestinationNumber: "3", DestinationType: "inbound", DestinationTarget: "5000", Enabled: true}) // older type
	mustCreate(t, db, &Destination{TenantID: 1, DestinationNumber: "4", DestinationType: DestExternal, DestinationTarget: "+15551234567", Enabled: true})
	mustCreate(t, db, &Destination{TenantID: 1, DestinationNumber: "5", Enabled: true})
	mustCreate(t, db, &Destination{TenantID: 2, DestinationNumber: "6", DestinationType: DestQueue, DestinationTarget: "8001", Enabled: true})
	db.Model(&RingGroup{}).Where("id = 1").Update("enabled", false)

	m := buildMap(t, db, time.Now())
	if len(m.Entries) != 5 {
		t.Errorf("entries %v: want this tenant's five numbers", m.Entries)
	}
	for _, id := range []string{"number:1", "number:2", "number:5"} {
		if n := mapNode(m, id); len(n.Problems) != 1 {
			t.Errorf("%s: want one problem, got %v", id, n.Problems)
		}
	}
	mapEdge(t, m, "number:3", "ivr:1")
	mapEdge(t, m, "number:4", "external:+15551234567")
	if len(m.Unreached) == 0 || mapNode(m, "queue:1") == nil {
		t.Errorf("the queue no number leads to should be listed, got %v", m.Unreached)
	}
}

func TestCallMapExtension(t *testing.T) {
	db := callMapDB(t)
	// Two extensions forwarding to each other must not loop.
	mustCreate(t, db, &Extension{TenantID: 1, Extension: "1002", Enabled: true, ForwardAllEnabled: true, ForwardAllDestination: "1003"})
	mustCreate(t, db, &Extension{TenantID: 1, Extension: "1003", Enabled: true, ForwardAllEnabled: true, ForwardAllDestination: "1002"})
	db.Model(&Extension{}).Where("extension = '1001'").Updates(map[string]interface{}{
		"forward_busy_enabled": true, "forward_busy_destination": "6000", "voicemail_enabled": true})
	mustCreate(t, db, &VoicemailBox{TenantID: 1, Extension: "1002", Enabled: true})
	mustCreate(t, db, &CallHandlingRule{TenantID: 1, ExtensionID: ptrUint(1), Name: "Boss", Enabled: true, ActionType: RuleActionReject,
		Events: CallHandlingEvents{AnyCall: true}, Conditions: CallHandlingConditions{{Type: "caller_id", Op: "equals", Value: "5551"}}})
	mustCreate(t, db, &Destination{TenantID: 1, DestinationNumber: "1", DestinationType: DestExtension, DestinationTarget: "1001", Enabled: true})
	mustCreate(t, db, &Destination{TenantID: 1, DestinationNumber: "2", DestinationType: DestExtension, DestinationTarget: "1002", Enabled: true})

	m := buildMap(t, db, time.Now())
	wantLabels(t, mapEdge(t, m, "extension:1", "ring_group:1"), "Busy")
	wantLabels(t, mapEdge(t, m, "extension:1", "voicemail:1001"), "No answer|Busy forward, not answered|Phone offline")
	if e := mapEdge(t, m, "extension:1", "hangup@extension:1"); !e.Personal {
		t.Error("an extension's own handling should be marked personal")
	}
	if p := mapNode(m, "extension:2").Problems; len(p) != 1 {
		t.Errorf("a forwarding loop should be one problem, got %v", p)
	}
}

func ptrUint(v uint) *uint { return &v }

// Items that send calls to each other are drawn once each.
func TestCallMapLoop(t *testing.T) {
	db := callMapDB(t)
	mustCreate(t, db, &RingGroupDestination{RingGroupID: 1, TenantID: 1, Destination: "1001"})
	db.Model(&RingGroup{}).Where("id = 1").Updates(map[string]interface{}{"timeout_destination_type": DestQueue, "timeout_destination": "8000"})
	db.Model(&Queue{}).Where("id = 1").Updates(map[string]interface{}{"exit_action": DestRingGroup, "exit_destination": "6000", "max_wait_time": 60})
	mustCreate(t, db, &Destination{TenantID: 1, DestinationNumber: "1", DestinationType: DestQueue, DestinationTarget: "8000", Enabled: true})
	m := buildMap(t, db, time.Now())
	mapEdge(t, m, "ring_group:1", "queue:1")
	wantLabels(t, mapEdge(t, m, "queue:1", "ring_group:1"), "Waited 60 s|No agents for 90 s")
}

// A tenant's forwarding default is drawn for an extension without its own,
// with voicemail after it.
func TestCallMapDefaultForward(t *testing.T) {
	db := callMapDB(t)
	if err := db.AutoMigrate(&SettingValue{}); err != nil {
		t.Fatal(err)
	}
	mustCreate(t, db, &SettingValue{Scope: SettingScopeTenant, ScopeID: 1, Module: SettingsCallHandling, Key: SetCHForwardBusy, Value: `"6000"`})
	db.Model(&Extension{}).Where("extension = '1001'").Update("voicemail_enabled", true)
	mustCreate(t, db, &Destination{TenantID: 1, DestinationNumber: "1", DestinationType: DestExtension, DestinationTarget: "1001", Enabled: true})
	m := buildMap(t, db, time.Now())
	wantLabels(t, mapEdge(t, m, "extension:1", "ring_group:1"), "Busy, tenant default")
	wantLabels(t, mapEdge(t, m, "extension:1", "voicemail:1001"), "No answer|Busy, tenant default forward, not answered|Phone offline")
}

// Calls from outside only use stored routes written as XML, so the others
// aren't a way in.
func TestCallMapInboundRoutes(t *testing.T) {
	db := callMapDB(t)
	one := uint(1)
	rows := Dialplan{TenantID: &one, DialplanName: "Rows", DialplanContext: "public", Enabled: true}
	xml := Dialplan{TenantID: &one, DialplanName: "XML", DialplanContext: "public", Enabled: true, DialplanXML: `<extension name="x"/>`}
	for _, d := range []*Dialplan{&rows, &xml} {
		if err := db.Create(d).Error; err != nil {
			t.Fatal(err)
		}
	}
	m := buildMap(t, db, time.Now())
	if len(m.Entries) != 1 || mapNode(m, m.Entries[0]).Label != "XML" {
		t.Errorf("entries: %v", m.Entries)
	}
}
