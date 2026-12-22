package models

import (
	"strings"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func setupDB(t *testing.T, name string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+name+"?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	return db
}

func hasErr(errs []SetupError, field, contains string) bool {
	for _, e := range errs {
		if e.Field == field && strings.Contains(e.Message, contains) {
			return true
		}
	}
	return false
}

func smallOffice() TenantSetupSpec {
	s := TenantSetupSpec{Name: "Acme", Domain: "acme.test", Timezone: "America/Vancouver", Template: SetupTemplateSmallOffice,
		Numbers: []string{"(604) 555-0100", "16045550100"}}
	s.Extensions.Start, s.Extensions.Count, s.Extensions.Voicemail = "101", 3, true
	return s
}

func TestTenantSetupValidation(t *testing.T) {
	db := setupDB(t, "setupvalid")
	db.Create(&Tenant{Name: "Old", Domain: "taken.test"})
	db.Create(&Destination{TenantID: 1, DestinationNumber: "+16045550199"})
	db.Create(&User{Username: "boss", Email: "boss@x.test"})
	tiny := TenantProfile{Name: "Tiny", MaxExtensions: 2, MaxVoicemailBoxes: 2, MaxRingGroups: -1, MaxUsers: -1}
	db.Create(&tiny)
	noRec := TenantProfile{Name: "NoRec", MaxExtensions: -1, MaxVoicemailBoxes: -1, MaxRingGroups: -1, MaxUsers: -1}
	db.Create(&noRec)
	off := false
	if err := SetProfileModule(db, noRec.ID, ModuleRecording, &off); err != nil {
		t.Fatal(err)
	}

	on := true
	spec := TenantSetupSpec{Name: " ", Domain: "Taken.Test", Timezone: "Mars/Base", Template: "hotel",
		Numbers: []string{"12", "+1 604 555 0199"}, ProfileID: &noRec.ID,
		Modules: map[ModuleKey]*bool{ModuleRecording: &on, "teleport": &on}}
	spec.Extensions.Start, spec.Extensions.Count = "9998", 5
	spec.Admin = &struct {
		Username string `json:"username"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}{"boss", "nope", "short"}
	_, errs := PlanTenantSetup(db, spec)
	for _, want := range [][2]string{
		{"name", "Enter a name"},
		{"domain", "already uses taken.test"},
		{"timezone", "Unknown time zone"},
		{"template", "Unknown template"},
		{"extensions.count", "run past 4 digits"},
		{"numbers", "isn't a phone number"},
		{"numbers", "+16045550199 already belongs"},
		{"modules", "Call recording isn't included in the plan"},
		{"modules", "Unknown module"},
		{"admin.username", "taken"},
		{"admin.email", "Enter an email"},
		{"admin.password", "at least 8"},
	} {
		if !hasErr(errs, want[0], want[1]) {
			t.Errorf("missing error %s: %q in %+v", want[0], want[1], errs)
		}
	}

	// Plan limits
	s := smallOffice()
	s.ProfileID = &tiny.ID
	_, errs = PlanTenantSetup(db, s)
	if !hasErr(errs, "extensions.count", "allows 2 extensions") || !hasErr(errs, "extensions.voicemail", "plan allows 2") {
		t.Errorf("limit errors missing: %+v", errs)
	}

	// Numbers need a destination.
	s = TenantSetupSpec{Name: "A", Domain: "a.test", Timezone: "UTC", Numbers: []string{"6045550123"}}
	if _, errs = PlanTenantSetup(db, s); !hasErr(errs, "numbers", "create at least one extension") {
		t.Errorf("numbers without extensions accepted: %+v", errs)
	}
}

func TestTenantSetupSmallOffice(t *testing.T) {
	db := setupDB(t, "setupoffice")
	spec := smallOffice()
	off := false
	spec.Modules = map[ModuleKey]*bool{ModuleFax: &off}
	spec.Extensions.Start = "5999" // the ring group must skip 6000 and 6001
	spec.Admin = &struct {
		Username string `json:"username"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}{"acmeadmin", "admin@acme.test", "correct horse"}

	plan, errs := PlanTenantSetup(db, spec)
	if len(errs) > 0 {
		t.Fatalf("errors: %+v", errs)
	}
	if strings.Join(plan.Extensions, ",") != "5999,6000,6001" || plan.RingGroup != "6002" || plan.HoursNumber != "6100" || plan.GeneralMailbox != "9000" {
		t.Fatalf("plan numbers: %+v", plan)
	}
	if len(plan.Numbers) != 1 || plan.Numbers[0] != "+16045550100" {
		t.Fatalf("numbers not normalized and deduplicated: %v", plan.Numbers)
	}

	res, err := ApplyTenantSetup(db, plan)
	if err != nil {
		t.Fatal(err)
	}
	tid := res.Tenant.ID
	if res.Extensions != 3 || res.Mailboxes != 4 || res.Numbers != 1 || res.AdminUserID == 0 {
		t.Fatalf("result: %+v", res)
	}

	var exts []Extension
	db.Where("tenant_id = ?", tid).Order("extension").Find(&exts)
	if len(exts) != 3 || len(exts[0].Password) != 20 || exts[0].Password == exts[1].Password || exts[0].Domain != "acme.test" {
		t.Fatalf("extensions: %+v", exts)
	}
	var members int64
	db.Model(&RingGroupDestination{}).Where("ring_group_id = ?", res.RingGroupID).Count(&members)
	if members != 3 {
		t.Fatalf("ring group members = %d", members)
	}
	var tc TimeCondition
	db.First(&tc, res.TimeConditionID)
	if tc.Timezone != "America/Vancouver" || len(tc.Rules) != 1 || tc.MatchDestValue != "6002" || tc.NoMatchDestType != DestVoicemail {
		t.Fatalf("time condition: %+v", tc)
	}
	// Every created reference resolves within the tenant.
	var num Destination
	db.Where("tenant_id = ?", tid).First(&num)
	for _, d := range [][2]string{{num.DestinationType, num.DestinationTarget}, {tc.MatchDestType, tc.MatchDestValue}, {tc.NoMatchDestType, tc.NoMatchDestValue}} {
		if err := ValidateDestination(db, tid, d[0], d[1]); err != nil {
			t.Errorf("%v doesn't resolve: %v", d, err)
		}
	}
	if ModuleEnabled(db, tid, ModuleFax) {
		t.Error("fax override not applied")
	}
	var fcs int64
	db.Model(&FeatureCode{}).Where("tenant_id = ?", tid).Count(&fcs)
	if fcs == 0 {
		t.Error("feature codes not provisioned")
	}
	var admin User
	db.First(&admin, res.AdminUserID)
	if admin.Role != RoleTenantAdmin || admin.TenantID == nil || *admin.TenantID != tid || !admin.CheckPassword("correct horse") {
		t.Fatalf("admin user: %+v", admin)
	}

	// The same spec again is refused, not duplicated.
	if _, errs := PlanTenantSetup(db, smallOffice()); !hasErr(errs, "domain", "already uses") || !hasErr(errs, "numbers", "already belongs") {
		t.Fatalf("re-run accepted: %+v", errs)
	}

	// The checklist sees the work: extensions, numbers and hours done; no
	// phone signed in, no outbound route, no E911 address.
	items, err := TenantChecklist(db, tid, ChecklistInputs{Registrations: 0, EmailReady: false})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, it := range items {
		got[it.ID] = it.Status
	}
	want := map[string]string{"extensions": CheckDone, "registered": CheckTodo, "numbers": CheckDone,
		"business_hours": CheckDone, "voicemail_email": CheckTodo, "outbound": CheckTodo, "e911": CheckTodo}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("checklist %s = %s, want %s", k, got[k], v)
		}
	}
}

func TestChecklistBrokenNumber(t *testing.T) {
	db := setupDB(t, "setupbroken")
	db.Create(&Tenant{Name: "T", Domain: "t.test"})
	db.Create(&Destination{TenantID: 1, DestinationNumber: "+16045550111", Enabled: true, DestinationType: DestRingGroup, DestinationTarget: "7000"})
	items, _ := TenantChecklist(db, 1, ChecklistInputs{Registrations: -1, EmailReady: true})
	for _, it := range items {
		switch it.ID {
		case "numbers":
			if it.Status != CheckWarning || !strings.Contains(it.Detail, "+16045550111") {
				t.Errorf("broken number: %+v", it)
			}
		case "registered":
			if it.Status != CheckUnknown {
				t.Errorf("unknown registrations: %+v", it)
			}
		}
	}
}
