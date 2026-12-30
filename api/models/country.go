package models

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"gorm.io/gorm"
)

// Number translation. A tenant's country says how its people dial: the
// international prefix (011, 00, 0011), and how a national number looks.
// Every outside number an extension dials is translated to E.164 (+ and
// the country code) before any route sees it, so carrier routes, call
// classes and caller ID work the same for tenants in any country.

// Country is what a tenant's country decides: how its people dial, and what
// new things start with.
type Country struct {
	Code        string `json:"code"` // ISO 3166 alpha-2
	Name        string `json:"name"`
	CallingCode string `json:"calling_code"` // E.164 country code, no +
	ExitCode    string `json:"exit_code"`    // international prefix
	// National matches a number dialled in national format and captures
	// the national significant number, which follows +CallingCode.
	National string `json:"-"`
	// Example is a number to show in forms: one kept for examples where the
	// country has those.
	Example string `json:"example"`
	// Ring is what callers hear while a phone rings: a tone of the switch's
	// vars.xml, or one written out (ITU-T E.180).
	Ring string `json:"-"`
	// TimeZones are the country's, the most used first.
	TimeZones []string `json:"time_zones"`
	// Emergency are its emergency numbers, when not the usual ones for its
	// code (EmergencyNumbersDialled).
	Emergency []string `json:"-"`
}

// DefaultCountry is where the provider is (DEFAULT_COUNTRY): new tenants and
// the provider's own numbers start with it.
var DefaultCountry = "US"

// SetDefaultCountry changes DefaultCountry; empty leaves it.
func SetDefaultCountry(code string) error {
	code = strings.ToUpper(strings.TrimSpace(code))
	if code == "" {
		return nil
	}
	if !KnownCountry(code) {
		return fmt.Errorf("%q isn't a country CallSign knows", code)
	}
	DefaultCountry = code
	return nil
}

const nanpNational = `^1?([2-9]\d{2}[2-9]\d{6})$`

// Countries are the built-in countries. KnownCountries has the ones a
// system admin added too.
var Countries = []Country{
	{"US", "United States", "1", "011", nanpNational, "+14155550100", "${us-ring}",
		[]string{"America/New_York", "America/Chicago", "America/Denver", "America/Phoenix", "America/Los_Angeles", "America/Anchorage", "Pacific/Honolulu"}, nil},
	{"CA", "Canada", "1", "011", nanpNational, "+16045550100", "${ca-ring}",
		[]string{"America/Toronto", "America/Winnipeg", "America/Regina", "America/Edmonton", "America/Vancouver", "America/Halifax", "America/St_Johns"}, nil},
	{"MX", "Mexico", "52", "00", `^([1-9]\d{9})$`, "+525512345678", "%(1000,4000,425)",
		[]string{"America/Mexico_City", "America/Cancun", "America/Hermosillo", "America/Tijuana"}, nil},
	{"GB", "United Kingdom", "44", "00", `^0([1-9]\d{8,9})$`, "+442079460958", "${uk-ring}", []string{"Europe/London"}, nil},
	{"IE", "Ireland", "353", "00", `^0([1-9]\d{6,9})$`, "+35312345678", "${uk-ring}", []string{"Europe/Dublin"}, nil},
	{"FR", "France", "33", "00", `^0([1-9]\d{8})$`, "+33199001234", "${fr-ring}", []string{"Europe/Paris"}, nil},
	{"DE", "Germany", "49", "00", `^0([1-9]\d{5,12})$`, "+493023125123", "${de-ring}", []string{"Europe/Berlin"}, nil},
	{"NL", "Netherlands", "31", "00", `^0([1-9]\d{8})$`, "+31201234567", "%(1000,4000,425)", []string{"Europe/Amsterdam"}, nil},
	{"BE", "Belgium", "32", "00", `^0([1-9]\d{7,8})$`, "+3221234567", "${be-ring}", []string{"Europe/Brussels"}, nil},
	{"CH", "Switzerland", "41", "00", `^0([1-9]\d{8})$`, "+41441234567", "%(1000,4000,425)", []string{"Europe/Zurich"}, nil},
	{"AT", "Austria", "43", "00", `^0([1-9]\d{3,12})$`, "+4311234567", "%(1000,5000,420)", []string{"Europe/Vienna"}, nil},
	{"SE", "Sweden", "46", "00", `^0([1-9]\d{6,9})$`, "+46846500401", "%(1000,5000,425)", []string{"Europe/Stockholm"}, nil},
	{"DK", "Denmark", "45", "00", `^([2-9]\d{7})$`, "+4532123456", "${dk-ring}", []string{"Europe/Copenhagen"}, nil},
	{"NO", "Norway", "47", "00", `^([2-9]\d{7})$`, "+4721234567", "%(1000,4000,425)", []string{"Europe/Oslo"}, nil},
	{"ES", "Spain", "34", "00", `^([6-9]\d{8})$`, "+34910123456", "%(1500,3000,425)", []string{"Europe/Madrid", "Atlantic/Canary"}, nil},
	{"IT", "Italy", "39", "00", `^(0\d{5,10}|3\d{8,9})$`, "+390612345678", "${it-ring}", []string{"Europe/Rome"}, nil},
	{"ZA", "South Africa", "27", "00", `^0([1-9]\d{8})$`, "+27111234567", "${uk-ring}", []string{"Africa/Johannesburg"}, nil},
	{"AU", "Australia", "61", "0011", `^0([2-478]\d{8})$`, "+61255500100", "${au-ring}",
		[]string{"Australia/Sydney", "Australia/Brisbane", "Australia/Adelaide", "Australia/Darwin", "Australia/Perth", "Australia/Hobart"}, nil},
	{"NZ", "New Zealand", "64", "00", `^0([2-9]\d{6,9})$`, "+6491234567", "${uk-ring}", []string{"Pacific/Auckland"}, nil},
}

