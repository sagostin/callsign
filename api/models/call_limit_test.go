package models

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"gorm.io/gorm"
)

func limitsDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, _ := conditionsDB(t,
		DefaultOutboundRoute{Name: "sos", DigitPrefix: "911", DigitMin: 3, DigitMax: 3, TollAllow: TollEmergency},
		DefaultOutboundRoute{Name: "premium", DigitPrefix: "+1900", DigitMin: 11, DigitMax: 11, TollAllow: "premium"},
		DefaultOutboundRoute{Name: "world", DigitPrefix: "+", DigitMin: 7, DigitMax: 15})
	if err := db.AutoMigrate(&AppMigration{}, &CallLimit{}, &ProviderCallLimit{}, &OutsideCall{}, &CallLimitHit{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func place(t *testing.T, db *gorm.DB, ext, number string, abroad bool, at time.Time, seconds int) []CallLimitHit {
	t.Helper()
	var n int64
	db.Model(&OutsideCall{}).Count(&n)
	c := OutsideCall{TenantID: 1, CallID: fmt.Sprint("c", n), LegID: fmt.Sprint("l", n), Number: number, Extension: ext, Abroad: abroad, StartedAt: at, Seconds: seconds}
	if seconds > 0 {
		end := at.Add(time.Duration(seconds) * time.Second)
		c.AnsweredAt, c.EndedAt = &at, &end
	}
	if err := db.Create(&c).Error; err != nil {
		t.Fatal(err)
	}
	hits, err := NoteLimits(db, &c, at)
	if err != nil {
		t.Fatal(err)
	}
	return hits
}

func TestAbroad(t *testing.T) {
	us, gb := CountryByCode("US"), CountryByCode("GB")
	for _, c := range []struct {
		country Country
		number  string
		want    bool
	}{
		{us, "+14155550100", false}, {us, "+16045550100", false}, {us, "+17875550100", false}, {us, "+18005550100", false},
		{us, "+18765550100", true}, {us, "+18095550100", true}, {us, "+19005550100", true}, {us, "+442079460958", true},
		{gb, "+442079460958", false}, {gb, "+14155550100", true},
	} {
		if got := c.country.Abroad(c.number); got != c.want {
			t.Errorf("%s from %s: %v", c.number, c.country.Code, got)
		}
	}
}

func TestCallLimitStops(t *testing.T) {
	db := limitsDB(t)
	now := time.Now()
	db.Create(&CallLimit{TenantID: 1, LimitRule: LimitRule{Who: LimitExtension, Kind: TollInternational, Period: LimitHour, Calls: 3, Action: LimitStop, Enabled: true}})
	try := func(ext, number string) error {
		_, err := PickRoute(db, 1, RouteCall{Number: number, Extension: ext, At: now})
		return err
	}
	for i := range 3 {
		if err := try("1001", "+442079460958"); err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
		if hits := place(t, db, "1001", "+442079460958", true, now, 0); (len(hits) == 1) != (i == 2) {
			t.Fatalf("call %d: %+v", i, hits)
		}
	}
	if err := try("1001", "+18765550100"); !errors.Is(err, ErrCallLimit) || !errors.Is(err, ErrNumberBarred) {
		t.Error("Jamaica counts as abroad:", err)
	}
	trial, _ := TryRoute(db, 1, RouteCall{Number: "+442079460958", Extension: "1001", At: now})
	if trial.Reason != "The call limit of 3 international calls in an hour is reached" {
		t.Errorf("%q", trial.Reason)
	}
	for _, ok := range [][2]string{{"1001", "911"}, {"1001", "+14155550100"}, {"1002", "+442079460958"}, {"", "+442079460958"}} {
		if err := try(ok[0], ok[1]); err != nil {
			t.Errorf("%v: %v", ok, err)
		}
	}
	// An hour later there's room, and reaching it again is news.
	now = now.Add(61 * time.Minute)
	if err := try("1001", "+442079460958"); err != nil {
		t.Error(err)
	}
	place(t, db, "1001", "+44207", true, now, 0)
	place(t, db, "1001", "+44207", true, now, 0)
	hits := place(t, db, "1001", "+44207", true, now, 0)
	if len(hits) != 1 {
		t.Fatalf("%+v", hits)
	}
	// Allowed again: the count starts over.
	now = now.Add(time.Minute)
	db.Model(&hits[0]).Update("cleared_at", now)
	if err := try("1001", "+442079460958"); err != nil {
		t.Error(err)
	}
}

func TestCallLimitMinutesAndWarnings(t *testing.T) {
	db := limitsDB(t)
	now := time.Now()
	db.Create(&CallLimit{TenantID: 1, LimitRule: LimitRule{Who: LimitTenant, Period: LimitDay, Minutes: 10, Action: LimitWarn, Enabled: true}})
	place(t, db, "1001", "+14155550100", false, now.Add(-time.Hour), 5*60)
	answered := now.Add(-6 * time.Minute) // going on
	db.Create(&OutsideCall{TenantID: 1, CallID: "on", LegID: "on", Number: "+1", StartedAt: answered, AnsweredAt: &answered})
	hits, err := NoteLimits(db, &OutsideCall{TenantID: 1, Number: "+1"}, now)
	if err != nil || len(hits) != 1 || hits[0].Minutes != 11 || hits[0].Extension != "" {
		t.Fatalf("%v %+v", err, hits)
	}
	if _, err := PickRoute(db, 1, RouteCall{Number: "+14155550100"}); err != nil {
		t.Error("a warning stops nothing:", err)
	}
	if hits, _ := NoteLimits(db, &OutsideCall{TenantID: 1, Number: "+1"}, now.Add(time.Minute)); len(hits) != 0 {
		t.Error("told twice")
	}
	db.Model(&CallLimit{}).Where("1 = 1").Update("action", LimitStop)
	if hits, _ := NoteLimits(db, &OutsideCall{TenantID: 1, Number: "+1"}, now.Add(time.Minute)); len(hits) != 1 {
		t.Error("a limit that now stops calls is news")
	}
	if _, err := PickRoute(db, 1, RouteCall{Number: "+14155550100"}); !errors.Is(err, ErrCallLimit) {
		t.Error(err)
	}
	if _, err := PickRoute(db, 1, RouteCall{Number: "+18005550100"}); err != nil {
		t.Error("toll-free:", err)
	}
}

func TestClosestProviderLimitCounts(t *testing.T) {
	db := limitsDB(t)
	one, two, plan := uint(1), uint(2), uint(7)
	db.Model(&Tenant{}).Where("id = 1").Update("profile_id", plan)
	rule := func(calls int, period string) LimitRule {
		return LimitRule{Who: LimitExtension, Period: period, Calls: calls, Action: LimitStop, Enabled: true}
	}
	texts := func() (s []int) {
		l, err := ProviderLimitsOn(db, 1)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range l {
			s = append(s, x.Calls)
		}
		return s
	}
	db.Create(&ProviderCallLimit{LimitRule: rule(5, LimitHour)})
	db.Create(&ProviderCallLimit{LimitRule: rule(50, LimitDay)})
	db.Create(&ProviderCallLimit{OnlyTenant: &two, LimitRule: rule(1, LimitHour)})
	if s := fmt.Sprint(texts()); s != "[5 50]" {
		t.Error(s)
	}
	db.Create(&ProviderCallLimit{OnlyPlan: &plan, LimitRule: rule(9, LimitHour)})
	if s := fmt.Sprint(texts()); s != "[9 50]" {
		t.Error(s)
	}
	db.Create(&ProviderCallLimit{OnlyTenant: &one, LimitRule: rule(0, LimitHour)})
	if s := fmt.Sprint(texts()); s != "[50]" {
		t.Error("one that limits nothing lifts the wider one:", s)
	}
}

func TestCallCountries(t *testing.T) {
	db := limitsDB(t)
	list, err := CleanCallCountries([]string{" 44", "+1 (876)", "+44", ""})
	if err != nil || fmt.Sprint(list) != "[+44 +1876]" {
		t.Fatal(list, err)
	}
	if _, err := CleanCallCountries([]string{"UK"}); err == nil {
		t.Error("UK isn't a code")
	}
	db.Model(&Tenant{}).Where("id = 1").Select("CallCountries").Updates(&Tenant{CallCountries: list})
	for number, want := range map[string]bool{"+442079460958": true, "+18765550100": true, "+18095550100": false, "+33142685300": false, "+14155550100": true, "911": true} {
		_, err := PickRoute(db, 1, RouteCall{Number: number})
		if want != (err == nil) || !want && !errors.Is(err, ErrCountryOff) {
			t.Errorf("%s: %v", number, err)
		}
	}
}

func TestCallCountriesFromEurope(t *testing.T) {
	db := limitsDB(t)
	db.Model(&Tenant{}).Where("id = 1").Select("Settings", "CallCountries").Updates(&Tenant{Settings: `{"country":"GB"}`, CallCountries: []string{"+1"}})
	for number, want := range map[string]bool{"+14155550100": true, "+18765550100": false, "+19005550100": false, "+442079460958": true} {
		if _, err := PickRoute(db, 1, RouteCall{Number: number}); want != (err == nil) {
			t.Errorf("%s: %v", number, err)
		}
	}
}

func TestOutsideMark(t *testing.T) {
	pick := OutboundPick{Number: "+442079460958", Country: CountryByCode("US")}
	vars := pick.CarrierVars("a=1", 3, "10,01]")
	if vars != "a=1,callsign_outside=3;1001;+442079460958;international;true" {
		t.Error(vars)
	}
	c, ok := ReadOutsideMark(vars[len("a=1,callsign_outside="):])
	if !ok || c.TenantID != 3 || c.Extension != "1001" || c.Number != "+442079460958" || !c.Abroad {
		t.Errorf("%+v", c)
	}
	pick.Emergency = true
	if vars := pick.CarrierVars("a=1", 3, "1001"); vars != "a=1" {
		t.Error("emergency calls aren't counted:", vars)
	}
}

func TestSeedCallLimitsOnce(t *testing.T) {
	db := limitsDB(t)
	for range 2 {
		if err := SeedCallLimits(db); err != nil {
			t.Fatal(err)
		}
		db.Where("who = ?", LimitTenant).Delete(&ProviderCallLimit{})
	}
	var all []ProviderCallLimit
	if db.Find(&all); len(all) != 1 || all[0].Action != LimitWarn {
		t.Errorf("one that was deleted stays away: %+v", all)
	}
}
