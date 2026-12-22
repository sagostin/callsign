package models

import (
	"regexp"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestTollAllowFor(t *testing.T) {
	for _, c := range []struct {
		out, intl bool
		want      string
	}{{false, false, "none"}, {false, true, "none"}, {true, false, TollNoInternational}, {true, true, ""}} {
		if got := TollAllowFor(c.out, c.intl); got != c.want {
			t.Errorf("TollAllowFor(%v,%v)=%q want %q", c.out, c.intl, got, c.want)
		}
	}
}

func TestTollAllowed(t *testing.T) {
	for _, c := range []struct {
		caller, route string
		emergency     bool
		want          bool
	}{
		{"", "international", false, true},
		{"none", "local", false, false},
		{"none", "", false, false},
		{"none", "emergency", false, true},
		{"none", "local", true, true},
		{TollNoInternational, "international", false, false},
		{TollNoInternational, "domestic", false, true},
		{TollNoInternational, "", false, true},
		{"local, all", "international", false, true},
	} {
		if got := TollAllowed(c.caller, c.route, c.emergency); got != c.want {
			t.Errorf("TollAllowed(%q,%q,%v)=%v want %v", c.caller, c.route, c.emergency, got, c.want)
		}
	}
}

// The dialplan's per-route regex must agree with TollAllowed. FreeSWITCH
// uses PCRE; these patterns avoid lookahead except the "none" one.
func TestTollAllowConditionMatchesTollAllowed(t *testing.T) {
	for _, route := range []string{"local", "domestic", "international"} {
		re := regexp.MustCompile(TollAllowCondition(route, false))
		for _, caller := range []string{"", "local", "local,domestic", TollNoInternational, "local,international", "all"} {
			if re.MatchString(caller) != TollAllowed(caller, route, false) {
				t.Errorf("route %s caller %q: regex %v, TollAllowed %v", route, caller, re.MatchString(caller), TollAllowed(caller, route, false))
			}
		}
	}
	if TollAllowCondition("international", true) != "" || TollAllowCondition("emergency", false) != "" {
		t.Error("emergency routes need no condition")
	}
}

func TestNumberBarred(t *testing.T) {
	for _, c := range []struct {
		toll, dest string
		want       bool
	}{
		{"", "011442071234567", false},
		{"none", "911", false},
		{"none", "1002", false},
		{"none", "5551234", true},
		{"none", "+15551234567", true},
		{TollNoInternational, "15551234567", false},
		{TollNoInternational, "+15551234567", false},
		{TollNoInternational, "011442071234567", true},
		{TollNoInternational, "00442071234567", true},
		{TollNoInternational, "+442071234567", true},
		{"local,international", "011442071234567", false},
	} {
		if got := NumberBarred(c.toll, c.dest); got != c.want {
			t.Errorf("NumberBarred(%q,%q)=%v want %v", c.toll, c.dest, got, c.want)
		}
	}
}

func TestOutboundRouteClass(t *testing.T) {
	for _, c := range []struct {
		r    DefaultOutboundRoute
		want string
	}{
		{DefaultOutboundRoute{DigitPrefix: "011", DigitMin: 10, DigitMax: 20}, TollInternational},
		{DefaultOutboundRoute{DigitPrefix: "911", DigitMin: 3, DigitMax: 3}, TollEmergency},
		{DefaultOutboundRoute{DigitPrefix: "1", DigitMin: 11, DigitMax: 11}, "domestic"},
		{DefaultOutboundRoute{DigitMin: 7, DigitMax: 11}, "local"},
	} {
		if got := OutboundRouteClass(&c.r); got != c.want {
			t.Errorf("%+v: %q want %q", c.r, got, c.want)
		}
	}
}

func TestEffectivePermissionsOf(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&ExtensionProfile{}, &Extension{}); err != nil {
		t.Fatal(err)
	}
	p := ExtensionProfile{TenantID: 1, Name: "Lobby", Permissions: ExtensionPermissions{Outbound: true, Recording: true}}
	if err := db.Create(&p).Error; err != nil {
		t.Fatal(err)
	}

	own := Extension{TollAllow: "none", PortalDisabled: true}
	if e := EffectivePermissionsOf(db, &own); e.TollAllow != "none" || e.Portal || e.Source != "extension" {
		t.Fatalf("own settings: %+v", e)
	}
	withProfile := Extension{ProfileID: &p.ID, TollAllow: ""}
	e := EffectivePermissionsOf(db, &withProfile)
	if e.TollAllow != TollNoInternational || e.Portal || !e.RecordInbound || e.Source != "profile" {
		t.Fatalf("profile: %+v", e)
	}
	if r := WithEffectiveRecording(db, &withProfile); !r.RecordInbound || !r.RecordOutbound || withProfile.RecordInbound {
		t.Fatalf("recording override should copy: %+v", r)
	}
}