// NANP reports whether the country is in the North American numbering plan.
func (c Country) NANP() bool { return c.CallingCode == "1" }

// ExampleDialled is Example as people there dial it.
func (c Country) ExampleDialled() string {
	n := strings.TrimPrefix(c.Example, "+"+c.CallingCode)
	if m := trunkOf.FindStringSubmatch(c.National); m != nil {
		return m[1] + n
	}
	return n
}

// DateFormat is how a phone shows the date there.
func (c Country) DateFormat() string {
	switch c.Code {
	case "US":
		return "MM/DD/YYYY"
	case "CA", "SE", "ZA":
		return "YYYY-MM-DD"
	}
	return "DD/MM/YYYY"
}

// TimeFormat is "12h" or "24h".
func (c Country) TimeFormat() string {
	switch c.Code {
	case "US", "CA", "AU", "NZ":
		return "12h"
	}
	return "24h"
}

// Number is a typed phone number in E.164: as it is with a +, else read the
// way the country dials (020… in the UK is +4420…), else as one missing its
// +. "" has no digits.
func (c Country) Number(typed string) string {
	digits := strings.Map(func(r rune) rune {
		if r < '0' || r > '9' {
			return -1
		}
		return r
	}, typed)
	if digits == "" {
		return ""
	}
	if !strings.HasPrefix(strings.TrimSpace(typed), "+") {
		if e := c.ToE164(digits); e != digits {
			return e
		}
	}
	return "+" + digits
}

