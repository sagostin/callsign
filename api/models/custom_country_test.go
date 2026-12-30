package models

import (
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
)

// withCountries saves rows, puts them in use, and takes them out after.
func withCountries(t *testing.T, db *gorm.DB, rows ...CustomCountry) {
	t.Helper()
	if err := db.AutoMigrate(&CustomCountry{}); err != nil {
		t.Fatal(err)
	}
	for i := range rows {
		if err := rows[i].Clean(); err != nil {
			t.Fatalf("%s: %v", rows[i].Code, err)
		}
		if err := db.Create(&rows[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := LoadCountries(db); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { known.Store(nil) })
}

func portugal() CustomCountry {
	return CustomCountry{Code: "pt", Name: "Portugal", CallingCode: "+351", ExitCode: "00", MinDigits: 9, MaxDigits: 9,
		Example: "+351 21 234 5678", TimeZone: "Europe/Lisbon", EmergencyNumbers: []string{"112"}}
}

func hungary() CustomCountry {
	return CustomCountry{Code: "HU", Name: "Hungary", CallingCode: "36", ExitCode: "00", TrunkPrefix: "06", MinDigits: 8, MaxDigits: 9,
		Example: "+3612345678", TimeZone: "Europe/Budapest", RingLike: "DE", EmergencyNumbers: []string{"112", "104", "105", "107", " 107 "}}
}

func TestCustomCountryDialling(t *testing.T) {
	db := emergencyDB(t)
	eight := CustomCountry{Code: "KZ", Name: "Kazakhstan", CallingCode: "7", ExitCode: "810", TrunkPrefix: "8", MinDigits: 10, MaxDigits: 10,
		Example: "+77172123456", TimeZone: "Asia/Almaty", EmergencyNumbers: []string{"112", "101"}}
	jamaica := CustomCountry{Code: "JM", Name: "Jamaica", CallingCode: "1", ExitCode: "011", TrunkPrefix: "1",
		Example: "+18765550100", TimeZone: "America/Jamaica", EmergencyNumbers: []string{"119", "110"}}
	withCountries(t, db, portugal(), hungary(), eight, jamaica)

	for _, c := range []struct{ code, dialled, want string }{
		{"PT", "212345678", "+351212345678"},
		{"pt", "0034910123456", "+34910123456"},
		{"PT", "1001", "1001"},
		{"PT", "112", "112"},
		{"HU", "0612345678", "+3612345678"},
		{"HU", "12345678", "12345678"},
		{"HU", "00441632960000", "+441632960000"},
		{"KZ", "87172123456", "+77172123456"},
		{"KZ", "810441632960000", "+441632960000"},
		{"JM", "8765550100", "+18765550100"},
		{"JM", "18765550100", "+18765550100"},
		{"JM", "011441632960000", "+441632960000"},
	} {
		if got := CountryByCode(c.code).ToE164(c.dialled); got != c.want {
			t.Errorf("%s %s: %s, want %s", c.code, c.dialled, got, c.want)
		}
	}
	for code, want := range map[string]string{"PT": "212345678", "HU": "0612345678", "KZ": "87172123456", "GB": "02079460958", "ES": "910123456"} {
		if got := CountryByCode(code).ExampleDialled(); got != want {
			t.Errorf("%s example is dialled %s, want %s", code, got, want)
		}
	}
	if !KnownCountry("HU") || CountryByCode("HU").Ring != "${de-ring}" || len(KnownCountries()) != len(Countries)+4 {
		t.Error("added countries aren't known")
	}
	// Numbers written at home, and those carriers send.
	if p, _, err := ParseListNumber(CountryByCode("HU"), "061"); err != nil || p != "+361" {
		t.Errorf("list number: %s %v", p, err)
	}
	if got := callerReadings("0612345678", CountryByCode("HU")); !slices.Contains(got, "+3612345678") {
		t.Errorf("caller readings: %v", got)
	}
}

func TestCustomCountryChecks(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*CustomCountry)
		want   string
	}{
		"code":         {func(c *CustomCountry) { c.Code = "PRT" }, "two letters"},
		"name":         {func(c *CustomCountry) { c.Name = " " }, "name"},
		"calling code": {func(c *CustomCountry) { c.CallingCode = "0351" }, "calling code"},
		"exit":         {func(c *CustomCountry) { c.ExitCode = "+" }, "international prefix"},
		"trunk":        {func(c *CustomCountry) { c.TrunkPrefix = "0.*" }, "at most 3"},
		"extensions":   {func(c *CustomCountry) { c.MinDigits = 4 }, "extension"},
		"order":        {func(c *CustomCountry) { c.MaxDigits = 8 }, "shorter"},
		"long":         {func(c *CustomCountry) { c.MaxDigits = 13 }, "15"},
		"no emergency": {func(c *CustomCountry) { c.EmergencyNumbers = []string{" "} }, "at least one"},
		"pattern":      {func(c *CustomCountry) { c.EmergencyNumbers = []string{"1.2"} }, "2 to 6"},
		"zone":         {func(c *CustomCountry) { c.TimeZone = "Nowhere/Else" }, "time zone"},
		"no zone":      {func(c *CustomCountry) { c.TimeZone = "" }, "time zone"},
		"ring":         {func(c *CustomCountry) { c.RingLike = "ZZ" }, "ring"},
		"example":      {func(c *CustomCountry) { c.Example = "+35121234" }, "doesn't fit"},
		"other example": {func(c *CustomCountry) {
			c.Example = "+34910123456"
		}, "+351 first"},
		"national number": {func(c *CustomCountry) {
			c.TrunkPrefix, c.MinDigits, c.EmergencyNumbers = "0", 5, []string{"012345"}
		}, "national number by"},
	} {
		pt := portugal()
		c.change(&pt)
		if err := pt.Clean(); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A built-in country takes only more emergency numbers.
	fr := CustomCountry{Code: "FR", Name: "Elsewhere", CallingCode: "1", EmergencyNumbers: []string{"112", "15", "17", "15"}}
	if err := fr.Clean(); err != nil || fr.Name != "" || fr.CallingCode != "" || !slices.Equal(fr.EmergencyNumbers, []string{"15", "17"}) {
		t.Errorf("built-in: %+v %v", fr, err)
	}
}

// An added number is an emergency number in its country and nowhere else.
func TestAddedEmergencyNumbers(t *testing.T) {
	db := emergencyDB(t)
	if err := db.AutoMigrate(&NumberList{}, &NumberListEntry{}); err != nil {
		t.Fatal(err)
	}
	withCountries(t, db, CustomCountry{Code: "FR", EmergencyNumbers: []string{"15", "17"}})
	fr, us := CountryByCode("FR"), CountryByCode("US")
	if !fr.IsEmergency("17") || !fr.IsEmergency("112") || !fr.IsEmergency("911") || us.IsEmergency("17") || !us.IsEmergency("911") {
		t.Fatal("emergency numbers by country")
	}
	if !slices.Equal(fr.EmergencyNumbersDialled(), []string{"112", "15", "17"}) || !slices.Equal(us.EmergencyNumbersDialled(), []string{"911"}) {
		t.Errorf("dialled: %v %v", fr.EmergencyNumbersDialled(), us.EmergencyNumbersDialled())
	}
	if len(Countries[5].Emergency) != 0 {
		t.Error("the built-in list was changed")
	}
	if CallClassOf(fr, CallDirectionOutbound, "", "17") != CallClassEmergency || CallClassOf(us, CallDirectionOutbound, "", "17") == CallClassEmergency {
		t.Error("call class")
	}

	db.Create(&Tenant{ID: 71, Name: "Paris", Domain: "paris.test", Enabled: true, Settings: `{"country":"FR"}`})
	db.Create(&Tenant{ID: 72, Name: "Boston", Domain: "boston.test", Enabled: true, Settings: `{"country":"US"}`})
	if !ReachesEmergency(db, 71, "17") || ReachesEmergency(db, 72, "17") {
		t.Error("reaches emergency")
	}
	trunk := Gateway{GatewayName: "carrier", Enabled: true}
	db.Create(&trunk)
	route := EmergencyRoute{GatewayIDs: []uint{trunk.ID}}
	route.SetScope()
	db.Create(&route)
	// Even someone who may call nobody, and with a prefix in front.
	db.Create(&DefaultOutboundRoute{Name: "9 first", MatchOn: MatchDialled, DigitPrefix: "9", DigitMin: 2, DigitMax: 12, StripDigits: 1, GatewayID: trunk.ID, Enabled: true})
	for _, dialled := range []string{"17", "917"} {
		pick, err := PickRoute(db, 71, RouteCall{Number: dialled, TollAllow: TollNone, At: time.Now()})
		if err != nil || !pick.Emergency || pick.Sent != "17" {
			t.Errorf("Paris %s: %+v %v", dialled, pick, err)
		}
	}
	if pick, err := PickRoute(db, 72, RouteCall{Number: "17", At: time.Now()}); err == nil || pick.Emergency {
		t.Errorf("Boston 17: %+v %v", pick, err)
	}

	db.Create(&Extension{TenantID: 72, Extension: "17", Enabled: true})
	if used, err := EmergencyNumberTaken(db, "FR", []string{"17"}); err != nil || used != "" {
		t.Errorf("free: %q %v", used, err)
	}
	if used, err := EmergencyNumberTaken(db, "US", []string{"17"}); err != nil || !strings.Contains(used, "Boston") {
		t.Errorf("taken: %q %v", used, err)
	}
	views, err := CountryViews(db)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range views {
		if v.Code == "FR" && (!v.BuiltIn || v.Tenants != 1 || !slices.Equal(v.EmergencyNumbers, []string{"15", "17"}) || !slices.Equal(v.Standard, []string{"112"})) {
			t.Errorf("view: %+v", v)
		}
	}
}
