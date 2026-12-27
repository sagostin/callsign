package models

import (
	"encoding/json"
	"testing"
)

// Values that lived in columns move to the inherited settings without
// changing what anyone gets.
func TestMigrateRecordingDefaults(t *testing.T) {
	db := settingsDB(t, "setrecmig")
	if err := db.AutoMigrate(&FaxBox{}, &ExtensionProfile{}); err != nil {
		t.Fatal(err)
	}
	// The column is no longer in the model; databases from before have it.
	if err := db.Exec("ALTER TABLE tenant_profiles ADD COLUMN recording_retention integer DEFAULT 90").Error; err != nil {
		t.Fatal(err)
	}
	gold, basic := TenantProfile{Name: "Gold"}, TenantProfile{Name: "Basic"}
	db.Create(&gold)
	db.Create(&basic)
	db.Exec("UPDATE tenant_profiles SET recording_retention = 30 WHERE id = ?", gold.ID)
	onGold, onBasic := Tenant{Name: "A", Domain: "a.test", ProfileID: &gold.ID}, Tenant{Name: "B", Domain: "b.test", ProfileID: &basic.ID}
	db.Create(&onGold)
	db.Create(&onBasic)
	off, in := Extension{TenantID: onGold.ID, Extension: "100", RecordInbound: boolp(false), RecordOutbound: boolp(false)},
		Extension{TenantID: onGold.ID, Extension: "101", RecordInbound: boolp(true), RecordOutbound: boolp(false)}
	db.Create(&off)
	db.Create(&in)
	ninety, week := 90, 7
	std, short := FaxBox{TenantID: 1, Name: "std", DID: "1", RetentionDays: &ninety}, FaxBox{TenantID: 1, Name: "short", DID: "2", RetentionDays: &week}
	db.Create(&std)
	db.Create(&short)
	pOff, pOn := ExtensionProfile{TenantID: 1, Name: "off", Permissions: ExtensionPermissions{Outbound: true, Recording: boolp(false)}},
		ExtensionProfile{TenantID: 1, Name: "on", Permissions: ExtensionPermissions{Recording: boolp(true)}}
	db.Create(&pOff)
	db.Create(&pOn)

	if err := MigrateInheritedSettings(db); err != nil {
		t.Fatal(err)
	}
	if a, b := RecordingRetentionDays(db, onGold.ID), RecordingRetentionDays(db, onBasic.ID); a != 30 || b != 90 {
		t.Fatalf("recording retention %d %d, want 30 90", a, b)
	}
	if err := SetSettingValue(db, SettingScopeTenant, onGold.ID, ModuleRecording, SetRCRetention, SettingSet{Value: json.RawMessage("60")}); err != ErrSettingLocked {
		t.Fatalf("a tenant could change its plan's retention: %v", err)
	}
	var e1, e2 Extension
	db.First(&e1, off.ID)
	db.First(&e2, in.ID)
	if e1.RecordInbound != nil || e1.RecordOutbound != nil || !e2.RecordsReceived() || e2.RecordsMade() {
		t.Fatalf("recording: %v/%v %v/%v", e1.RecordInbound, e1.RecordOutbound, e2.RecordInbound, e2.RecordOutbound)
	}
	var b1, b2 FaxBox
	db.First(&b1, std.ID)
	db.First(&b2, short.ID)
	if b1.RetentionDays != nil || b2.RetentionDays == nil || *b2.RetentionDays != 7 {
		t.Fatalf("fax boxes: %v %v", b1.RetentionDays, b2.RetentionDays)
	}
	var p1, p2 ExtensionProfile
	db.First(&p1, pOff.ID)
	db.First(&p2, pOn.ID)
	if p1.Permissions.Recording != nil || !p1.Permissions.Outbound || p2.Permissions.Recording == nil || !*p2.Permissions.Recording {
		t.Fatalf("profiles: %+v %+v", p1.Permissions, p2.Permissions)
	}
}

// Who decides whether an extension is recorded: a locked value, then its
// profile, then itself, then the tenant.
func TestEffectiveRecording(t *testing.T) {
	db := settingsDB(t, "setrec")
	if err := db.AutoMigrate(&ExtensionProfile{}); err != nil {
		t.Fatal(err)
	}
	plan := TenantProfile{Name: "Gold"}
	db.Create(&plan)
	tenant := Tenant{Name: "A", Domain: "a.test", ProfileID: &plan.ID}
	db.Create(&tenant)
	always := ExtensionProfile{TenantID: tenant.ID, Name: "always", Permissions: ExtensionPermissions{Recording: boolp(true)}}
	silent := ExtensionProfile{TenantID: tenant.ID, Name: "silent"}
	db.Create(&always)
	db.Create(&silent)
	set := func(scope SettingScope, id uint, v string, locked bool) {
		t.Helper()
		if err := SetSettingValue(db, scope, id, ModuleRecording, SetRCAutomatic, SettingSet{Value: json.RawMessage(v), Locked: locked}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(what string, e Extension, want string, fixed bool) {
		t.Helper()
		e.TenantID = tenant.ID
		p := EffectivePermissionsOf(db, &e)
		if got := RecordingChoice(p.RecordInbound, p.RecordOutbound); got != want || p.RecordingFixed != fixed {
			t.Errorf("%s: %s fixed=%v, want %s fixed=%v", what, got, p.RecordingFixed, want, fixed)
		}
	}
	own := Extension{RecordInbound: boolp(false), RecordOutbound: boolp(true)}
	check("nothing set", Extension{}, RecordOff, false)
	set(SettingScopeTenant, tenant.ID, `"all"`, false)
	check("tenant", Extension{}, RecordAll, false)
	check("profile that doesn't say", Extension{ProfileID: &silent.ID}, RecordAll, false)
	check("own", own, RecordOutbound, false)
	own.ProfileID = &always.ID
	check("profile over own", own, RecordAll, true)
	set(SettingScopeProfile, plan.ID, `"off"`, true)
	check("locked plan over profile", own, RecordOff, true)
	if TenantRecordsReceived(db, tenant.ID) {
		t.Error("a locked plan value should beat the tenant's for ring groups too")
	}
}