// CarrierRoutes are the usual routes for a provider there. They have no
// trunk until one is picked.
func (c Country) CarrierRoutes() []DefaultOutboundRoute {
	var out []DefaultOutboundRoute
	for i, n := range c.EmergencyNumbersDialled() {
		out = append(out, DefaultOutboundRoute{Name: "Emergency " + n, Description: "Emergency calls", TollAllow: TollEmergency,
			DigitPrefix: n, DigitMin: len(n), DigitMax: len(n), Order: i + 1, Enabled: true})
	}
	if c.NANP() {
		return append(out,
			DefaultOutboundRoute{Name: "Local/Toll-Free", Description: "7 to 11 digits, as dialled", TollAllow: "local",
				DigitMin: 7, DigitMax: 11, Order: 10, Enabled: true},
			DefaultOutboundRoute{Name: "Long Distance", Description: "North America, sent as 11 digits", TollAllow: "domestic",
				DigitPrefix: "+1", DigitMin: 11, DigitMax: 11, StripDigits: 1, Order: 20, Enabled: true},
			DefaultOutboundRoute{Name: "International", Description: "Everywhere else, sent with 011", TollAllow: TollInternational,
				DigitPrefix: "+", DigitMin: 7, DigitMax: 15, StripDigits: 1, PrependDigits: "011", Order: 30, Enabled: true})
	}
	return append(out,
		DefaultOutboundRoute{Name: "National: " + c.Name, Description: "Sent with + and the country code", TollAllow: "domestic",
			DigitPrefix: "+" + c.CallingCode, DigitMin: 7, DigitMax: 15, Order: 20, Enabled: true},
		DefaultOutboundRoute{Name: "International", Description: "Everywhere else, sent with + and the country code", TollAllow: TollInternational,
			DigitPrefix: "+", DigitMin: 7, DigitMax: 15, Order: 30, Enabled: true})
}

// CountrySettings is a new tenant's settings with its country, if they don't
// say one already.
func CountrySettings(settings, code string) (string, error) {
	all := map[string]json.RawMessage{}
	if strings.TrimSpace(settings) != "" {
		if err := json.Unmarshal([]byte(settings), &all); err != nil {
			return "", err
		}
	}
	if countryOf(settings) != "" {
		return settings, nil
	}
	if all == nil {
		all = map[string]json.RawMessage{}
	}
	all["country"], _ = json.Marshal(CountryByCode(code).Code)
	out, err := json.Marshal(all)
	return string(out), err
}

