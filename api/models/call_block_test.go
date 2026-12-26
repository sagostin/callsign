package models

import (
	"regexp"
	"strings"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// matchCaller matches as CallerExpression does. Go has no lookahead, so
// numbers are matched form by form.
func matchCaller(b CallBlock, c Country, caller string) bool {
	if b.MatchType == BlockAnonymous || b.MatchType == BlockRegex {
		return regexp.MustCompile(b.CallerExpression(c)).MatchString(caller)
	}
	end := "$"
	if b.MatchType == BlockPrefix {
		end = ""
	}
	for _, f := range callerForms(strings.TrimPrefix(b.Number, "+"), end, c) {
		if f.national != "" && regexp.MustCompile("^(?:"+f.national+")").MatchString(caller) == f.not {
			continue
		}
		if regexp.MustCompile("^" + f.match).MatchString(caller) {
			return true
		}
	}
	return false
}

func TestCallBlockMatchesEveryCallerFormat(t *testing.T) {
	for _, tc := range []struct {
		country, typ, number string
		stored               string
		hit, miss            []string
	}{
		{"US", BlockExact, "(415) 555-0100", "+14155550100",
			[]string{"+14155550100", "14155550100", "4155550100", "01114155550100"},
			[]string{"+14155550101", "4155550", "+44155550100", "141555501001", ""}},
		{"US", BlockExact, "5551234567", "+15551234567", []string{"+15551234567", "5551234567"}, []string{"5551234568"}},
		{"US", BlockExact, "+1555*", "+1555", // a * makes it a prefix
			[]string{"+15551234567", "15551234567", "5551234567"},
			[]string{"+15561234567", "+5551912345678", "5551912345678", "4155551234"}},
		{"GB", BlockExact, "020 7946 0000", "+442079460000",
			[]string{"+442079460000", "442079460000", "02079460000", "00442079460000"},
			[]string{"02079460001", "2079460000"}},
		{"GB", BlockPrefix, "+4420", "+4420", []string{"02079460000", "+442079460000"}, []string{"01612345678", "20"}},
		{"US", BlockPrefix, "+44", "+44", []string{"+442079460000", "442079460000"}, []string{"4435550100", "+14435550100"}},
		{"US", BlockAnonymous, "ignored", "", []string{"anonymous", "Anonymous", "Restricted", "", "0000000000", "unknown"}, []string{"+14155550100", "1001"}},
		{"US", BlockRegex, `^\+?1900\d{7}$`, `^\+?1900\d{7}$`, []string{"19005551234"}, []string{"18005551234"}},
	} {
		b := CallBlock{Number: tc.number, MatchType: tc.typ}
		c := CountryByCode(tc.country)
		if err := b.Clean(c); err != nil {
			t.Errorf("%s %s: %v", tc.country, tc.number, err)
			continue
		}
		if b.Number != tc.stored {
			t.Errorf("%s: stored as %q, want %q", tc.number, b.Number, tc.stored)
		}
		expr := b.CallerExpression(c)
		for _, n := range tc.hit {
			if !matchCaller(b, c, n) {
				t.Errorf("%s %s should block a call from %q (%s)", tc.country, tc.number, n, expr)
			}
		}
		for _, n := range tc.miss {
			if matchCaller(b, c, n) {
				t.Errorf("%s %s shouldn't block a call from %q (%s)", tc.country, tc.number, n, expr)
			}
		}
	}
}

func TestCallBlockClean(t *testing.T) {
	for _, b := range []CallBlock{
		{Number: ""},
		{Number: "*"},
		{Number: "not a number"},
		{Number: "555*"}, // which country?
		{Number: "+1555", MatchType: "sometimes"},
		{Number: "+15551234567", Action: "voicemail"},
		{Number: "+15551234567", Direction: "sideways"},
		{Number: "(", MatchType: BlockRegex},
		{MatchType: BlockRegex},
		{MatchType: BlockAnonymous, Direction: BlockBoth},
	} {
		if err := b.Clean(CountryByCode("US")); err == nil {
			t.Errorf("%+v should be refused", b)
		}
	}
}

func TestCallBlockedTo(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&CallBlock{}); err != nil {
		t.Fatal(err)
	}
	for _, b := range []CallBlock{
		{Number: "+1900", MatchType: BlockPrefix, Direction: BlockOutbound},
		{Number: "+14155550100", MatchType: BlockExact, Direction: BlockBoth},
		{Number: "+14155550199", MatchType: BlockExact, Direction: BlockInbound},
		{Number: "9", MatchType: BlockRegex, Direction: BlockOutbound},
	} {
		b.TenantID, b.Enabled, b.Action = 1, true, "reject"
		if err := db.Create(&b).Error; err != nil {
			t.Fatal(err)
		}
	}
	for number, blocked := range map[string]bool{
		"+19005551234": true, "+14155550100": true,
		"+14155550188": false, // no rule
		"911":          false, // the pattern 9 must never stop emergency calls
		"1009":         false, // or extensions
	} {
		if got := CallBlockedTo(db, 1, number) != nil; got != blocked {
			t.Errorf("%s: blocked %v, want %v", number, got, blocked)
		}
	}
	if CallBlockedTo(db, 2, "+19005551234") != nil {
		t.Error("another tenant's rule applied")
	}
}
