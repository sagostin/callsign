package models

import (
	"errors"
	"strings"
	"testing"
)

func TestParseListNumber(t *testing.T) {
	for _, c := range []struct {
		country, in, prefix string
		length              int
	}{
		{"CA", "236338XXXX", "+1236338", 11},
		{"CA", "1236338xxxx", "+1236338", 11},
		{"CA", "236338", "+1236338", 0},
		{"CA", "1 (236) 338", "+1236338", 0},
		{"US", "415-555-0100", "+14155550100", 0},
		{"US", "+44 20", "+4420", 0},
		{"US", "+4420XXXXXXXX", "+4420", 12},
		{"US", "01144", "+44", 0},
		{"GB", "020 7946", "+44207946", 0},
		{"GB", "020XXXXXXXX", "+4420", 12},
		{"IT", "06", "+3906", 0},
		{"ES", "91", "+3491", 0},
	} {
		p, n, err := ParseListNumber(CountryByCode(c.country), c.in)
		if err != nil || p != c.prefix || n != c.length {
			t.Errorf("%s %s: %s %d %v", c.country, c.in, p, n, err)
		}
	}
	for _, in := range []string{"", "X", "+", "abc", "236338XXX", "23XX38XXXX", "1", "+1234567890123456", "=1+1"} {
		if p, n, err := ParseListNumber(CountryByCode("US"), in); err == nil {
			t.Errorf("%q taken as %s %d", in, p, n)
		}
	}
	if _, _, err := ParseListNumber(CountryByCode("GB"), "207946"); err == nil {
		t.Error("a British number without its 0")
	}
}

func TestSendAs(t *testing.T) {
	us := CountryByCode("US")
	for _, c := range []struct{ form, number, want string }{
		{"XXXXXXXXXX", "+12363385555", "2363385555"},
		{"1XXXXXXXXXX", "+12363385555", "12363385555"},
		{"+1XXXXXXXXXX", "+12363385555", "+12363385555"},
		{"0000XXXXXXXXXX", "+12363385555", "00002363385555"},
		{"XXXXXXX", "+12363385555", ""},         // leaves out the area code
		{"01144XXXXXXXXXX", "+12363385555", ""}, // another country's number
		{"XXXXXXXXXX", "+442079460000", ""},
		{"", "+12363385555", ""},
	} {
		if got := sendAs(us, c.form, c.number); got != c.want {
			t.Errorf("%s: %q", c.form, got)
		}
	}
	for _, bad := range []string{"911", "XXX", "X9XXXXXXXX", "${x}XXXXXXX"} {
		if _, err := SendForm(bad); err == nil {
			t.Errorf("%q taken", bad)
		}
	}
}