// KeepTenantCountries writes down the country of tenants that never picked
// one, once: they have worked as in the US, and changing DEFAULT_COUNTRY
// mustn't change how their people dial.
func KeepTenantCountries(db *gorm.DB) error {
	return RunOnce(db, "tenant_country_v1", func(tx *gorm.DB) error {
		var rows []Tenant
		if err := tx.Select("id", "settings").Find(&rows).Error; err != nil {
			return err
		}
		for _, t := range rows {
			s, err := CountrySettings(t.Settings, "US")
			if err != nil || s == t.Settings {
				continue
			}
			if err := tx.Model(&Tenant{}).Where("id = ?", t.ID).UpdateColumn("settings", s).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// CountryByCode returns the country with that code, or the default.
func CountryByCode(code string) Country {
	code = strings.ToUpper(strings.TrimSpace(code))
	all := KnownCountries()
	for _, c := range all {
		if c.Code == code {
			return c
		}
	}
	for _, c := range all {
		if c.Code == DefaultCountry {
			return c
		}
	}
	return Countries[0]
}

// KnownCountry reports whether code is one of KnownCountries.
func KnownCountry(code string) bool {
	code = strings.ToUpper(strings.TrimSpace(code))
	for _, c := range KnownCountries() {
		if c.Code == code {
			return true
		}
	}
	return false
}

// DialRule rewrites a dialled number matching Match to Replace ($1 is the
// first group). The dialplan runs the same rules (FreeSWITCH regexes use
// $1 too).
type DialRule struct {
	Match   string
	Replace string
}

// DialRules translate numbers dialled in this country to E.164, in order:
// international prefix first, then national format.
func (c Country) DialRules() []DialRule {
	return []DialRule{
		{`^` + regexp.QuoteMeta(c.ExitCode) + `([1-9]\d{6,14})$`, "+$1"},
		{c.National, "+" + c.CallingCode + "$1"},
	}
}

// ToE164 translates a number dialled in this country to E.164, or returns
// it unchanged when it isn't an outside number in a form the country uses
// (extensions, feature codes, emergency and other short numbers, numbers
// already starting with +).
func (c Country) ToE164(dialled string) string {
	for _, r := range c.DialRules() {
		re := regexp.MustCompile(r.Match)
		if re.MatchString(dialled) {
			return re.ReplaceAllString(dialled, r.Replace)
		}
	}
	return dialled
}

// IsInternational reports whether a dialled (or translated) number leaves
// the country: E.164 with another country code, or the international
// prefix.
func (c Country) IsInternational(n string) bool {
	if strings.HasPrefix(n, "+") {
		return !strings.HasPrefix(n, "+"+c.CallingCode)
	}
	return strings.HasPrefix(n, c.ExitCode)
}

// InternationalExpression is IsInternational as a FreeSWITCH (PCRE)
// regex, for the dialplan's call class guard.
func (c Country) InternationalExpression() string {
	return `^(` + regexp.QuoteMeta(c.ExitCode) + `|\+(?!` + c.CallingCode + `))`
}

// TenantCountry is the tenant's "country" setting, or the default.
func TenantCountry(db *gorm.DB, tenantID uint) Country {
	var t Tenant
	if tenantID == 0 || db.Select("id", "settings").First(&t, tenantID).Error != nil {
		return CountryByCode(DefaultCountry)
	}
	return CountryByCode(countryOf(t.Settings))
}

// TenantCountryByDomain is TenantCountry for a tenant named by domain.
func TenantCountryByDomain(db *gorm.DB, domain string) Country {
	var t Tenant
	if domain == "" || db.Select("id", "settings").Where("domain = ?", domain).First(&t).Error != nil {
		return CountryByCode(DefaultCountry)
	}
	return CountryByCode(countryOf(t.Settings))
}

// CountryOfSettings is TenantCountry from the tenant's settings.
func CountryOfSettings(settings string) Country { return CountryByCode(countryOf(settings)) }

func countryOf(settings string) string {
	var s struct {
		Country string `json:"country"`
	}
	_ = json.Unmarshal([]byte(settings), &s)
	return s.Country
}

// CountriesInUse lists the countries of enabled tenants (the default when
// none set one), for matching numbers carriers send in national format.
func CountriesInUse(db *gorm.DB) []Country {
	var rows []Tenant
	db.Select("id", "settings").Where("enabled = ?", true).Find(&rows)
	seen := map[string]bool{}
	for _, t := range rows {
		seen[CountryByCode(countryOf(t.Settings)).Code] = true
	}
	if len(seen) == 0 {
		seen[DefaultCountry] = true
	}
	codes := make([]string, 0, len(seen))
	for code := range seen {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	out := make([]Country, 0, len(codes))
	for _, code := range codes {
		out = append(out, CountryByCode(code))
	}
	return out
}

// RoutesToE164 moves routes written for North American dialling to the
// E.164 numbers translation now gives them, once, keeping what the carrier
// receives the same:
//   - "1" + 11 digits becomes "+1" + 11 digits, removing one more (the +);
//   - "011" + n digits becomes "+" + n-3 digits (at most 15), removing the
//   - and adding back the 011 the route used to keep.
//
// Other routes are left alone: national numbers no longer reach them, but
// short codes and 7-digit local numbers still do.
func RoutesToE164(db *gorm.DB) error {
	return RunOnce(db, "outbound_routes_e164_v1", func(tx *gorm.DB) error {
		var routes []DefaultOutboundRoute
		if err := tx.Where("dial_string = '' OR dial_string IS NULL").Find(&routes).Error; err != nil {
			return err
		}
		for i := range routes {
			r := &routes[i]
			up := map[string]interface{}{}
			switch {
			case r.DigitPrefix == "1" && r.DigitMin >= 11:
				up["digit_prefix"] = "+1"
				up["strip_digits"] = r.StripDigits + 1
			case r.DigitPrefix == "011":
				up["digit_prefix"] = "+"
				up["digit_min"] = max(r.DigitMin-3, 7)
				up["digit_max"] = min(max(r.DigitMax-3, 7), 15)
				if r.StripDigits >= 3 {
					up["strip_digits"] = r.StripDigits - 3 + 1
				} else {
					up["strip_digits"] = 1
					up["prepend_digits"] = r.PrependDigits + "011"[r.StripDigits:]
				}
			default:
				continue
			}
			if err := tx.Model(r).Updates(up).Error; err != nil {
				return err
			}
		}
		return nil
	})
}
