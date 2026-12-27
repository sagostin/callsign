package models

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParkSlots(t *testing.T) {
	db := settingsDB(t, "parkslots")
	if err := db.AutoMigrate(&ParkSlot{}, &Device{}, &DeviceLine{}, &ClientRegistration{}); err != nil {
		t.Fatal(err)
	}
	ten := Tenant{Name: "A", Domain: "a.test"}
	db.Create(&ten)
	db.Create(&Extension{TenantID: ten.ID, Extension: "1001", Enabled: true})

	first, err := ParkInSlot(db, ten.ID, "a.test", "", 0, 2, ParkedCall{UUID: "u1", ParkedBy: "1001", Self: true, ReturnSecs: 60})
	if err != nil || first.SlotNumber != 1 {
		t.Fatalf("first: %+v, %v", first, err)
	}
	if s, err := ParkInSlot(db, ten.ID, "a.test", "", 0, 2, ParkedCall{UUID: "u2"}); err != nil || s.SlotNumber != 2 {
		t.Fatalf("second: %+v, %v", s, err)
	}
	if _, err := ParkInSlot(db, ten.ID, "a.test", "", 0, 2, ParkedCall{UUID: "u3"}); !errors.Is(err, ErrNoFreeSlot) {
		t.Errorf("full lot: %v", err)
	}
	if _, err := ParkInSlot(db, ten.ID, "a.test", "", 2, 2, ParkedCall{UUID: "u3"}); !errors.Is(err, ErrNoFreeSlot) {
		t.Errorf("taken slot: %v", err)
	}
	// By number isn't limited, and another lot has its own numbers.
	if s, err := ParkInSlot(db, ten.ID, "a.test", "", 45, 2, ParkedCall{UUID: "u4"}); err != nil || s.SlotNumber != 45 {
		t.Errorf("by number: %+v, %v", s, err)
	}
	if s, err := ParkInSlot(db, ten.ID, "a.test", "sales", 0, 2, ParkedCall{UUID: "u5"}); err != nil || s.SlotNumber != 1 {
		t.Errorf("other lot: %+v, %v", s, err)
	}

	slot := func(n int) ParkSlot {
		s, err := GetSlotByNumber(db, ten.ID, n, "")
		if err != nil {
			t.Fatal(err)
		}
		return *s
	}
	// The parker's own leg isn't sent back; the caller who takes over is.
	if s := slot(1); s.ReturnAt != nil || s.ParkedBy != "1001" {
		t.Errorf("own leg: %+v", s)
	}
	if _, err := TakeOverSlot(db, ten.ID, "a.test", "default", 1, ParkedCall{UUID: "caller", CallerName: "Outbound Call", CallerNumber: "555"}); err != nil {
		t.Fatal(err)
	}
	s := slot(1)
	if s.CallUUID != "caller" || ReturnedCallName(&s) != "Park 1 555" || s.ParkedBy != "1001" || s.SelfParked || s.ReturnAt == nil || time.Until(*s.ReturnAt) > time.Minute {
		t.Errorf("taken over: %+v", s)
	}
	if FreeSlot(db, "u1") != nil || !slot(1).IsOccupied {
		t.Error("the leg that left emptied the caller's slot")
	}
	if FreeSlot(db, "caller") == nil || slot(1).IsOccupied || slot(1).ReturnAt != nil {
		t.Errorf("freed: %+v", slot(1))
	}

	for in, want := range map[string]string{"<sip:1001@a.test>": "1001", "sips:1001@10.0.0.1;x=y": "1001", "<sip:9999@a.test>": "", "": "", "1001": ""} {
		if got := Transferrer(db, ten.ID, in); got != want {
			t.Errorf("Transferrer(%q) = %q", in, got)
		}
	}
}

func TestValetLotTenant(t *testing.T) {
	db := settingsDB(t, "valetlot")
	a, b := Tenant{Name: "A", Domain: "a.test"}, Tenant{Name: "B", Domain: "a.test-east"}
	db.Create(&a)
	db.Create(&b)
	for lot, want := range map[string]string{"a.test": "a.test/default", "a.test-sales": "a.test/sales", "a.test-east": "a.test-east/default", "a.test-east-x": "a.test-east/x"} {
		ten, name, err := ValetLotTenant(db, lot)
		if err != nil || ten.Domain+"/"+name != want {
			t.Errorf("%s: %v %s %v", lot, ten, name, err)
		}
	}
	if _, _, err := ValetLotTenant(db, "a.testing"); err == nil {
		t.Error("a.testing found a tenant")
	}
}