func TestNumberListRules(t *testing.T) {
	db, tenant := routingDB(t, "CA")
	if err := db.AutoMigrate(&NumberList{}, &NumberListEntry{}, &RoutingGrant{}, &AccountCode{}, &AccountCodeCheck{}, &Connector{}, &EmergencyRoute{}, &Location{}); err != nil {
		t.Fatal(err)
	}
	owner := tenant.ID // its own copy: updates write through the pointer
	list := NumberList{TenantID: &owner, Name: "Local"}
	db.Create(&list)
	add := func(l *NumberList, rows ...NumberListEntry) {
		t.Helper()
		if err := l.ReplaceNumbers(db, rows, ""); err != nil {
			t.Fatal(err)
		}
	}
	rule := func(r DefaultOutboundRoute) *DefaultOutboundRoute {
		r.Enabled, r.DigitPrefix, r.DigitMin, r.DigitMax = true, "+", 7, 15
		if r.GatewayID == 0 {
			r.GatewayID = 1
		}
		if err := db.Create(&r).Error; err != nil {
			t.Fatal(err)
		}
		return &r
	}
	for _, id := range []uint{1, 2} {
		db.Create(&RoutingGrant{TenantID: tenant.ID, Kind: GrantTrunk, TargetID: id})
	}
	local := rule(DefaultOutboundRoute{Name: "local", TenantID: &tenant.ID, Action: RouteToTrunk, Order: 1, NumberListID: &list.ID, ListTrunks: true})
	rule(DefaultOutboundRoute{Name: "far", TenantID: &tenant.ID, Action: RouteToTrunk, Order: 2, NeedsCode: true, AnyCode: true})
	// goes says "rule trunk,trunk sent", or the error.
	goes := func(number string) string {
		t.Helper()
		p, err := PickRoute(db, tenant.ID, RouteCall{Number: number})
		if err != nil && !errors.Is(err, ErrNeedsCode) {
			return err.Error()
		}
		var gws []string
		for _, g := range p.Gateways {
			gws = append(gws, g.GatewayName)
		}
		return p.Route.Name + " " + strings.Join(gws, ",") + " " + p.Sent
	}
	expect := func(what, number, want string) {
		t.Helper()
		if got := goes(number); got != want {
			t.Errorf("%s: %s, want %s", what, got, want)
		}
	}
	expect("an empty list is passed over", "2363385555", "far one +12363385555")
	add(&list, NumberListEntry{Prefix: "+1236338", Length: 11, Trunks: []string{"TWO", "one", "nobody"}, Send: "XXXXXXXXXX"},
		NumberListEntry{Prefix: "+1604", Length: 0},
		NumberListEntry{Prefix: "+1604555", Length: 11, Trunks: []string{"off"}, Send: "XXXXXXXXXX"},
		NumberListEntry{Prefix: "+1250", Length: 9})
	expect("the row's trunks and form", "2363385555", "local two,one 2363385555")
	expect("a row without trunks", "6042345555", "local one +16042345555")
	expect("the only trunk is off", "6045555555", "local one +16045555555")
	expect("a row for shorter numbers", "2502345555", "far one +12502345555")
	expect("not on it", "4155550100", "far one +14155550100")
	if list.Entries != 4 || strings.Join(list.TrunkNames, ",") != "TWO,nobody,off,one" {
		t.Errorf("%+v", list)
	}

	db.Model(local).Update("list_trunks", false)
	expect("the rule's own trunk", "2363385555", "local one +12363385555")
	db.Model(local).Update("not_on_list", true)
	expect("not on: a number on it", "2363385555", "far one +12363385555")
	expect("not on: another", "4155550100", "local one +14155550100")
	trial, err := TryRoute(db, tenant.ID, RouteCall{Number: "2363385555"})
	if err != nil || len(trial.Steps) == 0 || trial.Steps[0].Result != "passed over: the number is on the list Local" {
		t.Errorf("trial: %+v %v", trial, err)
	}
	db.Model(local).Updates(map[string]interface{}{"not_on_list": false, "action": RouteRefuse})
	expect("refuses what's on it", "2363385555", ErrRuleRefuses.Error())
	expect("and nothing else", "4155550100", "far one +14155550100")

	// On what was dialled, the number left after the prefix is looked up.
	db.Model(local).Updates(map[string]interface{}{"action": RouteToTrunk, "match_on": MatchDialled, "digit_prefix": "9", "strip_digits": 1})
	expect("9 for an outside line", "92363385555", "local one 2363385555")

	// Nobody else's list, and the provider's once it's allowed.
	other := uint(99)
	db.Model(local).Updates(map[string]interface{}{"match_on": "", "digit_prefix": "+", "strip_digits": 0})
	db.Model(&list).Update("tenant_id", other)
	expect("another tenant's list", "2363385555", "far one +12363385555")
	db.Model(&list).Update("tenant_id", nil)
	expect("the provider's", "2363385555", "far one +12363385555")
	db.Create(&RoutingGrant{TenantID: tenant.ID, Kind: GrantList, TargetID: list.ID})
	expect("the provider's, allowed", "2363385555", "local one +12363385555")

	// A list names a trunk the tenant may not use: the rule's is used.
	db.Model(local).Update("list_trunks", true)
	db.Where("target_id = 2 AND kind = ?", GrantTrunk).Delete(&RoutingGrant{})
	expect("a trunk taken away", "2363385555", "local one 2363385555")

	// The provider's own route, by itself and when a tenant's rule picks it.
	via := rule(DefaultOutboundRoute{Name: "global", Order: 1, NumberListID: &list.ID, ListTrunks: true})
	db.Where("tenant_id IS NOT NULL").Delete(&DefaultOutboundRoute{})
	expect("the provider's route", "2363385555", "global two,one 2363385555")
	expect("and off its list", "4155550100", ErrNoRoute.Error())
	db.Create(&RoutingGrant{TenantID: tenant.ID, Kind: GrantRule, TargetID: via.ID})
	rule(DefaultOutboundRoute{Name: "mine", TenantID: &tenant.ID, Action: RouteToGlobal, GlobalRouteID: &via.ID})
	expect("by a tenant's rule", "2363385555", "mine two,one 2363385555")
}

