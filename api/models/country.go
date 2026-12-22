package models

import (
	"encoding/json"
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

// Country is how numbers are dialled in one country.
type Country struct {
	Code        string `json:"code"` // ISO 3166 alpha-2
	Name        string `json:"name"`
	CallingCode string `json:"calling_code"` // E.164 country code, no +
	ExitCode    string `json:"exit_code"`    // international prefix
	// National matches a number dialled in national format and captures
	// the national significant number, which follows +CallingCode.
	National string `json:"-"`
}

// DefaultCountry is used when a tenant has none set.
const DefaultCountry = "US"

// Countries are the countries a tenant can be in.
var Countries = []Country{
	{"US", "United States", "1", "011", `^1?([2-9]\d{2}[2-9]\d{6})$`},
	{"CA", "Canada", "1", "011", `^1?([2-9]\d{2}[2-9]\d{6})$`},
	{"MX", "Mexico", "52", "00", `^([1-9]\d{9})$`},
	{"GB", "United Kingdom", "44", "00", `^0([1-9]\d{8,9})$`},
	{"IE", "Ireland", "353", "00", `^0([1-9]\d{6,9})$`},
	{"FR", "France", "33", "00", `^0([1-9]\d{8})$`},
	{"DE", "Germany", "49", "00", `^0([1-9]\d{5,12})$`},
	{"NL", "Netherlands", "31", "00", `^0([1-9]\d{8})$`},
	{"BE", "Belgium", "32", "00", `^0([1-9]\d{7,8})$`},
	{"CH", "Switzerland", "41", "00", `^0([1-9]\d{8})$`},
	{"AT", "Austria", "43", "00", `^0([1-9]\d{3,12})$`},
	{"SE", "Sweden", "46", "00", `^0([1-9]\d{6,9})$`},
	{"DK", "Denmark", "45", "00", `^([2-9]\d{7})$`},
	{"NO", "Norway", "47", "00", `^([2-9]\d{7})$`},
	{"ES", "Spain", "34", "00", `^([6-9]\d{8})$`},
	{"IT", "Italy", "39", "00", `^(0\d{5,10}|3\d{8,9})$`},
	{"ZA", "South Africa", "27", "00", `^0([1-9]\d{8})$`},
	{"AU", "Australia", "61", "0011", `^0([2-478]\d{8})$`},
	{"NZ", "New Zealand", "64", "00", `^0([2-9]\d{6,9})$`},
}

// CountryByCode returns the country with that code, or the default.
func CountryByCode(code string) Country {
	code = strings.ToUpper(strings.TrimSpace(code))
	for _, c := range Countries {
		if c.Code == code {
			return c
		}
	}
	for _, c := range Countries {
		if c.Code == DefaultCountry {
			return c
		}
	}
	return Countries[0]
}

// KnownCountry reports whether code is one of Countries.
func KnownCountry(code string) bool {
	code = strings.ToUpper(strings.TrimSpace(code))
	for _, c := range Countries {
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
//     + and adding back the 011 the route used to keep.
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
