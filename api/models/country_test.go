package models

import (
	"regexp"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestToE164(t *testing.T) {
	for _, c := range []struct{ country, dialled, want string }{
		{"US", "4155550100", "+14155550100"},
		{"US", "14155550100", "+14155550100"},
		{"US", "+14155550100", "+14155550100"},
		{"US", "011442071234567", "+442071234567"},
		{"US", "911", "911"},
		{"US", "1001", "1001"},
		{"US", "*67", "*67"},
		{"US", "5551234", "5551234"},       // 7-digit: no area code to add
		{"US", "1555012345", "1555012345"}, // not a valid NANP number
		{"CA", "6045550123", "+16045550123"},
		{"GB", "02071234567", "+442071234567"},
		{"GB", "07700900123", "+447700900123"},
		{"GB", "0014155550100", "+14155550100"},
		{"GB", "999", "999"},
		{"AU", "0298765432", "+61298765432"},
		{"AU", "0011442071234567", "+442071234567"},
		{"AU", "000", "000"},
		{"ES", "912345678", "+34912345678"},
		{"IT", "0612345678", "+390612345678"},
		{"IT", "3123456789", "+393123456789"},
		{"DE", "030123456", "+4930123456"},
	} {
		if got := CountryByCode(c.country).ToE164(c.dialled); got != c.want {
			t.Errorf("%s %s: got %s want %s", c.country, c.dialled, got, c.want)
		}
	}
}

// Every country's rules compile, and none matches what it produces (the
// dialplan transfers on a match, so a match on E.164 would loop).
func TestDialRulesDontLoop(t *testing.T) {
	for _, c := range Countries {
		for _, r := range c.DialRules() {
			re := regexp.MustCompile(r.Match)
			for _, n := range []string{"+14155550100", "+442071234567", "+61298765432", "+" + c.CallingCode + "123456789"} {
				if re.MatchString(n) {
					t.Errorf("%s rule %s matches E.164 %s", c.Code, r.Match, n)
				}
			}
		}
	}
}

func TestCountryByCodeDefault(t *testing.T) {
	if CountryByCode("").Code != "US" || CountryByCode("zz").Code != "US" || CountryByCode("gb").Code != "GB" {
		t.Fatal("unknown or empty codes use the default; codes are case-insensitive")
	}
}

func TestRouteSend(t *testing.T) {
	r := DefaultOutboundRoute{DigitPrefix: "+1", DigitMin: 11, DigitMax: 11, StripDigits: 1}
	if got, ok := r.Send("+14155550100"); !ok || got != "14155550100" {
		t.Fatalf("got %q %v", got, ok)
	}
	if _, ok := r.Send("4155550100"); ok {
		t.Fatal("must not match a national number")
	}
	p := DefaultOutboundRoute{DialString: `^\+44(\d+)$`, PrependDigits: "0"}
	if got, ok := p.Send("+442071234567"); !ok || got != "02071234567" {
		t.Fatalf("pattern route: got %q %v", got, ok)
	}
}

func TestRoutesToE164KeepsWhatCarriersGet(t *testing.T) {
	db := newCountryTestDB(t)
	routes := []DefaultOutboundRoute{
		{Name: "ld", DigitPrefix: "1", DigitMin: 11, DigitMax: 11, GatewayID: 1},
		{Name: "ld-strip", DigitPrefix: "1", DigitMin: 11, DigitMax: 11, StripDigits: 1, GatewayID: 1},
		{Name: "intl", DigitPrefix: "011", DigitMin: 10, DigitMax: 20, GatewayID: 1},
		{Name: "intl-strip", DigitPrefix: "011", DigitMin: 10, DigitMax: 20, StripDigits: 3, PrependDigits: "+", GatewayID: 1},
		{Name: "local", DigitMin: 7, DigitMax: 11, GatewayID: 1},
		{Name: "e911", DigitPrefix: "911", DigitMin: 3, DigitMax: 3, GatewayID: 1},
	}
	type want struct{ old, new, sent string }
	cases := map[string]want{
		"ld":         {"14155550100", "+14155550100", ""},
		"ld-strip":   {"14155550100", "+14155550100", ""},
		"intl":       {"011442071234567", "+442071234567", ""},
		"intl-strip": {"011442071234567", "+442071234567", ""},
		"local":      {"5551234", "5551234", ""},
		"e911":       {"911", "911", ""},
	}
	for i := range routes {
		db.Create(&routes[i])
		w := cases[routes[i].Name]
		sent, ok := routes[i].Send(w.old)
		if !ok {
			t.Fatalf("%s: old route doesn't match %s", routes[i].Name, w.old)
		}
		w.sent = sent
		cases[routes[i].Name] = w
	}
	if err := RoutesToE164(db); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ld", "ld-strip", "intl", "intl-strip", "local", "e911"} {
		var r DefaultOutboundRoute
		db.Where("name = ?", name).First(&r)
		w := cases[name]
		if got, ok := r.Send(w.new); !ok || got != w.sent {
			t.Errorf("%s: after migration %s sends %q (%v), before %s sent %q", name, w.new, got, ok, w.old, w.sent)
		}
	}
}

func newCountryTestDB(t *testing.T) *gorm.DB {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&DefaultOutboundRoute{}, &AppMigration{}, &Tenant{}); err != nil {
		t.Fatal(err)
	}
	return db
}
