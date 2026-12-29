package models

import (
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func emergencyDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=private"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&Tenant{}, &TenantProfile{}, &DefaultOutboundRoute{}, &Gateway{}, &RoutingGrant{}, &EmergencyRoute{}, &EmergencyCall{},
		&Location{}, &SystemNumber{}, &CallBlock{}, &FeatureCode{}, &Extension{}, &RingGroup{}, &IVRMenu{}, &Queue{}, &TimeCondition{},
		&CallFlow{}, &Conference{}, &Bridge{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&Tenant{Name: "US", Domain: "us.test", Enabled: true})
	db.Create(&Tenant{Name: "UK", Domain: "uk.test", Enabled: true, Settings: `{"country":"GB"}`})
	for _, n := range []string{"wide", "spare", "uk", "own", "site", "carrier"} { // ids 1 to 6
		db.Create(&Gateway{GatewayName: n, Proxy: n + ".test", Enabled: true})
	}
	db.Create(&Location{TenantID: 1, Name: "Office", IsDefault: true}) // 1
	db.Create(&Location{TenantID: 1, Name: "Warehouse"})               // 2
	return db
}

func addEmergencyRoute(t *testing.T, db *gorm.DB, r EmergencyRoute) {
	t.Helper()
	r.SetScope()
	if err := db.Create(&r).Error; err != nil {
		t.Fatal(err)
	}
}

func uid(n uint) *uint { return &n }

func wantTrunks(t *testing.T, db *gorm.DB, tenant uint, call RouteCall, route, trunks string) {
	t.Helper()
	pick, err := PickRoute(db, tenant, call)
	var got []string
	for _, g := range pick.Gateways {
		got = append(got, g.GatewayName)
	}
	if err != nil {
		got = []string{err.Error()}
	}
	if strings.Join(got, " ") != trunks || pick.Route.Name != route {
		t.Errorf("tenant %d, %s from %d: %q by %q, want %q by %q", tenant, call.Number, call.Location, got, pick.Route.Name, trunks, route)
	}
	if want := strings.TrimPrefix(call.Number, "99"); err == nil && (!pick.Emergency || (pick.Sent != call.Number && pick.Sent != "9"+want)) {
		t.Errorf("%s: sent %q, emergency %v", call.Number, pick.Sent, pick.Emergency)
	}
}

func TestEmergencyRouteClosestFirst(t *testing.T) {
	db := emergencyDB(t)
	db.Create(&DefaultOutboundRoute{Name: "Carrier 911", DigitPrefix: "911", DigitMin: 3, DigitMax: 3, GatewayID: 6, TollAllow: TollEmergency, Enabled: true})
	db.Create(&DefaultOutboundRoute{Name: "Outside line", MatchOn: MatchDialled, DigitPrefix: "9", DigitMin: 4, DigitMax: 12, StripDigits: 1, GatewayID: 6, Enabled: true})

	// Without any, the carrier routes, as before.
	wantTrunks(t, db, 1, RouteCall{Number: "911"}, "Carrier 911", "carrier")

	addEmergencyRoute(t, db, EmergencyRoute{GatewayIDs: []uint{1, 2}})
	addEmergencyRoute(t, db, EmergencyRoute{Country: "GB", GatewayIDs: []uint{3}})
	wantTrunks(t, db, 1, RouteCall{Number: "911"}, "Emergency", "wide spare carrier")
	wantTrunks(t, db, 1, RouteCall{Number: "933"}, "Emergency", "wide spare")
	wantTrunks(t, db, 1, RouteCall{Number: "9911"}, "Emergency", "wide spare carrier")
	wantTrunks(t, db, 2, RouteCall{Number: "999"}, "Emergency (GB)", "uk wide spare")

	addEmergencyRoute(t, db, EmergencyRoute{TenantID: uid(1), GatewayIDs: []uint{4, 1}})
	addEmergencyRoute(t, db, EmergencyRoute{TenantID: uid(1), LocationID: uid(2), GatewayIDs: []uint{5}})
	wantTrunks(t, db, 1, RouteCall{Number: "911", TollAllow: TollNone}, "Emergency (tenant)", "own wide spare carrier")
	wantTrunks(t, db, 1, RouteCall{Number: "911", Location: 1}, "Emergency (tenant)", "own wide spare carrier")
	wantTrunks(t, db, 1, RouteCall{Number: "911", Location: 2}, "Emergency (location)", "site own wide spare carrier")
	wantTrunks(t, db, 2, RouteCall{Number: "112", Location: 2}, "Emergency (GB)", "uk wide spare")

	// Callers with no location are at the default one.
	db.Model(&Location{}).Where("id = 1").Update("is_default", false)
	db.Model(&Location{}).Where("id = 2").Update("is_default", true)
	wantTrunks(t, db, 1, RouteCall{Number: "911"}, "Emergency (location)", "site own wide spare carrier")
	wantTrunks(t, db, 1, RouteCall{Number: "911", Location: 1}, "Emergency (tenant)", "own wide spare carrier")

	// Trunks that are off are passed over, and so is a route left without any.
	db.Model(&Gateway{}).Where("id IN ?", []uint{5, 4}).Update("enabled", false)
	wantTrunks(t, db, 1, RouteCall{Number: "911", Location: 2}, "Emergency (tenant)", "wide spare carrier")

	// Ordinary calls never use them.
	if _, err := PickRoute(db, 1, RouteCall{Number: "+14155550100"}); err != ErrNoRoute {
		t.Errorf("ordinary call: %v", err)
	}
}

