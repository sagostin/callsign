package models

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// What each country starts new things with has to hold together: its example
// is read back from the way people there dial it, its zones and tone exist.
func TestCountriesAreComplete(t *testing.T) {
	vars, err := os.ReadFile("../../install/freeswitch/etc/freeswitch/vars.xml")
	if err != nil {
		t.Skip("the switch's vars.xml isn't here")
	}
	tone := regexp.MustCompile(`^(%\(\d+,\d+,\d+\);?)+$`)
	for _, c := range Countries {
		if got := c.Number(c.ExampleDialled()); got != c.Example {
			t.Errorf("%s: %s is read as %s, want %s", c.Code, c.ExampleDialled(), got, c.Example)
		}
		if got := c.Number(c.Example); got != c.Example {
			t.Errorf("%s: %s with its + became %s", c.Code, c.Example, got)
		}
		if name, ok := strings.CutPrefix(c.Ring, "${"); ok {
			if !strings.Contains(string(vars), `data="`+strings.TrimSuffix(name, "}")+"=") {
				t.Errorf("%s: the switch has no %s", c.Code, c.Ring)
			}
		} else if !tone.MatchString(c.Ring) {
			t.Errorf("%s: %q isn't a tone", c.Code, c.Ring)
		}
		if len(c.TimeZones) == 0 {
			t.Errorf("%s has no time zone", c.Code)
		}
		for _, z := range c.TimeZones {
			if _, err := time.LoadLocation(z); err != nil {
				t.Errorf("%s: %v", c.Code, err)
			}
		}
	}
	for typed, want := range map[string]string{"+45 32 12 34 56": "+4532123456", "020 7946 0958": "+442079460958", "447700900123": "+447700900123", "x": ""} {
		if got := CountryByCode("GB").Number(typed); got != want {
			t.Errorf("%q in the UK is %q, want %q", typed, got, want)
		}
	}
}

func TestDefaultCountryAndTenants(t *testing.T) {
	db := newCountryTestDB(t)
	defer func() { DefaultCountry = "US" }()
	old := Tenant{Name: "Old", Domain: "old.test", Settings: `{"timezone":"UTC","x":{"y":1}}`}
	french := Tenant{Name: "French", Domain: "fr.test", Settings: `{"country":"FR"}`}
	db.Create(&old)
	db.Create(&french)
	if err := KeepTenantCountries(db); err != nil {
		t.Fatal(err)
	}
	if err := SetDefaultCountry("atlantis"); err == nil || DefaultCountry != "US" {
		t.Errorf("an unknown country was taken: %s", DefaultCountry)
	}
	if err := SetDefaultCountry("gb"); err != nil || DefaultCountry != "GB" {
		t.Fatalf("GB: %v, %s", err, DefaultCountry)
	}
	db.First(&old, old.ID)
	if TenantCountry(db, old.ID).Code != "US" || TenantCountry(db, french.ID).Code != "FR" || !strings.Contains(old.Settings, `"y"`) || TenantZone(db, old.ID) != "UTC" {
		t.Errorf("tenants changed: %s", old.Settings)
	}
	if TenantCountry(db, 0).Code != "GB" {
		t.Error("the provider isn't in the default country")
	}
	if s, err := CountrySettings("", DefaultCountry); err != nil || s != `{"country":"GB"}` {
		t.Errorf("a new tenant's settings: %s, %v", s, err)
	}
	if _, err := CountrySettings("{oops", DefaultCountry); err == nil {
		t.Error("bad settings were taken")
	}
}

// The usual routes take what people dial there, and send what carriers take.
func TestUsualCarrierRoutes(t *testing.T) {
	for code, calls := range map[string]map[string]string{
		"US": {"4155550100": "domestic", "011442079460958": TollInternational, "911": TollEmergency, "5550100": "local"},
		"GB": {"02079460958": "domestic", "0014155550100": TollInternational, "999": TollEmergency, "112": TollEmergency},
		"DK": {"32123456": "domestic", "004632123456": TollInternational, "112": TollEmergency},
	} {
		c := CountryByCode(code)
		for dialled, want := range calls {
			n, got := c.ToE164(dialled), ""
			for _, r := range c.CarrierRoutes() { // in order
				digits := len(strings.TrimPrefix(n, "+"))
				if (r.DigitPrefix != "" || !strings.HasPrefix(n, "+")) && strings.HasPrefix(n, r.DigitPrefix) && digits >= r.DigitMin && digits <= r.DigitMax {
					got = r.TollAllow
					break
				}
			}
			if got != want {
				t.Errorf("%s: %s goes by %q, want %q", code, dialled, got, want)
			}
		}
	}
}
