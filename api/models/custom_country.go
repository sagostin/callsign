package models

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"gorm.io/gorm"
)

// Countries a system admin adds, and emergency numbers they add to the
// built-in ones, so that nothing depends on a country being in Countries.

// CustomCountry is a country a system admin added. For a built-in one it
// holds only the emergency numbers added to it.
type CustomCountry struct {
	ID        uint      `json:"-" gorm:"primaryKey"`
	CreatedAt time.Time `json:"-"`
	UpdatedAt time.Time `json:"-"`

	Code        string `json:"code" gorm:"size:2;uniqueIndex;not null"` // ISO 3166 alpha-2
	Name        string `json:"name" gorm:"size:80"`
	CallingCode string `json:"calling_code" gorm:"size:3"`
	ExitCode    string `json:"exit_code" gorm:"size:5"`
	// TrunkPrefix is dialled before a national number and isn't part of it:
	// 0 in most of Europe, empty in many other places.
	TrunkPrefix string `json:"trunk_prefix" gorm:"size:3"`
	// MinDigits and MaxDigits are how long a national number is, without
	// the trunk prefix.
	MinDigits int    `json:"min_digits"`
	MaxDigits int    `json:"max_digits"`
	Example   string `json:"example" gorm:"size:16"`
	TimeZone  string `json:"time_zone" gorm:"size:64"`
	// RingLike is the built-in country whose ring callers hear, empty for
	// one second in five.
	RingLike string `json:"ring_like" gorm:"size:2"`
	// EmergencyNumbers are all of an added country's, or the extra ones of
	// a built-in country.
	EmergencyNumbers []string `json:"emergency_numbers" gorm:"serializer:json;type:text"`
}

var (
	countryCodeRE     = regexp.MustCompile(`^[A-Z]{2}$`)
	callingCodeRE     = regexp.MustCompile(`^[1-9]\d{0,2}$`)
	exitCodeRE        = regexp.MustCompile(`^\d{2,5}$`)
	trunkPrefixRE     = regexp.MustCompile(`^\d{0,3}$`)
	emergencyNumberRE = regexp.MustCompile(`^\d{2,6}$`)
	// trunkOf finds the digits a national format starts with that aren't
	// part of the number.
	trunkOf = regexp.MustCompile(`^\^?(\d+)\??\(`)
)

const maxEmergencyNumbers = 20

// BuiltInCountry reports whether code is one of Countries.
func BuiltInCountry(code string) bool {
	return slices.ContainsFunc(Countries, func(c Country) bool { return c.Code == code })
}

// Clean checks what was entered and puts it in the form it is stored in.
func (c *CustomCountry) Clean() error {
	c.Code = strings.ToUpper(strings.TrimSpace(c.Code))
	numbers := []string{}
	for _, n := range c.EmergencyNumbers {
		if n = strings.TrimSpace(n); n == "" || slices.Contains(numbers, n) {
			continue
		}
		if !emergencyNumberRE.MatchString(n) {
			return fmt.Errorf("%q can't be an emergency number: they have 2 to 6 digits", shorten(n))
		}
		numbers = append(numbers, n)
	}
	if len(numbers) > maxEmergencyNumbers {
		return fmt.Errorf("up to %d emergency numbers", maxEmergencyNumbers)
	}
	if BuiltInCountry(c.Code) {
		here := builtIn(c.Code).EmergencyNumbersDialled()
		numbers = slices.DeleteFunc(numbers, func(n string) bool { return slices.Contains(here, n) })
		*c = CustomCountry{ID: c.ID, CreatedAt: c.CreatedAt, Code: c.Code, EmergencyNumbers: numbers}
		return nil
	}
	c.EmergencyNumbers = numbers
	c.Name = strings.TrimSpace(c.Name)
	c.CallingCode = strings.TrimPrefix(strings.TrimSpace(c.CallingCode), "+")
	c.ExitCode, c.TrunkPrefix = strings.TrimSpace(c.ExitCode), strings.TrimSpace(c.TrunkPrefix)
	c.TimeZone, c.RingLike = strings.TrimSpace(c.TimeZone), strings.ToUpper(strings.TrimSpace(c.RingLike))
	c.Example = listPunct.Replace(strings.TrimSpace(c.Example))
	if c.CallingCode == "1" {
		// The North American plan is one for all of its countries.
		c.TrunkPrefix, c.MinDigits, c.MaxDigits = "", 10, 10
	}
	shortest := 5
	if c.TrunkPrefix == "" {
		shortest = 7 // shorter ones would take extensions' numbers
	}
	switch {
	case !countryCodeRE.MatchString(c.Code):
		return errors.New("the country's code is two letters, such as PT")
	case c.Name == "" || len(c.Name) > 80:
		return errors.New("enter the country's name")
	case !callingCodeRE.MatchString(c.CallingCode):
		return errors.New("the calling code is 1 to 3 digits, such as 351")
	case !exitCodeRE.MatchString(c.ExitCode):
		return errors.New("the international prefix is 2 to 5 digits, such as 00")
	case !trunkPrefixRE.MatchString(c.TrunkPrefix):
		return errors.New("the digits before a national number are at most 3, such as 0")
	case c.TrunkPrefix == c.ExitCode:
		return errors.New("the digits before a national number can't be the international prefix")
	case c.MinDigits < shortest:
		return fmt.Errorf("a national number needs at least %d digits here, so that it isn't taken for an extension", shortest)
	case c.MaxDigits < c.MinDigits:
		return errors.New("the longest national number can't be shorter than the shortest")
	case c.MaxDigits+len(c.CallingCode) > 15:
		return errors.New("with the calling code, a number has at most 15 digits")
	case len(numbers) == 0:
		return errors.New("enter at least one emergency number")
	case c.RingLike != "" && !BuiltInCountry(c.RingLike):
		return errors.New("pick one of the countries for the ring")
	}
	if _, err := time.LoadLocation(c.TimeZone); err != nil || c.TimeZone == "" || c.TimeZone == "Local" {
		return errors.New("pick a time zone")
	}
	country := c.country()
	for _, n := range numbers {
		if country.ToE164(n) != n {
			return fmt.Errorf("%s would be a national number by these settings, so it can't be an emergency number", n)
		}
	}
	// The example shows that the rest is right.
	national, ok := strings.CutPrefix(c.Example, "+"+c.CallingCode)
	if !ok {
		return fmt.Errorf("write the example number with +%s first", c.CallingCode)
	}
	if country.ToE164(c.TrunkPrefix+national) != c.Example {
		return fmt.Errorf("the example doesn't fit: %s%s isn't a national number by these settings", c.TrunkPrefix, national)
	}
	return nil
}

