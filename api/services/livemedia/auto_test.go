package livemedia

import (
	"encoding/json"
	"strings"
	"testing"

	"callsign/models"
)

func autoFixture(t *testing.T, tenantMax int) *fixture {
	t.Helper()
	f := newFixture(t, tenantMax, 0)
	if err := f.db.AutoMigrate(&models.Tenant{}, &models.TenantProfile{}, &models.ModuleState{}, &models.SettingValue{},
		&models.Extension{}); err != nil {
		t.Fatal(err)
	}
	f.db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test"})
	f.db.Create(&models.Extension{TenantID: 1, Extension: "1001"})
	f.db.Create(&models.Extension{TenantID: 1, Extension: "1002"})
	on := true
	if err := models.SetTenantModule(f.db, 1, models.ModuleTranscription, &on); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) setting(t *testing.T, scope models.SettingScope, id uint, key string, v interface{}) {
	t.Helper()
	raw, _ := json.Marshal(v)
	if err := models.SetSettingValue(f.db, scope, id, models.ModuleTranscription, key, models.SettingSet{Value: raw}); err != nil {
		t.Fatal(err)
	}
}

func bridge(uuid, from, to string) func(string) string {
	h := map[string]string{"Unique-Id": uuid, "Variable_domain_name": "t.test",
		"Caller-Caller-Id-Number": from, "Caller-Destination-Number": to}
	return func(k string) string { return h[k] }
}

func (f *fixture) started(uuid string) bool {
	for _, c := range f.esl.all() {
		if strings.HasPrefix(c, "uuid_ws_bridge "+uuid+" start ") {
			return true
		}
	}
	return false
}

func TestBridgedStartsOnlyInAutomaticMode(t *testing.T) {
	f := autoFixture(t, 5)
	f.m.Bridged(bridge(callA, "1001", "1002"))
	if f.started(callA) {
		t.Fatal("started with live transcription off")
	}
	f.setting(t, models.SettingScopeTenant, 1, models.SetTRLiveMode, models.TranscribeOnDemand)
	f.m.Bridged(bridge(callA, "1001", "1002"))
	if f.started(callA) {
		t.Fatal("started in on-demand mode")
	}
	f.setting(t, models.SettingScopeTenant, 1, models.SetTRLiveMode, models.TranscribeAutomatic)
	f.m.Bridged(bridge(callA, "1001", "1002"))
	if !f.started(callA) || f.state(callA) != models.LiveStreamStarting {
		t.Fatalf("automatic mode didn't start: %v", f.esl.all())
	}
	// Another tenant's domain, or none, starts nothing.
	other := func(k string) string {
		return map[string]string{"Unique-Id": callB, "Variable_domain_name": "other.test"}[k]
	}
	f.m.Bridged(other)
	if f.started(callB) {
		t.Fatal("started a call of an unknown domain")
	}
}

func TestBridgedFollowsTheExtensions(t *testing.T) {
	f := autoFixture(t, 5)
	f.setting(t, models.SettingScopeTenant, 1, models.SetTRLiveMode, models.TranscribeAutomatic)
	f.setting(t, models.SettingScopeTenant, 1, models.SetTRLiveAuto, false)
	f.m.Bridged(bridge(callA, "1001", "+15125550100"))
	if f.started(callA) {
		t.Fatal("started with the tenant's switch off and no extension included")
	}
	yes := true
	f.db.Model(&models.Extension{}).Where("extension = ?", "1002").Update("transcribe_live", &yes)
	f.m.Bridged(bridge(callA, "+15125550100", "1002"))
	if !f.started(callA) {
		t.Fatal("an included extension's call didn't start")
	}
}

func TestBridgedRefusalIsKept(t *testing.T) {
	f := autoFixture(t, 0) // the plan allows no streams
	f.setting(t, models.SettingScopeTenant, 1, models.SetTRLiveMode, models.TranscribeAutomatic)
	f.m.Bridged(bridge(callA, "1001", "1002"))
	a := f.m.Active(1)
	if len(a) != 1 || a[0].State != models.LiveStreamFailed || a[0].StartedBy != "automatic" || a[0].Error == "" {
		t.Fatalf("refusal: %+v", a)
	}
	f.m.Hangup(callA)
	if a := f.m.Active(1); len(a) != 0 {
		t.Fatalf("kept after the call ended: %+v", a)
	}
}

// With the plan's limit never set, the call says it's the plan.
func TestBridgedNamesThePlan(t *testing.T) {
	f := autoFixture(t, 0)
	f.m = New(Config{DB: f.db, ESL: f.esl, URL: "ws://127.0.0.1:8080/api/live-media"})
	f.setting(t, models.SettingScopeTenant, 1, models.SetTRLiveMode, models.TranscribeAutomatic)
	f.m.Bridged(bridge(callA, "1001", "1002"))
	if a := f.m.Active(1); len(a) != 1 || a[0].Error != ErrPlan.Error() {
		t.Fatalf("refusal: %+v", a)
	}
}

func TestModeOffStopsOnDemandStarts(t *testing.T) {
	f := autoFixture(t, 5)
	f.m = New(Config{DB: f.db, ESL: f.esl, URL: "ws://127.0.0.1:8080/api/live-media"})
	f.setting(t, models.SettingScopeSystem, 0, models.SetTRLiveMaxStreams, 2)
	if err := f.m.Start(1, callA, "user"); err != ErrOff {
		t.Fatalf("mode off: %v", err)
	}
	f.setting(t, models.SettingScopeTenant, 1, models.SetTRLiveMode, models.TranscribeOnDemand)
	if err := f.m.Start(1, callA, "user"); err != nil {
		t.Fatalf("on demand: %v", err)
	}
}
