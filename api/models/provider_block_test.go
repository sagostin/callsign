package models

import (
	"strings"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func providerBlockDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&CallBlock{}, &ProviderBlock{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func addProviderBlock(t *testing.T, db *gorm.DB, cb CallBlock) ProviderBlock {
	t.Helper()
	p := ProviderBlock{}
	cb.Enabled = true
	if err := p.Take(cb); err != nil {
		t.Fatalf("%+v: %v", cb, err)
	}
	if err := db.Create(&p).Error; err != nil {
		t.Fatal(err)
	}
	return p
}

// Looking a caller up must find what a tenant's rule for the same number
// matches in the dialplan, however the carrier writes it.
func TestCallerReadingsMatchTheDialplan(t *testing.T) {
	bases := []string{"4155550100", "5551234567", "2079460000", "4435550100", "612345678", "33123456", "0612345678", "312345678", "21234567", "478123456"}
	n, hits := 0, 0
	for _, c := range Countries {
		var callers []string
		for _, b := range bases {
			for _, pre := range []string{"", "+", "0", "1", "+1", c.ExitCode, c.ExitCode + "1", c.CallingCode, "+" + c.CallingCode, c.ExitCode + c.CallingCode, "0" + c.CallingCode} {
				callers = append(callers, pre+b)
			}
		}
		callers = append(callers, "", "0", "+", "anonymous", "1001", c.ExitCode)
		var rules []CallBlock
		for _, b := range bases {
			for _, cc := range []string{"1", "44", "33", c.CallingCode} {
				rules = append(rules, CallBlock{MatchType: BlockExact, Number: "+" + cc + strings.TrimPrefix(b, "0")},
					CallBlock{MatchType: BlockPrefix, Number: "+" + cc + b[:3]})
			}
		}
		rules = append(rules, CallBlock{MatchType: BlockAnonymous}, CallBlock{MatchType: BlockRegex, Number: `^\+?1415`})
		for _, r := range rules {
			for _, caller := range callers {
				n++
				want := matchCaller(r, c, caller)
				if want {
					hits++
				}
				if got := r.stopsCaller(caller, callerReadings(caller, c)); got != want {
					t.Fatalf("%s: %s rule %q, caller %q: %v, the dialplan says %v", c.Code, r.MatchType, r.Number, caller, got, want)
				}
			}
		}
	}
	if n < 10000 || hits < 1000 {
		t.Errorf("only %d cases, %d hits", n, hits)
	}
}

func TestProviderBlocks(t *testing.T) {
	db := providerBlockDB(t)
	us := CountryByCode("US")
	out := addProviderBlock(t, db, CallBlock{Number: "+1900*", Direction: BlockOutbound, Notes: "private"})
	in := addProviderBlock(t, db, CallBlock{Number: "+1 (415) 555-0100"})
	both := addProviderBlock(t, db, CallBlock{Number: "+442079460000", Direction: BlockBoth})

	for number, want := range map[string]uint{"+19005551234": out.ID, "19005551234": out.ID, "+442079460000": both.ID,
		"+14155550100": 0, "911": 0, "1900": 0} {
		b := CallBlockedTo(db, 7, number)
		if (b == nil) != (want == 0) || b != nil && (b.ID != want || !b.Provider) {
			t.Errorf("to %s: %+v, want %d", number, b, want)
		}
	}
	for caller, want := range map[string]uint{"4155550100": in.ID, "+14155550100": in.ID, "01114155550100": in.ID,
		"00442079460000": 0, "442079460000": both.ID, "+19005551234": 0, "": 0} {
		b := ProviderBlockFrom(db, us, caller)
		if (b == nil) != (want == 0) || b != nil && b.ID != want {
			t.Errorf("from %q: %+v, want %d", caller, b, want)
		}
	}

	// The provider's rule and a tenant's can have the same id.
	mine := CallBlock{TenantID: 7, Number: "+15550001111", MatchType: BlockExact, Direction: BlockOutbound, Enabled: true}
	db.Create(&mine)
	rule := CallBlockedTo(db, 7, "+19005551234")
	if mine.ID != out.ID || rule.Ref() == mine.Ref() {
		t.Fatalf("refs: %s %s", rule.Ref(), mine.Ref())
	}
	CountCallBlock(db, 7, rule.Ref(), time.Now())
	db.First(&out, out.ID)
	db.First(&mine, mine.ID)
	if out.Hits != 1 || out.LastHitAt == nil || mine.Hits != 0 {
		t.Errorf("counted: %+v %+v", out, mine)
	}
	if l := CallBlockByRef(db, 7, rule.Ref()).Label(); l != "numbers starting +1900 (on the provider's list)" {
		t.Errorf("label: %q", l)
	}
	if CallBlockByRef(db, 8, mine.Ref()) != nil || CallBlockByRef(db, 7, "p999") != nil || CallBlockByRef(db, 7, "x") != nil {
		t.Error("found a rule that isn't there")
	}
	db.Model(&out).Update("enabled", false)
	if CallBlockedTo(db, 7, "+19005551234") != nil {
		t.Error("a rule that's off still applies")
	}

	// No tenant's country says what a bare number is.
	for _, n := range []string{"4155550100", "900*", "", "+", "+1415x"} {
		if err := (&ProviderBlock{}).Take(CallBlock{Number: n}); err == nil {
			t.Errorf("%q taken", n)
		}
	}
}
