package models

import (
	"errors"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func modulesDB(t *testing.T, name string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+name+"?mode=memory&cache=private"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&Tenant{}, &TenantProfile{}, &ModuleState{}, &FeatureCode{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func boolp(b bool) *bool { return &b }

func TestModuleResolution(t *testing.T) {
	db := modulesDB(t, "modres")
	profile := TenantProfile{Name: "Basic"}
	db.Create(&profile)
	tenant := Tenant{Name: "A", Domain: "a.test", ProfileID: &profile.ID}
	db.Create(&tenant)
	vm := ModuleVoicemail

	if !ModuleEnabled(db, tenant.ID, vm) {
		t.Fatal("voicemail should default to on")
	}
	if !ModuleEnabledForDomain(db, "a.test", vm) {
		t.Fatal("domain lookup should match")
	}

	// Tenant turns it off, then back to inherit.
	if err := SetTenantModule(db, tenant.ID, vm, boolp(false)); err != nil {
		t.Fatal(err)
	}
	if ModuleEnabled(db, tenant.ID, vm) {
		t.Fatal("tenant override off should win over the default")
	}
	// Writing the same key again updates rather than duplicating.
	if err := SetTenantModule(db, tenant.ID, vm, boolp(false)); err != nil {
		t.Fatal(err)
	}
	if err := SetTenantModule(db, tenant.ID, vm, nil); err != nil {
		t.Fatal(err)
	}
	if !ModuleEnabled(db, tenant.ID, vm) {
		t.Fatal("clearing the override should inherit the default")
	}

	// The plan excludes it: off, and the tenant can't turn it on.
	if err := SetProfileModule(db, profile.ID, vm, boolp(false)); err != nil {
		t.Fatal(err)
	}
	if ModuleEnabled(db, tenant.ID, vm) {
		t.Fatal("plan exclusion should turn it off")
	}
	if err := SetTenantModule(db, tenant.ID, vm, boolp(true)); !errors.Is(err, ErrModuleNotAllowed) {
		t.Fatalf("turning on an excluded module: err = %v", err)
	}
	st, _ := TenantModules(db, tenant.ID)
	if len(st) != len(Modules()) || st[0].Key != vm || st[0].AllowedByPlan || st[0].Source != ModuleSourceProfile {
		t.Fatalf("status = %+v", st)
	}

	// The plan includes it; the tenant can still opt out.
	SetProfileModule(db, profile.ID, vm, boolp(true))
	SetTenantModule(db, tenant.ID, vm, boolp(false))
	if ModuleEnabled(db, tenant.ID, vm) {
		t.Fatal("tenant may turn off a module the plan includes")
	}

	if err := SetTenantModule(db, tenant.ID, "nope", boolp(true)); !errors.Is(err, ErrUnknownModule) {
		t.Fatalf("unknown module: err = %v", err)
	}
	if !ModuleEnabled(db, tenant.ID, "nope") {
		t.Fatal("unknown modules are not gated")
	}
}

func TestVoicemailFunctionParams(t *testing.T) {
	check, _ := LookupFeatureFunction(FnVoicemailCheck)

	got, err := check.NormalizeParams(FeatureParams{})
	if err != nil || got["mailbox"] != "own" || got["pin"] != "always" {
		t.Fatalf("defaults = %v, %v", got, err)
	}
	if _, err := check.NormalizeParams(FeatureParams{"mailbox": "fixed"}); err == nil {
		t.Fatal("fixed mailbox without a number should fail")
	}
	got, err = check.NormalizeParams(FeatureParams{"mailbox": "ask", "fixed_mailbox": "101"})
	if err != nil || got["fixed_mailbox"] != "" {
		t.Fatalf("hidden param should be dropped: %v, %v", got, err)
	}
	if _, err := check.NormalizeParams(FeatureParams{"mailbox": "everyone"}); err == nil {
		t.Fatal("invalid enum should fail")
	}
	if _, err := check.NormalizeParams(FeatureParams{"surprise": "x"}); err == nil {
		t.Fatal("unknown param should fail")
	}

	// A deposit code reading the mailbox from the digits needs a capture.
	fc := FeatureCode{Code: "*4", Name: "x", Function: FnVoicemailDeposit}
	if err := fc.Validate(); err == nil {
		t.Fatal("deposit from_digits without a capture group should fail")
	}
	fc = FeatureCode{Code: "*4", CodeRegex: `^\*4(\d+)$`, Name: "x", Function: FnVoicemailDeposit, ActionData: "junk"}
	if err := fc.Validate(); err != nil {
		t.Fatal(err)
	}
	if fc.Action != FCActionVoicemail || fc.ActionData != "" {
		t.Fatalf("function should set action and clear action_data: %+v", fc)
	}
	if m := fc.MailboxFromCapture("*4101"); m != "101" {
		t.Fatalf("capture = %q", m)
	}
}

func TestMigrateVoicemailFeatureCodes(t *testing.T) {
	db := modulesDB(t, "vmmig")
	tid := uint(7)
	legacy := []FeatureCode{
		{TenantID: &tid, Code: "*97", Name: "own", Action: FCActionVoicemail, ActionData: "check_own"},
		{TenantID: &tid, Code: "*98", Name: "any", Action: FCActionVoicemail, ActionData: "check_any"},
		{TenantID: &tid, Code: "*96", Name: "box", Action: FCActionVoicemail, ActionData: "200"},
	}
	for i := range legacy {
		if err := db.Create(&legacy[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ { // idempotent
		if err := MigrateVoicemailFeatureCodes(db); err != nil {
			t.Fatal(err)
		}
	}
	var codes []FeatureCode
	db.Where("tenant_id = ?", tid).Order("code").Find(&codes)
	want := map[string]FeatureParams{
		"*96": {"mailbox": "fixed", "fixed_mailbox": "200"},
		"*97": {"mailbox": "own"},
		"*98": {"mailbox": "ask"},
		"*99": {"mailbox": "from_digits"},
	}
	if len(codes) != len(want) {
		t.Fatalf("got %d codes, want %d", len(codes), len(want))
	}
	for _, c := range codes {
		w := want[c.Code]
		for k, v := range w {
			if c.Params[k] != v {
				t.Errorf("%s: %s = %q, want %q (params %v)", c.Code, k, c.Params[k], v, c.Params)
			}
		}
		if c.Function == "" || c.ActionData != "" {
			t.Errorf("%s not migrated: %+v", c.Code, c)
		}
	}
}

func TestLegacyProfileFlags(t *testing.T) {
	db := modulesDB(t, "modlegacy")
	profile := TenantProfile{Name: "Basic"}
	db.Create(&profile)
	// The columns default to true; a plan that turns recording off.
	db.Model(&profile).Update("recording_enabled", false)
	tenant := Tenant{Name: "A", Domain: "a.test", ProfileID: &profile.ID}
	db.Create(&tenant)

	if ModuleEnabled(db, tenant.ID, ModuleRecording) {
		t.Fatal("a plan with recording_enabled=false turns the module off")
	}
	if !ModuleEnabled(db, tenant.ID, ModuleConference) {
		t.Fatal("other modules are unaffected")
	}
	// The plan's module setting wins over the column and keeps it in step.
	if err := SetProfileModule(db, profile.ID, ModuleRecording, boolp(true)); err != nil {
		t.Fatal(err)
	}
	if !ModuleEnabled(db, tenant.ID, ModuleRecording) {
		t.Fatal("explicit plan setting should turn it on")
	}
	if err := SetProfileModule(db, profile.ID, ModuleRecording, nil); err != nil {
		t.Fatal(err)
	}
	if !ModuleEnabled(db, tenant.ID, ModuleRecording) {
		t.Fatal("clearing the setting must not fall back to the old false column")
	}
	vals, _ := ProfileModules(db, profile.ID)
	if vals[ModuleRecording] != nil {
		t.Fatalf("cleared setting should read as inherit, got %v", *vals[ModuleRecording])
	}
}