// country is what an added country decides.
func (c *CustomCountry) country() Country {
	least, most := c.MinDigits-1, c.MaxDigits-1
	national := fmt.Sprintf(`^%s([1-9]\d{%d,%d})$`, c.TrunkPrefix, least, most)
	if c.TrunkPrefix == "" {
		// Where nothing goes before them, numbers can start with a 0.
		national = fmt.Sprintf(`^([1-9]\d{%d,%d}|0[1-9]\d{%d,%d})$`, least, most, least-1, most-1)
	}
	out := Country{Code: c.Code, Name: c.Name, CallingCode: c.CallingCode, ExitCode: c.ExitCode, Example: c.Example,
		Ring: "%(1000,4000,425)", TimeZones: []string{c.TimeZone}, Emergency: c.EmergencyNumbers, National: national}
	if out.NANP() {
		out.National = nanpNational
	}
	if c.RingLike != "" {
		out.Ring = builtIn(c.RingLike).Ring
	}
	return out
}

// known are Countries with what the system admin added, once loaded.
var known atomic.Pointer[[]Country]

// KnownCountries are all the countries a tenant can be in.
func KnownCountries() []Country {
	if all := known.Load(); all != nil {
		return *all
	}
	return Countries
}

func builtIn(code string) Country {
	for _, c := range Countries {
		if c.Code == code {
			return c
		}
	}
	return Countries[0]
}

// LoadCountries reads what the system admin added. Call it at startup, and
// after a change.
func LoadCountries(db *gorm.DB) error {
	var rows []CustomCountry
	if err := db.Order("name").Find(&rows).Error; err != nil {
		return fmt.Errorf("load countries: %w", err)
	}
	all := slices.Clone(Countries)
	for i := range rows {
		r := &rows[i]
		at := slices.IndexFunc(all, func(c Country) bool { return c.Code == r.Code })
		if at < 0 {
			all = append(all, r.country())
			continue
		}
		// Added to the built-in ones, which can't be taken away.
		all[at].Emergency = slices.Clone(all[at].EmergencyNumbersDialled())
		for _, n := range r.EmergencyNumbers {
			if !slices.Contains(all[at].Emergency, n) {
				all[at].Emergency = append(all[at].Emergency, n)
			}
		}
	}
	known.Store(&all)
	return nil
}

// IsEmergency reports whether n is an emergency number for people in the
// country: one of EmergencyNumbers, which are for everyone, or its own.
func (c Country) IsEmergency(n string) bool {
	return IsEmergencyNumber(n) || slices.Contains(c.Emergency, strings.TrimPrefix(n, "+"))
}