func TestParkSettings(t *testing.T) {
	db := settingsDB(t, "parkset")
	plan := TenantProfile{Name: "P"}
	db.Create(&plan)
	ten := Tenant{Name: "A", Domain: "a.test", ProfileID: &plan.ID}
	db.Create(&ten)
	if got := ParkSettingsFor(db, ten.ID, 0); got != (ParkSettings{Slots: 10}) {
		t.Errorf("default: %+v", got)
	}
	set := func(scope SettingScope, id uint, v string, lock bool) {
		if err := SetSettingValue(db, scope, id, SettingsCallHandling, SetCHParkReturn, SettingSet{Value: json.RawMessage(v), Locked: lock}); err != nil {
			t.Fatal(err)
		}
	}
	set(SettingScopeProfile, plan.ID, "90", false)
	if got := ParkSettingsFor(db, ten.ID, 0).ReturnSecs; got != 90 {
		t.Errorf("plan: %d", got)
	}
	if got := ParkSettingsFor(db, ten.ID, 30).ReturnSecs; got != 30 {
		t.Errorf("code: %d", got)
	}
	set(SettingScopeProfile, plan.ID, "90", true)
	if got := ParkSettingsFor(db, ten.ID, 30).ReturnSecs; got != 90 {
		t.Errorf("locked: %d", got)
	}
}

func TestHoldMusicSetting(t *testing.T) {
	db := settingsDB(t, "holdmusic")
	old := MusicRoot
	MusicRoot = t.TempDir()
	defer func() { MusicRoot = old }()
	put := func(p string) string {
		p = filepath.Join(MusicRoot, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	ten, other := Tenant{Name: "A", Domain: "a.test"}, Tenant{Name: "B", Domain: "b.test"}
	db.Create(&ten)
	db.Create(&other)
	put("8000/jazz/a.wav")
	mine := put("tenants/1/8000/calm/a.wav")
	put("tenants/2/8000/a.wav")
	set := func(scope SettingScope, id uint, v string) error {
		return SetSettingValue(db, scope, id, SettingsCallHandling, SetCHHoldMusic, SettingSet{Value: json.RawMessage(`"` + v + `"`)})
	}
	if got := HoldMusic(db, ten.ID, nil); got != "local_stream://tenant_1_calm" {
		t.Errorf("automatic: %q", got)
	}
	if err := set(SettingScopeSystem, 0, "local_stream://default_jazz"); err != nil {
		t.Fatal(err)
	}
	if got := HoldMusic(db, ten.ID, nil); got != "local_stream://default_jazz" {
		t.Errorf("system: %q", got)
	}
	// Another tenant's music, a tenant's at the system level, anything else.
	var bad *SettingInvalidError
	for _, err := range []error{set(SettingScopeTenant, ten.ID, "local_stream://tenant_2"), set(SettingScopeSystem, 0, "local_stream://tenant_1_calm"),
		set(SettingScopeTenant, ten.ID, "${system(id)}"), set(SettingScopeTenant, ten.ID, "local_stream://nope")} {
		if !errors.As(err, &bad) {
			t.Errorf("allowed: %v", err)
		}
	}
	if err := set(SettingScopeTenant, ten.ID, "local_stream://tenant_1_calm"); err != nil {
		t.Fatal(err)
	}
	ext := &Extension{TenantID: ten.ID, HoldMusic: HoldMusicSilence}
	if got := HoldMusic(db, ten.ID, ext); got != HoldMusicSilence {
		t.Errorf("extension: %q", got)
	}
	ext.HoldMusic = "local_stream://tenant_2"
	if got := HoldMusic(db, ten.ID, ext); got == ext.HoldMusic {
		t.Error("an extension plays another tenant's music")
	}
	os.Remove(mine)
	if got := HoldMusic(db, ten.ID, nil); got != "" {
		t.Errorf("deleted music: %q", got)
	}
}
