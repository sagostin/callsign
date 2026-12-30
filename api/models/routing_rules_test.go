package models

import (
	"errors"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func routingDB(t *testing.T, country string, routes ...DefaultOutboundRoute) (*gorm.DB, Tenant) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=private"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&Tenant{}, &DefaultOutboundRoute{}, &Gateway{}, &RoutingGrant{}, &CallBlock{}); err != nil {
		t.Fatal(err)
	}
	tenant := Tenant{Name: "A", Domain: "a.test", Enabled: true, Settings: `{"country":"` + country + `"}`}
	db.Create(&tenant)
	for _, g := range []Gateway{{GatewayName: "one", Enabled: true}, {GatewayName: "two", Enabled: true}, {GatewayName: "off"}} {
		db.Create(&g)
	}
	for i := range routes {
		if routes[i].GatewayID == 0 {
			routes[i].GatewayID = 1
		}
		routes[i].Order, routes[i].Enabled = i, true
		if err := db.Create(&routes[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	return db, tenant
}

func TestRulesOnWhatWasDialled(t *testing.T) {
	branch := DefaultOutboundRoute{Name: "branch", MatchOn: MatchDialled, DigitPrefix: "7", DigitMin: 4, DigitMax: 4, StripDigits: 1}
	nine := DefaultOutboundRoute{Name: "nine", MatchOn: MatchDialled, DigitPrefix: "9", DigitMin: 2, DigitMax: 20, StripDigits: 1, PrependDigits: "55"}
	local := DefaultOutboundRoute{Name: "ten digits", MatchOn: MatchDialled, DigitPrefix: "415", DigitMin: 10, DigitMax: 10}
	world := DefaultOutboundRoute{Name: "world", DigitPrefix: "+", DigitMin: 7, DigitMax: 15}
	db, tenant := routingDB(t, "US", branch, nine, local, world)
	db.Create(&CallBlock{TenantID: tenant.ID, Number: "+12125550199", MatchType: BlockExact, Direction: BlockOutbound, Enabled: true})

	for _, c := range []struct {
		number, dialled, toll string
		route, sent           string
		err                   error
		emergency             bool
	}{
		{number: "7123", route: "branch", sent: "123"},
		{number: "71234", err: ErrNoRoute},
		// Digit for digit, or what they became: one rule each.
		{number: "4155550100", route: "ten digits", sent: "4155550100"},
		{number: "+14155550100", dialled: "4155550100", route: "ten digits", sent: "4155550100"},
		{number: "+14155550100", route: "world", sent: "+14155550100"},
		{number: "14155550100", route: "world", sent: "+14155550100"},
		// Behind a prefix, the number really called decides what's allowed.
		{number: "94165550100", route: "nine", sent: "554165550100"},
		{number: "9011442071234567", route: "nine", sent: "55011442071234567"},
		{number: "9011442071234567", toll: TollNoInternational, err: ErrNumberBarred},
		{number: "94165550100", toll: TollNoInternational, route: "nine", sent: "554165550100"},
		{number: "94165550100", toll: TollNone, err: ErrNumberBarred},
		{number: "92125550199", err: ErrNumberBlocked},
		// 9911 is a call to 911, which no rule here takes: 911 itself isn't
		// 9 and then 11.
		{number: "911", err: ErrNoRoute, emergency: true},
		{number: "9911", err: ErrNoRoute, emergency: true},
	} {
		p, err := PickRoute(db, tenant.ID, RouteCall{Number: c.number, Dialled: c.dialled, TollAllow: c.toll})
		if !errors.Is(err, c.err) || (c.err == nil && err != nil) || p.Route.Name != c.route || p.Sent != c.sent || p.Emergency != c.emergency {
			t.Errorf("%+v: route %q sent %q emergency %v err %v", c, p.Route.Name, p.Sent, p.Emergency, err)
		}
	}
}

// Rules aren't tied to any country's numbers.
func TestRulesOutsideNorthAmerica(t *testing.T) {
	db, tenant := routingDB(t, "GB",
		DefaultOutboundRoute{Name: "london", DigitPrefix: "+4420", DigitMin: 12, DigitMax: 12, StripDigits: 3, PrependDigits: "0"},
		DefaultOutboundRoute{Name: "speaking clock", MatchOn: MatchDialled, DigitPrefix: "123", DigitMin: 3, DigitMax: 3})
	for number, want := range map[string]string{"02071234567": "02071234567", "+442071234567": "02071234567", "123": "123"} {
		if p, err := PickRoute(db, tenant.ID, RouteCall{Number: number}); err != nil || p.Sent != want {
			t.Errorf("%s: sent %q, %v", number, p.Sent, err)
		}
	}
}

func TestFirstRuleDecides(t *testing.T) {
	off, gone := uint(3), uint(99)
	db, tenant := routingDB(t, "US",
		DefaultOutboundRoute{Name: "trunk off", GatewayID: off, DigitPrefix: "+1", DigitMin: 11, DigitMax: 11},
		DefaultOutboundRoute{Name: "premium", DigitPrefix: "+1900", DigitMin: 11, DigitMax: 11, TollAllow: "premium"},
		DefaultOutboundRoute{Name: "us", DigitPrefix: "+1", DigitMin: 11, DigitMax: 11, Gateway2ID: &gone},
		DefaultOutboundRoute{Name: "anything", DialString: "^(.*)$"})

	// Refused by the premium rule: it must not go out on the general one.
	p, err := PickRoute(db, tenant.ID, RouteCall{Number: "9005550100", TollAllow: TollNoInternational})
	if !errors.Is(err, ErrNumberBarred) || len(p.SkippedRoutes) != 1 || len(p.Gateways) != 0 {
		t.Errorf("premium: %v %+v", err, p.Route)
	}
	if p, err = PickRoute(db, tenant.ID, RouteCall{Number: "9005550100"}); err != nil || p.Route.Name != "premium" {
		t.Errorf("unrestricted: %v %s", err, p.Route.Name)
	}
	// A rule whose trunk is off is passed over; a missing spare is no harm.
	if p, err = PickRoute(db, tenant.ID, RouteCall{Number: "4155550100"}); err != nil || p.Route.Name != "us" || len(p.Gateways) != 1 {
		t.Errorf("trunk off: %v %s %d", err, p.Route.Name, len(p.Gateways))
	}
	// Whatever a pattern allows, only a plain number goes to the switch.
	if _, err = PickRoute(db, tenant.ID, RouteCall{Number: "12|sofia/gateway/x/${y}"}); !errors.Is(err, ErrNoRoute) {
		t.Errorf("unsafe number: %v", err)
	}
}

// The call record's class is of the number called, not the digits dialled.
func TestCalledBehindPrefix(t *testing.T) {
	db, tenant := routingDB(t, "US", DefaultOutboundRoute{Name: "nine", MatchOn: MatchDialled, DigitPrefix: "9", DigitMin: 2, DigitMax: 20, StripDigits: 1, PrependDigits: "55"},
		DefaultOutboundRoute{Name: "world", DigitPrefix: "+", DigitMin: 7, DigitMax: 15})
	for number, want := range map[string]string{"9011442071234567": "+442071234567", "011442071234567": ""} {
		if p, err := PickRoute(db, tenant.ID, RouteCall{Number: number}); err != nil || p.Called != want {
			t.Errorf("%s: called %q, %v", number, p.Called, err)
		}
	}
}

func TestDialledNumber(t *testing.T) {
	if DialledNumber("+14155550100", "4155550100", "+14155550100") != "4155550100" {
		t.Error("the digits that became this number")
	}
	// Sent on to another number since: what was dialled no longer counts.
	if DialledNumber("3000", "4155550100", "+14155550100") != "3000" || DialledNumber("3000", "", "") != "3000" {
		t.Error("another number")
	}
}

func TestTenantRules(t *testing.T) {
	one, two := uint(1), uint(2)
	world := DefaultOutboundRoute{Name: "world", DigitPrefix: "+", DigitMin: 7, DigitMax: 15}
	premium := DefaultOutboundRoute{Name: "satellite", DigitPrefix: "+870", DigitMin: 7, DigitMax: 15, StripDigits: 1, TollAllow: "premium", OnlyPicked: true}
	own := func(r DefaultOutboundRoute) DefaultOutboundRoute { r.TenantID = &one; return r }
	db, tenant := routingDB(t, "US", world, premium,
		own(DefaultOutboundRoute{Name: "no 900", Action: RouteRefuse, DigitPrefix: "+1900", DigitMin: 11, DigitMax: 11}),
		own(DefaultOutboundRoute{Name: "branch", GatewayID: 2, MatchOn: MatchDialled, DigitPrefix: "7", DigitMin: 4, DigitMax: 4, StripDigits: 1, PrependDigits: "88"}),
		own(DefaultOutboundRoute{Name: "ship", Action: RouteToGlobal, GlobalRouteID: &two, MatchOn: MatchDialled, DigitPrefix: "5", DigitMin: 10, DigitMax: 10, StripDigits: 1, PrependDigits: "+870"}),
		own(DefaultOutboundRoute{Name: "london", GatewayID: 2, DigitPrefix: "6", DigitMin: 5, DigitMax: 5, StripDigits: 1, PrependDigits: "+44207123"}),
		own(DefaultOutboundRoute{Name: "all else", GatewayID: 2, DialString: "^(.*)$"}))
	if err := db.AutoMigrate(&RoutingGrant{}, &FeatureCode{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&Tenant{Name: "B", Domain: "b.test", Enabled: true, Settings: `{"country":"US"}`})

	type want struct {
		number, toll, route, sent, called string
		err                               error
	}
	check := func(name string, tenantID uint, cases ...want) {
		t.Helper()
		for _, c := range cases {
			p, err := PickRoute(db, tenantID, RouteCall{Number: c.number, TollAllow: c.toll})
			if !errors.Is(err, c.err) || (c.err == nil && err != nil) || p.Route.Name != c.route || p.Sent != c.sent || p.Called != c.called {
				t.Errorf("%s %+v: route %q sent %q called %q err %v", name, c, p.Route.Name, p.Sent, p.Called, err)
			}
		}
	}
	// Nothing allowed yet: only refusing works, the rest falls to the
	// provider's rules.
	check("no grants", tenant.ID,
		want{number: "4155550100", route: "world", sent: "+14155550100"},
		want{number: "9005550100", err: ErrRuleRefuses},
		want{number: "7123", err: ErrNoRoute})

	db.Create(&RoutingGrant{TenantID: 1, Kind: GrantTrunk, TargetID: 2})
	db.Create(&RoutingGrant{TenantID: 1, Kind: GrantRule, TargetID: 2})
	check("allowed", tenant.ID,
		want{number: "7123", route: "branch", sent: "88123", called: "123"},
		want{number: "9005550100", err: ErrRuleRefuses},
		want{number: "4155550100", route: "all else", sent: "+14155550100"},
		// Through the provider's rule: its match, digits, trunk and class.
		want{number: "5123456789", route: "ship", sent: "870123456789", called: "+870123456789"},
		want{number: "5123456789", toll: "local,domestic,international", called: "+870123456789", err: ErrNumberBarred},
		// A short code that stands for a number abroad is a call abroad.
		want{number: "60000", route: "london", sent: "+442071230000", called: "+442071230000"},
		want{number: "60000", toll: TollNoInternational, err: ErrNumberBarred},
		want{number: "911", err: ErrNoRoute})
	if p, _ := PickRoute(db, tenant.ID, RouteCall{Number: "5123456789"}); len(p.Gateways) != 1 || p.Gateways[0].ID != 1 || p.Route.TollAllow != "premium" {
		t.Errorf("via: %+v", p)
	}
	// Someone else's rules and grants, and rules only for picking, don't show.
	check("other tenant", 2,
		want{number: "9005550100", route: "world", sent: "+19005550100"},
		want{number: "+870123456789", route: "world", sent: "+870123456789"},
		want{number: "7123", err: ErrNoRoute})

	// A tenant's own trunk needs no grant; nobody else's rules may use it.
	db.Where("tenant_id = 1").Delete(&RoutingGrant{})
	db.Model(&Gateway{}).Where("id = 2").Update("tenant_id", 1)
	check("own trunk", tenant.ID, want{number: "7123", route: "branch", sent: "88123", called: "123"})
	db.Model(&Gateway{}).Where("id = 1").Update("tenant_id", 1)
	check("another tenant's trunk", 2, want{number: "4155550100", err: ErrNoRoute})
}

func TestTenantRefusalAndEmergency(t *testing.T) {
	one := uint(1)
	db, tenant := routingDB(t, "US",
		DefaultOutboundRoute{Name: "sos", DigitPrefix: "911", DigitMin: 3, DigitMax: 3, TollAllow: TollEmergency},
		DefaultOutboundRoute{Name: "nine", MatchOn: MatchDialled, DigitPrefix: "9", DigitMin: 2, DigitMax: 20, StripDigits: 1},
		DefaultOutboundRoute{Name: "stop", TenantID: &one, Action: RouteRefuse, DialString: "^.*$"})
	if err := db.AutoMigrate(&RoutingGrant{}); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"911", "9911"} {
		if p, err := PickRoute(db, tenant.ID, RouteCall{Number: n, TollAllow: TollNone}); err != nil || p.Route.Name != "sos" || p.Sent != "911" {
			t.Errorf("%s: %s %q %v", n, p.Route.Name, p.Sent, err)
		}
	}
	if _, err := PickRoute(db, tenant.ID, RouteCall{Number: "94155550100"}); !errors.Is(err, ErrRuleRefuses) {
		t.Errorf("refuse: %v", err)
	}
}

func TestTryRoute(t *testing.T) {
	one := uint(1)
	db, tenant := routingDB(t, "US",
		DefaultOutboundRoute{Name: "sos", DigitPrefix: "911", DigitMin: 3, DigitMax: 3, TollAllow: TollEmergency},
		DefaultOutboundRoute{Name: "world", DigitPrefix: "+", DigitMin: 7, DigitMax: 15},
		DefaultOutboundRoute{Name: "revoked", TenantID: &one, GatewayID: 1, DigitPrefix: "+1", DigitMin: 11, DigitMax: 11},
		DefaultOutboundRoute{Name: "nine", TenantID: &one, GatewayID: 2, MatchOn: MatchDialled, DigitPrefix: "9", DigitMin: 2, DigitMax: 20, StripDigits: 1})
	if err := db.AutoMigrate(&RoutingGrant{}, &FeatureCode{}, &Extension{}, &RingGroup{}, &IVRMenu{}, &Queue{}, &TimeCondition{}, &CallFlow{}, &Conference{}, &Bridge{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&RoutingGrant{TenantID: 1, Kind: GrantTrunk, TargetID: 2})
	db.Create(&Extension{TenantID: 1, Extension: "9001", Enabled: true})
	for _, c := range []struct {
		number, toll, outcome, rule, sent string
		steps, trunks                     int
	}{
		{number: "9001", outcome: TrialInside},
		{number: "94155550100", outcome: TrialSent, rule: "nine", sent: "4155550100", steps: 2, trunks: 1},
		{number: "4155550100", outcome: TrialSent, rule: "world", sent: "+14155550100", steps: 4},
		{number: "9911", outcome: TrialSent, rule: "sos", sent: "911", steps: 3},
		{number: "011442071234567", toll: TollNoInternational, outcome: TrialRefused, rule: "world", steps: 4},
		{number: "55", outcome: TrialNoRoute, steps: 4},
	} {
		r, err := TryRoute(db, tenant.ID, RouteCall{Number: c.number, TollAllow: c.toll})
		if err != nil || r.Outcome != c.outcome || r.Rule != c.rule || r.Sent != c.sent || len(r.Steps) != c.steps || len(r.Trunks) != c.trunks {
			t.Errorf("%+v: %+v %v", c, r, err)
		}
	}
}

func TestShareTrunksOfGlobalRules(t *testing.T) {
	db, _ := routingDB(t, "US", DefaultOutboundRoute{Name: "world", DigitPrefix: "+", DigitMin: 7, DigitMax: 15})
	if err := db.AutoMigrate(&AppMigration{}); err != nil {
		t.Fatal(err)
	}
	db.Model(&Gateway{}).Where("id IN (1, 2)").Update("tenant_id", 1)
	if err := ShareTrunksOfGlobalRules(db); err != nil {
		t.Fatal(err)
	}
	var owned []uint
	db.Model(&Gateway{}).Where("tenant_id IS NOT NULL").Pluck("id", &owned)
	if len(owned) != 1 || owned[0] != 2 {
		t.Errorf("still a tenant's: %v", owned)
	}
}

// Turned off, a tenant gets out only to emergency numbers.
func TestTenantOffCallsOut(t *testing.T) {
	sos := DefaultOutboundRoute{Name: "sos", DigitPrefix: "911", DigitMin: 3, DigitMax: 3}
	nine := DefaultOutboundRoute{Name: "nine", MatchOn: MatchDialled, DigitPrefix: "9", DigitMin: 2, DigitMax: 20, StripDigits: 1}
	short := DefaultOutboundRoute{Name: "short", DigitPrefix: "411", DigitMin: 3, DigitMax: 3}
	world := DefaultOutboundRoute{Name: "world", DigitPrefix: "+", DigitMin: 7, DigitMax: 15}
	db, tenant := routingDB(t, "US", sos, nine, short, world)
	pick := func(n string) (OutboundPick, error) { return PickOutboundRoute(db, tenant.ID, n, "") }
	for _, n := range []string{"+14155550100", "411"} {
		if _, err := pick(n); err != nil {
			t.Errorf("%s while on: %v", n, err)
		}
	}
	db.Model(&tenant).Update("enabled", false)
	for _, n := range []string{"+14155550100", "4155550100", "411", "94155550100"} {
		p, err := pick(n)
		if !errors.Is(err, ErrTenantOff) || !errors.Is(err, ErrNumberBarred) || len(p.Gateways) > 0 {
			t.Errorf("%s while off: %v %v", n, err, p.Gateways)
		}
		if p.Refusal(err) == "" {
			t.Errorf("%s: no reason given", n)
		}
	}
	for _, n := range []string{"911", "9911"} {
		if p, err := pick(n); err != nil || !p.Emergency || p.Sent != "911" {
			t.Errorf("%s while off: %v, sent %q", n, err, p.Sent)
		}
	}
	if _, err := pick("1002"); !errors.Is(err, ErrNoRoute) {
		t.Errorf("an extension: %v", err) // left to the rest of the dialplan
	}
	if _, err := PickOutboundRoute(db, tenant.ID+1, "+14155550100", ""); err != nil {
		t.Errorf("another tenant: %v", err)
	}
}
