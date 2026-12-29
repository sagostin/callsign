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
	if err := db.AutoMigrate(&Tenant{}, &DefaultOutboundRoute{}, &Gateway{}, &CallBlock{}); err != nil {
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
