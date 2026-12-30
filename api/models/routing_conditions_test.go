package models

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
)

func conditionsDB(t *testing.T, routes ...DefaultOutboundRoute) (*gorm.DB, Tenant) {
	t.Helper()
	db, tenant := routingDB(t, "US", routes...)
	if err := db.AutoMigrate(&AccountCode{}, &AccountCodeCheck{}, &Connector{}, &RoutingGrant{}, &FeatureCode{}, &Extension{}, &RingGroup{}, &IVRMenu{}, &Queue{}, &TimeCondition{}, &HolidayList{},
		&CallFlow{}, &Conference{}, &Bridge{}, &Destination{}, &ClassOfService{}, &ExtensionProfile{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&RoutingGrant{TenantID: 1, Kind: GrantTrunk, TargetID: 2})
	return db, tenant
}

func TestRuleTagsAndHours(t *testing.T) {
	one := uint(1)
	own := func(r DefaultOutboundRoute) DefaultOutboundRoute { r.TenantID, r.GatewayID = &one, 2; return r }
	db, tenant := conditionsDB(t,
		DefaultOutboundRoute{Name: "world", DigitPrefix: "+", DigitMin: 7, DigitMax: 15},
		DefaultOutboundRoute{Name: "sos", DigitPrefix: "911", DigitMin: 3, DigitMax: 3, TollAllow: TollEmergency},
		DefaultOutboundRoute{Name: "nine", MatchOn: MatchDialled, DigitPrefix: "9", DigitMin: 2, DigitMax: 20, StripDigits: 1},
		own(DefaultOutboundRoute{Name: "sales", DigitPrefix: "+1", DigitMin: 11, DigitMax: 11, Tags: []string{"sales", "owner"}}),
		own(DefaultOutboundRoute{Name: "uk", DigitPrefix: "+44", DigitMin: 7, DigitMax: 15, Tags: []string{"export"}, OthersRefused: true}),
		own(DefaultOutboundRoute{Name: "all nines", MatchOn: MatchDialled, DigitPrefix: "9", DigitMin: 2, DigitMax: 6, Tags: []string{"export"}, OthersRefused: true}),
		own(DefaultOutboundRoute{Name: "night", DigitPrefix: "+33", DigitMin: 7, DigitMax: 15, Action: RouteRefuse, TimeConditionID: &one, OutsideHours: true}),
		own(DefaultOutboundRoute{Name: "day", DigitPrefix: "+49", DigitMin: 7, DigitMax: 15, TimeConditionID: &one}))
	db.Create(&HolidayList{TenantID: 1, Name: "H", Enabled: true, Dates: []byte(`[{"date":"2026-12-25","name":"Christmas"}]`)})
	db.Create(&TimeCondition{TenantID: 1, Name: "Office", Timezone: "UTC", Enabled: true, HolidayListID: &one,
		Rules: TimeRules{{Weekdays: []int{1, 2, 3, 4, 5}, StartTime: "09:00", EndTime: "17:00"}}})

	noon := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC) // a Tuesday
	for _, c := range []struct {
		name, number string
		tags         []string
		at           time.Time
		route        string
		err          error
	}{
		{"tagged", "4155550100", []string{"x", "owner"}, noon, "sales", nil},
		{"others try the next rule", "4155550100", []string{"sale"}, noon, "world", nil},
		{"nobody responsible", "4155550100", nil, noon, "world", nil},
		{"tagged, others refused", "+442071234567", []string{"export"}, noon, "uk", nil},
		{"refused", "+442071234567", []string{"sales"}, noon, "", ErrRuleTags},
		{"refused, nobody responsible", "+442071234567", nil, noon, "", ErrRuleTags},
		{"a rule for others doesn't stop 9911", "9911", nil, noon, "sos", nil},
		{"open", "+33142685300", nil, noon, "world", nil},
		{"closed", "+33142685300", nil, noon.Add(8 * time.Hour), "", ErrRuleRefuses},
		{"holiday", "+33142685300", nil, noon.AddDate(0, 0, -4), "", ErrRuleRefuses},
		{"in hours", "+493012345678", nil, noon, "day", nil},
		{"after hours", "+493012345678", nil, noon.Add(8 * time.Hour), "world", nil},
	} {
		p, err := PickRoute(db, tenant.ID, RouteCall{Number: c.number, Tags: c.tags, At: c.at})
		if !errors.Is(err, c.err) || (c.err == nil && err != nil) || p.Route.Name != c.route {
			t.Errorf("%s: route %q err %v", c.name, p.Route.Name, err)
		}
	}

	// The dialplan caches rules as JSON; the hours still hold.
	rules, _ := RoutingRules(db, tenant.ID)
	raw, _ := json.Marshal(rules)
	var cached []RoutingRule
	if err := json.Unmarshal(raw, &cached); err != nil {
		t.Fatal(err)
	}
	if _, err := PickRule(db, 1, TenantCountry(db, 1), cached, RouteCall{Number: "+33142685300", At: noon.Add(8 * time.Hour)}); !errors.Is(err, ErrRuleRefuses) {
		t.Errorf("cached: %v", err)
	}

	r, _ := TryRoute(db, tenant.ID, RouteCall{Number: "+493012345678", At: noon.Add(8 * time.Hour)})
	if r.Rule != "world" || !strings.Contains(r.Steps[4].Result, "only during Office") {
		t.Errorf("try after hours: %+v", r)
	}
	if r, _ = TryRoute(db, tenant.ID, RouteCall{Number: "+442071234567"}); r.Outcome != TrialRefused || r.Rule != "uk" || !strings.Contains(r.Reason, "export") {
		t.Errorf("try untagged: %+v", r)
	}

	// Without its hours a rule is passed over, and says so.
	db.Where("1 = 1").Delete(&TimeCondition{})
	if p, err := PickRoute(db, tenant.ID, RouteCall{Number: "+493012345678", At: noon}); err != nil || p.Route.Name != "world" {
		t.Errorf("hours gone: %q %v", p.Route.Name, err)
	}
	all, _ := AllRoutingRules(db, tenant.ID)
	if all[4].Problem == "" {
		t.Error("no problem shown")
	}
}

