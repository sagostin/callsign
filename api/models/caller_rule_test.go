package models

import (
	"strings"
	"testing"
	"time"
)

func TestCleanCallerRules(t *testing.T) {
	db := destinationsDB(t)
	to := func(r CallerRule) CallerRule {
		if r.DestinationType == "" {
			r.DestinationType, r.DestinationTarget = DestQueue, "8000"
		}
		if r.Name == "" {
			r.Name = "VIP"
		}
		return r
	}
	rules := []CallerRule{to(CallerRule{Name: " Big customer ", Callers: []string{"(512) 555-0188", "+15125550188", " +1303* ", "Anonymous", ""}, AlertInfo: "vip"})}
	if err := CleanCallerRules(db, 1, rules); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(rules[0].Callers, " "); got != "+15125550188 +1303* anonymous" || rules[0].Name != "Big customer" {
		t.Errorf("%q %+v", got, rules[0])
	}
	for name, c := range map[string]struct {
		r    CallerRule
		want string
	}{
		"no callers":       {CallerRule{Callers: []string{" "}}, "add the callers"},
		"not a number":     {CallerRule{Callers: []string{"bob"}}, "isn't a phone number"},
		"unclear prefix":   {CallerRule{Callers: []string{"512*"}}, "country code"},
		"no destination":   {CallerRule{Callers: []string{"+15125550188"}, DestinationType: "nope"}, "where its calls go"},
		"raw action":       {CallerRule{Callers: []string{"+15125550188"}, DestinationType: DestCustom, DestinationTarget: "x"}, "where its calls go"},
		"another tenant's": {CallerRule{Callers: []string{"+15125550188"}, DestinationType: DestQueue, DestinationTarget: "8001"}, "doesn't exist"},
		"ring tone":        {CallerRule{Callers: []string{"+15125550188"}, AlertInfo: "auto-answer"}, "can't contain"},
		"long name":        {CallerRule{Name: strings.Repeat("x", 61), Callers: []string{"+15125550188"}}, "a name"},
	} {
		if err := CleanCallerRules(db, 1, []CallerRule{to(c.r)}); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestCallerRuleIsKnownElsewhere(t *testing.T) {
	db := callMapDB(t)
	mustCreate(t, db, &Destination{TenantID: 1, DestinationNumber: "+15550001", DestinationType: DestRingGroup, DestinationTarget: "6000", Enabled: true,
		CallerRules: []CallerRule{{Name: "VIP", Callers: []string{"+1512*"}, DestinationType: DestQueue, DestinationTarget: "8000"}}})
	if u := DestinationUsage(db, 1, DestQueue, "8000"); len(u) != 1 || u[0].Field != "caller rule VIP" {
		t.Errorf("usage: %+v", u)
	}
	m := buildMap(t, db, time.Now())
	wantLabels(t, mapEdge(t, m, "number:1", "queue:1"), "VIP")
	wantLabels(t, mapEdge(t, m, "number:1", "ring_group:1"), "Other callers")
	if d := mapNode(m, "number:1").Details; len(d) == 0 || d[0] != "VIP: numbers starting +1512" {
		t.Errorf("details: %v", d)
	}
}
