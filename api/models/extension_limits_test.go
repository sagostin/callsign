package models

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestExtensionLimits(t *testing.T) {
	db := lineDB(t)
	if err := db.AutoMigrate(&ExtensionProfile{}); err != nil {
		t.Fatal(err)
	}
	n := func(v int) *int { return &v }
	profile := ExtensionProfile{TenantID: 1, Name: "Rooms", MaxCalls: n(2), MaxPhones: n(1)}
	db.Create(&profile)
	for _, c := range []struct {
		own           *int
		profile       *uint
		calls, phones int
	}{
		{nil, nil, 0, 0},
		{nil, &profile.ID, 2, 1},
		{n(4), &profile.ID, 4, 1},
		{n(0), &profile.ID, 0, 1}, // no limit, whatever the profile says
	} {
		ext := WithProfile(db, &Extension{ID: 7, TenantID: 1, Extension: "1001", MaxCalls: c.own, ProfileID: c.profile})
		if got := ExtensionLimit(ext.MaxCalls); got != c.calls {
			t.Errorf("%d calls, want %d", got, c.calls)
		}
		if got := ExtensionLimit(ext.MaxPhones); got != c.phones {
			t.Errorf("%d phones, want %d", got, c.phones)
		}
	}

	if CallLimitVars(&Extension{ID: 7, TenantID: 1}) != nil {
		t.Error("a limit where there is none")
	}
	leg := LegVars(db, &Extension{ID: 7, TenantID: 1, Extension: "1001", MaxCalls: n(3)}, "a.test")
	dial := UsersDialString("1001", "a.test", []string{"1001"}, leg)
	if SafeExpansion(dial) != dial || !strings.Contains(dial, "limit_usage(hash callsign_calls 1_7)} >= 3 ") {
		t.Errorf("dial string: %s", dial)
	}
	for in, ok := range map[string]bool{"null": true, "0": true, "1000": true, "-1": false, "1001": false, "1.5": false, `"2"`: false} {
		if _, err := ReadExtensionLimit(json.RawMessage(in), "x"); (err == nil) != ok {
			t.Errorf("%s: %v", in, err)
		}
	}
}

// Several phones may share an extension, unless a profile says otherwise.
func TestMigrateSeveralPhones(t *testing.T) {
	db := lineDB(t)
	if err := db.AutoMigrate(&SIPProfile{}, &SIPProfileSetting{}, &AppMigration{}); err != nil {
		t.Fatal(err)
	}
	made := func(name, usage string) uuid.UUID {
		p := SIPProfile{ProfileName: name, UsageType: usage}
		if err := db.Create(&p).Error; err != nil {
			t.Fatal(err)
		}
		return p.UUID
	}
	phones, set, trunks := made("internal", "internal"), made("own", "mixed"), made("external", "trunks")
	db.Create(&SIPProfileSetting{SIPProfileUUID: set, SettingName: "multiple-registrations", SettingValue: "call-id", Enabled: true})
	for range 2 {
		if err := MigrateSeveralPhones(db); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[uuid.UUID]string{phones: "contact", set: "call-id", trunks: ""} {
		var got []SIPProfileSetting
		db.Where(&SIPProfileSetting{SIPProfileUUID: id, SettingName: "multiple-registrations"}).Find(&got)
		if want == "" && len(got) > 0 || want != "" && (len(got) != 1 || got[0].SettingValue != want) {
			t.Errorf("want %q: %+v", want, got)
		}
	}
}

// Emergency calls are counted but never refused; star codes aren't looked at.
func TestCallLimitGuard(t *testing.T) {
	guard := CallLimitGuard(CountryByCode("US"))
	emergency, others, _ := strings.Cut(guard, "<anti-action")
	if !strings.Contains(emergency, "911") || !strings.Contains(emergency, "} -1\"/>") || strings.Contains(emergency, "hangup") {
		t.Errorf("emergency calls: %s", emergency)
	}
	if !strings.Contains(others, "hangup:USER_BUSY") || !strings.Contains(guard, `expression="^[^*#]"`) {
		t.Errorf("guard: %s", guard)
	}
}