// allEmergencyNumbers are EmergencyNumbers and the country's own.
func (c Country) allEmergencyNumbers() []string {
	out := slices.Clone(EmergencyNumbers)
	for _, n := range c.Emergency {
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// EmergencyExpression matches the country's emergency numbers in the
// dialplan.
func (c Country) EmergencyExpression() string {
	return "^(" + strings.Join(c.allEmergencyNumbers(), "|") + ")$"
}

// tenantEmergency is IsEmergency for a tenant, reading its country only when
// that could matter.
func tenantEmergency(db *gorm.DB, tenantID uint, n string) bool {
	if IsEmergencyNumber(n) {
		return true
	}
	return slices.ContainsFunc(KnownCountries(), func(c Country) bool { return c.IsEmergency(n) }) &&
		TenantCountry(db, tenantID).IsEmergency(n)
}

// CountryView is a country as a system admin sees it.
type CountryView struct {
	CustomCountry
	BuiltIn bool `json:"built_in"`
	// Standard are a built-in country's own emergency numbers.
	Standard []string `json:"standard_emergency_numbers"`
	Dialled  string   `json:"example_dialled"`
	Tenants  int      `json:"tenants"`
	// Clashes are added emergency numbers a tenant there uses for something
	// of its own, which may be what a call to them reaches.
	Clashes []string `json:"clashes"`
	Default bool     `json:"default"`
}

// CountryViews lists the countries, added ones first.
func CountryViews(db *gorm.DB) ([]CountryView, error) {
	var rows []CustomCountry
	if err := db.Order("name").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("load countries: %w", err)
	}
	var tenants []Tenant
	if err := db.Select("id", "name", "settings").Order("name").Find(&tenants).Error; err != nil {
		return nil, fmt.Errorf("load tenants: %w", err)
	}
	in := map[string][]Tenant{}
	for _, t := range tenants {
		code := CountryByCode(countryOf(t.Settings)).Code
		in[code] = append(in[code], t)
	}
	added := map[string]CustomCountry{}
	views := []CountryView{}
	for _, r := range rows {
		added[r.Code] = r
		if !BuiltInCountry(r.Code) {
			c := r.country()
			views = append(views, CountryView{CustomCountry: r, Standard: []string{}, Dialled: c.ExampleDialled()})
		}
	}
	for _, c := range Countries {
		v := CountryView{CustomCountry: CustomCountry{Code: c.Code, Name: c.Name, CallingCode: c.CallingCode, ExitCode: c.ExitCode,
			Example: c.Example, TimeZone: c.TimeZones[0], EmergencyNumbers: added[c.Code].EmergencyNumbers},
			BuiltIn: true, Standard: c.EmergencyNumbersDialled(), Dialled: c.ExampleDialled()}
		if v.EmergencyNumbers == nil {
			v.EmergencyNumbers = []string{}
		}
		views = append(views, v)
	}
	for i := range views {
		v := &views[i]
		v.Tenants, v.Clashes, v.Default = len(in[v.Code]), []string{}, v.Code == DefaultCountry
		v.Clashes = append(v.Clashes, numbersInUse(db, in[v.Code], v.EmergencyNumbers)...)
	}
	return views, nil
}

// numbersInUse says which numbers are something of the tenants' own.
func numbersInUse(db *gorm.DB, tenants []Tenant, numbers []string) []string {
	var out []string
	for _, t := range tenants {
		for _, n := range numbers {
			label := DialTargetLabel(db, t.ID, n)
			if label == "" {
				label = featureCodeLabel(db, t.ID, n)
			}
			if label != "" {
				out = append(out, fmt.Sprintf("%s is %s at %s", n, label, t.Name))
			}
		}
	}
	return out
}

// EmergencyNumberTaken says what a tenant in the country has at one of the
// numbers, "" if they are all free.
func EmergencyNumberTaken(db *gorm.DB, code string, numbers []string) (string, error) {
	if len(numbers) == 0 {
		return "", nil
	}
	var tenants []Tenant
	if err := db.Select("id", "name", "settings").Order("name").Find(&tenants).Error; err != nil {
		return "", fmt.Errorf("load tenants: %w", err)
	}
	tenants = slices.DeleteFunc(tenants, func(t Tenant) bool { return CountryByCode(countryOf(t.Settings)).Code != code })
	if used := numbersInUse(db, tenants, numbers); len(used) > 0 {
		return used[0], nil
	}
	return "", nil
}

// CountryUse says what still needs an added country, "" when nothing does.
func CountryUse(db *gorm.DB, code string) (string, error) {
	if code == DefaultCountry {
		return "it's the server's DEFAULT_COUNTRY", nil
	}
	var tenants []Tenant
	if err := db.Select("id", "name", "settings").Find(&tenants).Error; err != nil {
		return "", fmt.Errorf("load tenants: %w", err)
	}
	for _, t := range tenants {
		if countryOf(t.Settings) == code {
			return t.Name + " is there", nil
		}
	}
	var n int64
	if err := db.Model(&EmergencyRoute{}).Where("country = ?", code).Count(&n).Error; err != nil {
		return "", fmt.Errorf("load emergency routes: %w", err)
	}
	if n > 0 {
		return "it has an emergency route", nil
	}
	if err := db.Model(&NumberList{}).Where("country = ?", code).Count(&n).Error; err != nil {
		return "", fmt.Errorf("load number lists: %w", err)
	}
	if n > 0 {
		return "a number list is written for it", nil
	}
	return "", nil
}
