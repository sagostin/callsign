package models

import (
	"encoding/json"
	"errors"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func settingsDB(t *testing.T, name string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+name+"?mode=memory&cache=private"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&Tenant{}, &TenantProfile{}, &SettingValue{}, &AppMigration{},
		&Extension{}, &VoicemailBox{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func setVal(t *testing.T, db *gorm.DB, scope SettingScope, id uint, key string, v string, locked bool) error {
	t.Helper()
	return SetSettingValue(db, scope, id, ModuleVoicemail, key, SettingSet{Value: json.RawMessage(v), Locked: locked})
}

func TestSettingResolutionOrder(t *testing.T) {
	db := settingsDB(t, "setorder")
	plan := TenantProfile{Name: "Basic"}
	db.Create(&plan)
	tenant := Tenant{Name: "A", Domain: "a.test", ProfileID: &plan.ID}
	db.Create(&tenant)

	maxSecs := func(box VoicemailBox) int {
		box.TenantID = tenant.ID
		return VoicemailSettingsFor(db, &box).MaxMessageSecs
	}
	if got := maxSecs(VoicemailBox{}); got != 300 {
		t.Fatalf("default = %d, want 300", got)
	}
	if err := setVal(t, db, SettingScopeSystem, 0, SetVMMaxMessageSecs, "240", false); err != nil {
		t.Fatal(err)
	}
	if got := maxSecs(VoicemailBox{}); got != 240 {
		t.Fatalf("system = %d", got)
	}
	if err := setVal(t, db, SettingScopeProfile, plan.ID, SetVMMaxMessageSecs, "200", false); err != nil {
		t.Fatal(err)
	}
	if got := maxSecs(VoicemailBox{}); got != 200 {
		t.Fatalf("plan = %d", got)
	}
	if err := setVal(t, db, SettingScopeTenant, tenant.ID, SetVMMaxMessageSecs, "120", false); err != nil {
		t.Fatal(err)
	}
	if got := maxSecs(VoicemailBox{}); got != 120 {
		t.Fatalf("tenant = %d", got)
	}
	own := 60
	if got := maxSecs(VoicemailBox{MaxMessageSecs: &own}); got != 60 {
		t.Fatalf("mailbox = %d", got)
	}

	// The tenant's view says where its value and the inherited one come from.
	layers, _ := LoadSettingLayers(db, tenant.ID, nil)
	d, _ := LookupSetting(ModuleVoicemail, SetVMMaxMessageSecs)
	e := layers.Resolve(d, SettingScopeTenant)
	if e.Value != 120 || e.Source != "tenant" || e.Own != 120 || e.Inherited != 200 ||
		e.InheritedSource != "profile" || e.LockedBy != "" {
		t.Fatalf("tenant view = %+v", e)
	}
	// Clearing the tenant value falls back to the plan's, named.
	if err := setVal(t, db, SettingScopeTenant, tenant.ID, SetVMMaxMessageSecs, "null", false); err != nil {
		t.Fatal(err)
	}
	layers, _ = LoadSettingLayers(db, tenant.ID, nil)
	e = layers.Resolve(d, SettingScopeTenant)
	if e.Value != 200 || e.Source != "profile" || e.SourceName != "Basic" || e.Own != nil {
		t.Fatalf("after clear = %+v", e)
	}
}

func TestSettingLocks(t *testing.T) {
	db := settingsDB(t, "setlock")
	plan := TenantProfile{Name: "Basic"}
	db.Create(&plan)
	tenant := Tenant{Name: "A", Domain: "a.test", ProfileID: &plan.ID}
	db.Create(&tenant)

	if err := setVal(t, db, SettingScopeTenant, tenant.ID, SetVMMaxMessages, "500", false); err != nil {
		t.Fatal(err)
	}
	// The plan locks a lower cap: the tenant's value no longer applies and
	// can't be changed, and a mailbox's own value is ignored too.
	if err := setVal(t, db, SettingScopeProfile, plan.ID, SetVMMaxMessages, "20", true); err != nil {
		t.Fatal(err)
	}
	own := 999
	box := VoicemailBox{TenantID: tenant.ID, MaxMessages: &own}
	if got := VoicemailSettingsFor(db, &box).MaxMessages; got != 20 {
		t.Fatalf("locked plan value = %d, want 20", got)
	}
	if err := setVal(t, db, SettingScopeTenant, tenant.ID, SetVMMaxMessages, "30", false); !errors.Is(err, ErrSettingLocked) {
		t.Fatalf("tenant write under lock: %v", err)
	}
	// Clearing is still allowed, so a tenant can tidy up.
	if err := setVal(t, db, SettingScopeTenant, tenant.ID, SetVMMaxMessages, "null", false); err != nil {
		t.Fatalf("clear under lock: %v", err)
	}
	if _, _, err := CheckSettingWrite(db, ModuleVoicemail, SetVMMaxMessages, SettingScopeExtension, tenant.ID, nil,
		SettingSet{Value: json.RawMessage("10")}); !errors.Is(err, ErrSettingLocked) {
		t.Fatalf("mailbox write under lock: %v", err)
	}
	layers, _ := LoadSettingLayers(db, tenant.ID, nil)
	d, _ := LookupSetting(ModuleVoicemail, SetVMMaxMessages)
	if e := layers.Resolve(d, SettingScopeTenant); e.LockedBy != "profile" || e.Value != 20 {
		t.Fatalf("tenant view under lock = %+v", e)
	}
	// Tenants can't lock; a system lock wins over the plan's.
	if err := setVal(t, db, SettingScopeTenant, tenant.ID, SetVMMaxMessages, "5", true); !errors.Is(err, ErrSettingLockScope) {
		t.Fatalf("tenant lock: %v", err)
	}
	if err := setVal(t, db, SettingScopeSystem, 0, SetVMMaxMessages, "40", true); err != nil {
		t.Fatal(err)
	}
	if got := VoicemailSettingsFor(db, &box).MaxMessages; got != 40 {
		t.Fatalf("system lock = %d, want 40", got)
	}
	if err := setVal(t, db, SettingScopeProfile, plan.ID, SetVMMaxMessages, "25", true); !errors.Is(err, ErrSettingLocked) {
		t.Fatalf("plan write under system lock: %v", err)
	}
}

func TestSettingValidation(t *testing.T) {
	db := settingsDB(t, "setvalid")
	db.Create(&Tenant{Name: "A", Domain: "a.test"})
	var inv *SettingInvalidError
	for _, v := range []string{"5", "4000", "1.5", `"x"`, "true"} {
		if err := setVal(t, db, SettingScopeSystem, 0, SetVMMaxMessageSecs, v, false); !errors.As(err, &inv) {
			t.Fatalf("value %s: %v", v, err)
		}
	}
	if err := setVal(t, db, SettingScopeSystem, 0, SetVMEmailNotify, "1", false); !errors.As(err, &inv) {
		t.Fatalf("bool given a number: %v", err)
	}
	if err := setVal(t, db, SettingScopeSystem, 0, "nope", "1", false); !errors.Is(err, ErrUnknownSetting) {
		t.Fatalf("unknown: %v", err)
	}
	// PIN length is a tenant-wide rule: mailboxes can't set it.
	if _, _, err := CheckSettingWrite(db, ModuleVoicemail, SetVMPinMinLength, SettingScopeExtension, 1, nil,
		SettingSet{Value: json.RawMessage("2")}); !errors.Is(err, ErrSettingScope) {
		t.Fatalf("pin length on a mailbox: %v", err)
	}
	// A stored value that no longer fits falls back to the default.
	db.Create(&SettingValue{Scope: SettingScopeSystem, Module: ModuleVoicemail, Key: SetVMMaxMessageSecs, Value: "99999"})
	if got := VoicemailSettingsFor(db, &VoicemailBox{TenantID: 1}).MaxMessageSecs; got != 300 {
		t.Fatalf("out-of-range stored value = %d, want default", got)
	}
}

func TestVoicemailPINLength(t *testing.T) {
	db := settingsDB(t, "setpin")
	tenant := Tenant{Name: "A", Domain: "a.test"}
	db.Create(&tenant)
	if err := CheckVoicemailPIN(db, tenant.ID, "123"); err == nil {
		t.Fatal("3-digit PIN accepted with the default minimum of 4")
	}
	for _, pin := range []string{"", "1234"} {
		if err := CheckVoicemailPIN(db, tenant.ID, pin); err != nil {
			t.Fatalf("pin %q: %v", pin, err)
		}
	}
	if err := setVal(t, db, SettingScopeTenant, tenant.ID, SetVMPinMinLength, "6", false); err != nil {
		t.Fatal(err)
	}
	if err := CheckVoicemailPIN(db, tenant.ID, "1234"); err == nil {
		t.Fatal("4-digit PIN accepted with a minimum of 6")
	}
}

func TestRingTimeoutAndMigration(t *testing.T) {
	db := settingsDB(t, "setring")
	tenant := Tenant{Name: "A", Domain: "a.test"}
	db.Create(&tenant)
	thirty, custom, fifty, short := 30, 45, 50, 300
	db.Create(&Extension{TenantID: tenant.ID, Extension: "100", CallTimeout: &thirty})
	db.Create(&Extension{TenantID: tenant.ID, Extension: "101", CallTimeout: &custom})
	db.Create(&VoicemailBox{TenantID: tenant.ID, Extension: "100", MaxMessages: &fifty, MaxMessageSecs: &short})

	if err := MigrateInheritedSettings(db); err != nil {
		t.Fatal(err)
	}
	var e100, e101 Extension
	db.Where("extension = ?", "100").First(&e100)
	db.Where("extension = ?", "101").First(&e101)
	if e100.CallTimeout != nil || e101.CallTimeout == nil || *e101.CallTimeout != 45 {
		t.Fatalf("migrated ring times: %v %v", e100.CallTimeout, e101.CallTimeout)
	}
	var box VoicemailBox
	db.First(&box)
	if box.MaxMessages != nil || box.MaxMessageSecs != nil {
		t.Fatalf("migrated mailbox kept defaults: %+v", box)
	}

	if err := SetSettingValue(db, SettingScopeTenant, tenant.ID, SettingsCallHandling, SetCHRingTimeout,
		SettingSet{Value: json.RawMessage("20")}); err != nil {
		t.Fatal(err)
	}
	if got := RingTimeout(db, &e100); got != 20 {
		t.Fatalf("inherited ring time = %d, want 20", got)
	}
	if got := RingTimeout(db, &e101); got != 45 {
		t.Fatalf("own ring time = %d, want 45", got)
	}

	// The migration runs once: a later explicit 30 is kept.
	db.Model(&Extension{}).Where("id = ?", e100.ID).Update("call_timeout", 30)
	if err := MigrateInheritedSettings(db); err != nil {
		t.Fatal(err)
	}
	db.First(&e100, e100.ID)
	if e100.CallTimeout == nil || *e100.CallTimeout != 30 {
		t.Fatalf("second run changed data: %v", e100.CallTimeout)
	}
}