// 110 is an extension in the US and the police in Germany.
func TestEmergencyRouteLeavesOwnNumbers(t *testing.T) {
	db := emergencyDB(t)
	addEmergencyRoute(t, db, EmergencyRoute{GatewayIDs: []uint{1}})
	db.Create(&Extension{TenantID: 1, Extension: "110", Password: "x", Enabled: true})
	db.Create(&Extension{TenantID: 1, Extension: "911", Password: "x", Enabled: true})
	for n, inside := range map[string]bool{"110": true, "911": false, "112": false, "933": false} {
		_, err := PickRoute(db, 1, RouteCall{Number: n})
		if (err == ErrNoRoute) != inside {
			t.Errorf("%s: %v", n, err)
		}
		trial, _ := TryRoute(db, 1, RouteCall{Number: n})
		if (trial.Outcome == TrialInside) != inside || trial.Emergency == inside {
			t.Errorf("try %s: %+v", n, trial)
		}
	}
	db.Model(&Tenant{}).Where("id = 1").Update("settings", `{"country":"DE"}`)
	if _, err := PickRoute(db, 1, RouteCall{Number: "110"}); err != nil {
		t.Errorf("110 in Germany: %v", err)
	}
}

func TestEmergencyTrialSteps(t *testing.T) {
	db := emergencyDB(t)
	addEmergencyRoute(t, db, EmergencyRoute{GatewayIDs: []uint{1}})
	addEmergencyRoute(t, db, EmergencyRoute{TenantID: uid(1), LocationID: uid(2), GatewayIDs: []uint{5}})
	trial, err := TryRoute(db, 1, RouteCall{Number: "911"})
	if err != nil || trial.Outcome != TrialSent || trial.Rule != "Emergency" || !trial.Global || len(trial.Trunks) != 0 ||
		len(trial.Steps) != 2 || trial.Steps[0].Result != "passed over: for another location" {
		t.Errorf("911: %+v, %v", trial, err)
	}
	if trial, _ = TryRoute(db, 1, RouteCall{Number: "4155550100"}); len(trial.Steps) != 0 {
		t.Errorf("an ordinary call lists emergency routes: %+v", trial.Steps)
	}
}

func TestEmergencyPlacesAndGaps(t *testing.T) {
	db := emergencyDB(t)
	places, err := EmergencyPlaces(db, 1)
	if err != nil || len(places) != 2 {
		t.Fatal(places, err)
	}
	if gaps := EmergencyGaps(places); !slices.Equal(gaps, []string{"911 from Office", "911 from Warehouse"}) {
		t.Error(gaps)
	}
	addEmergencyRoute(t, db, EmergencyRoute{TenantID: uid(1), LocationID: uid(2), GatewayIDs: []uint{5}})
	places, _ = EmergencyPlaces(db, 1)
	if gaps := EmergencyGaps(places); !slices.Equal(gaps, []string{"911 from Office"}) {
		t.Error(gaps)
	}
	if places, _ = EmergencyPlaces(db, 2); !slices.Equal(EmergencyGaps(places), []string{"999", "112"}) {
		t.Error(places)
	}
	for _, c := range Countries {
		for _, n := range c.EmergencyNumbersDialled() {
			if !IsEmergencyNumber(n) {
				t.Errorf("%s: %s isn't treated as an emergency number", c.Code, n)
			}
		}
	}
}

func TestTrunkInEmergencyRoute(t *testing.T) {
	db := emergencyDB(t)
	addEmergencyRoute(t, db, EmergencyRoute{GatewayIDs: []uint{1, 2}})
	addEmergencyRoute(t, db, EmergencyRoute{TenantID: uid(1), GatewayIDs: []uint{4}})
	for id, want := range map[uint][2]bool{2: {true, true}, 4: {true, false}, 5: {false, false}} {
		if used, shared := TrunkInEmergencyRoute(db, id); used != want[0] || shared != want[1] {
			t.Errorf("%d: %v %v", id, used, shared)
		}
	}
	if !TrunkInGlobalRule(db, 2) || TrunkInGlobalRule(db, 4) {
		t.Error("TrunkInGlobalRule")
	}
}

func TestRecentEmergency(t *testing.T) {
	db := emergencyDB(t)
	now := time.Now()
	db.Create(&EmergencyCall{TenantID: 1, CallID: "a", StartedAt: now.Add(-50 * time.Minute)})
	if !RecentEmergency(db, 1, now) || RecentEmergency(db, 2, now) || RecentEmergency(db, 1, now.Add(11*time.Minute)) {
		t.Error("an hour, for that tenant only")
	}
}