func TestRuleInsideAndCallerID(t *testing.T) {
	one := uint(1)
	own := func(r DefaultOutboundRoute) DefaultOutboundRoute { r.TenantID, r.GatewayID = &one, 2; return r }
	db, tenant := conditionsDB(t,
		DefaultOutboundRoute{Name: "world", DigitPrefix: "+", DigitMin: 7, DigitMax: 15},
		DefaultOutboundRoute{Name: "sos", DigitPrefix: "911", DigitMin: 3, DigitMax: 3, TollAllow: TollEmergency},
		DefaultOutboundRoute{Name: "nine", MatchOn: MatchDialled, DigitPrefix: "9", DigitMin: 2, DigitMax: 20, StripDigits: 1},
		own(DefaultOutboundRoute{Name: "own number", DigitPrefix: "+14155550100", DigitMin: 11, DigitMax: 11, Action: RouteInside, DestType: DestRingGroup, DestTarget: "6000"}),
		own(DefaultOutboundRoute{Name: "99", MatchOn: MatchDialled, DigitPrefix: "99", DigitMin: 2, DigitMax: 4, Action: RouteInside, DestType: DestRingGroup, DestTarget: "6000"}),
		own(DefaultOutboundRoute{Name: "gone", MatchOn: MatchDialled, DigitPrefix: "8", DigitMin: 2, DigitMax: 4, Action: RouteInside, DestType: DestQueue, DestTarget: "1"}),
		own(DefaultOutboundRoute{Name: "main", DigitPrefix: "+1212", DigitMin: 11, DigitMax: 11, CallerIDNumber: "+14155550111", CallerIDName: "Main"}))
	db.Create(&RingGroup{TenantID: 1, Name: "Desk", Extension: "6000", Enabled: true})
	db.Create(&Destination{TenantID: 1, DestinationNumber: "+14155550111", Enabled: true})

	p, err := PickRoute(db, tenant.ID, RouteCall{Number: "4155550100", Inside: true})
	if err != nil || p.Inside == nil || p.Inside.App != "transfer" || p.Inside.Data != "6000 XML a.test" || len(p.Gateways) != 0 {
		t.Errorf("inside: %+v %v", p, err)
	}
	// A fax or a broadcast can't ring a group: it goes out as before.
	if p, err = PickRoute(db, tenant.ID, RouteCall{Number: "4155550100"}); err != nil || p.Route.Name != "world" || p.Inside != nil {
		t.Errorf("not inside: %+v %v", p, err)
	}
	if p, err = PickRoute(db, tenant.ID, RouteCall{Number: "9911", Inside: true}); err != nil || p.Sent != "911" {
		t.Errorf("9911: %+v %v", p, err)
	}
	if _, err = PickRoute(db, tenant.ID, RouteCall{Number: "85", Inside: true}); !errors.Is(err, ErrNoRoute) {
		t.Errorf("gone: %v", err)
	}
	if r, _ := TryRoute(db, tenant.ID, RouteCall{Number: "4155550100"}); r.Outcome != TrialInside || r.Rule != "own number" || !strings.Contains(r.Reason, "Desk") {
		t.Errorf("try: %+v", r)
	}

	if p, _ = PickRoute(db, tenant.ID, RouteCall{Number: "2125550100"}); p.CallerID != (CallerID{Name: "Main", Number: "+14155550111"}) {
		t.Errorf("caller ID: %+v", p.CallerID)
	}
	db.Where("1 = 1").Delete(&Destination{})
	if p, _ = PickRoute(db, tenant.ID, RouteCall{Number: "2125550100"}); p.Route.Name != "main" || p.CallerID.Number != "" {
		t.Errorf("a number no longer theirs: %+v", p.CallerID)
	}
}

func TestMaySendInside(t *testing.T) {
	for _, c := range []struct {
		channel, person, count string
		want                   bool
	}{
		{"sofia/internal/1001@a.test", "", "", true},
		{"loopback/4155550100-a", "", "", false}, // a ring group's outside member
		{"loopback/4155550100-a", "true", "", true},
		{"sofia/internal/1001@a.test", "", "2", true},
		{"sofia/internal/1001@a.test", "", InsideCount("2"), false},
	} {
		if got := MaySendInside(c.channel, c.person, c.count); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
}

func TestTagsFromClassOfService(t *testing.T) {
	db, _ := conditionsDB(t)
	cos := ClassOfService{TenantID: 1, Key: "x", Name: "X", TollAllow: "local", Tags: []string{"export", "sales"}}
	db.Create(&cos)
	db.Create(&Extension{TenantID: 1, Extension: "1001", Tags: []string{"sales"}})
	p := EffectivePermissionsOf(db, &Extension{TenantID: 1, Tags: []string{"sales"}, ClassOfServiceID: &cos.ID})
	if JoinTags(p.Tags) != "sales,export" || p.TollAllow != "local" {
		t.Errorf("%+v", p)
	}
	if tags, err := TenantTags(db, 1); err != nil || JoinTags(tags) != "export,sales" {
		t.Errorf("%v %v", tags, err)
	}
}