// An emergency number is on no list, and no list keeps it from going out.
func TestNumberListEmergency(t *testing.T) {
	one := uint(1)
	db, tenant := routingDB(t, "US",
		DefaultOutboundRoute{Name: "listed", DigitMin: 3, DigitMax: 15, NumberListID: &one, GatewayID: 2},
		DefaultOutboundRoute{Name: "rest", DigitMin: 3, DigitMax: 15, NumberListID: &one, NotOnList: true})
	if err := db.AutoMigrate(&NumberList{}, &NumberListEntry{}); err != nil {
		t.Fatal(err)
	}
	list := NumberList{Name: "l"}
	db.Create(&list)
	if err := list.ReplaceNumbers(db, []NumberListEntry{{Prefix: "+1"}, {Prefix: "+911"}}, ""); err != nil {
		t.Fatal(err)
	}
	db.Migrator().DropTable(&NumberListEntry{}) // not even looked up
	if p, err := PickRoute(db, tenant.ID, RouteCall{Number: "911"}); err != nil || p.Route.Name != "rest" {
		t.Errorf("911: %s %v", p.Route.Name, err)
	}
	if _, err := PickRoute(db, tenant.ID, RouteCall{Number: "4155550100"}); err == nil || errors.Is(err, ErrNoRoute) {
		t.Errorf("a list that can't be read: %v", err)
	}
}

// A rule whose list is gone (0, after an import) is passed over.
func TestListGone(t *testing.T) {
	tenant, none := uint(1), uint(0)
	db, _ := routingDB(t, "US")
	if err := db.AutoMigrate(&NumberList{}); err != nil {
		t.Fatal(err)
	}
	s := &ruleLists{db: db, byID: map[uint]*NumberList{}}
	if l, problem := s.of(&DefaultOutboundRoute{TenantID: &tenant, NumberListID: &none}, nil, nil); l != nil || problem == "" {
		t.Fatalf("list %v, problem %q", l, problem)
	}
}

// A tenant's rule without a prefix is for any number, as its form says. The
// provider's is for numbers without a +, unless it goes by a list.
func TestEmptyPrefix(t *testing.T) {
	one := uint(1)
	for _, c := range []struct {
		name string
		r    DefaultOutboundRoute
		dest string
		want string
	}{
		{"a tenant's", DefaultOutboundRoute{TenantID: &one}, "+14155550100", "+14155550100"},
		{"without the +", DefaultOutboundRoute{TenantID: &one, StripDigits: 1}, "+14155550100", "14155550100"},
		{"a short number", DefaultOutboundRoute{TenantID: &one}, "5550100", "5550100"},
		{"too long", DefaultOutboundRoute{TenantID: &one}, "+1415555010012345", ""},
		{"the provider's", DefaultOutboundRoute{}, "+14155550100", ""},
		{"with a list", DefaultOutboundRoute{NumberListID: &one}, "+14155550100", "+14155550100"},
	} {
		c.r.DigitMin, c.r.DigitMax = 7, 15
		if got, _ := c.r.Send(c.dest); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
