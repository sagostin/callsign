package policy

import (
	"strings"
	"testing"
	"time"

	"callsign/models"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.FaxPolicyRule{}, &models.FaxPairState{}, &models.FaxNumberHealth{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func uptr(v uint) *uint { return &v }

func rule(db *gorm.DB, r models.FaxPolicyRule) models.FaxPolicyRule {
	if r.AppliesTo == "" {
		r.AppliesTo = models.FaxAppliesBoth
	}
	if r.Origin == "" {
		r.Origin = models.FaxOriginManual
	}
	r.Enabled = true
	db.Create(&r)
	return r
}

func reason(d Decision, setting string) Reason {
	for _, r := range d.Reasons {
		if r.Setting == setting {
			return r
		}
	}
	return Reason{}
}

const (
	us   = "+15555550100"
	them = "+15555550200"
)

func TestResolveDefaults(t *testing.T) {
	t.Setenv("FAX_T38", "")
	d := Resolve(testDB(t), 1, us, them, Softmodem, time.Now())
	if !d.T38 || !d.T38Request || !d.ECM || !d.V17 || len(d.RuleIDs) != 0 {
		t.Fatalf("defaults = %+v", d)
	}
	if d.Summary() != "t38 on, ecm on, v17 on" {
		t.Errorf("summary = %q", d.Summary())
	}
	t.Setenv("FAX_T38", "accept")
	if d := Resolve(testDB(t), 1, us, them, Softmodem, time.Now()); !d.T38 || d.T38Request {
		t.Errorf("accept = %+v", d)
	}
}

func TestResolvePrecedence(t *testing.T) {
	db := testDB(t)
	now := time.Now()
	// Less specific rules say T.38 on; the pair rule says off and wins.
	rule(db, models.FaxPolicyRule{TenantID: uptr(1), Scope: models.FaxScopeSrc, Src: us, Effect: models.FaxEffectT38On})
	rule(db, models.FaxPolicyRule{TenantID: uptr(1), Scope: models.FaxScopeDst, Dst: them, Effect: models.FaxEffectT38On})
	pair := rule(db, models.FaxPolicyRule{TenantID: uptr(1), Scope: models.FaxScopePair, Src: us, Dst: them, Effect: models.FaxEffectT38Off})
	// Same scope: manual beats learned, whatever the effect.
	rule(db, models.FaxPolicyRule{TenantID: uptr(1), Scope: models.FaxScopeDst, Dst: them, Effect: models.FaxEffectECMOff, Origin: models.FaxOriginAuto})
	manual := rule(db, models.FaxPolicyRule{TenantID: uptr(1), Scope: models.FaxScopeDst, Dst: them, Effect: models.FaxEffectECMOn})
	// Same scope and origin: off beats on.
	rule(db, models.FaxPolicyRule{TenantID: uptr(1), Scope: models.FaxScopeDst, Dst: them, Effect: models.FaxEffectV17On})
	v17off := rule(db, models.FaxPolicyRule{TenantID: uptr(1), Scope: models.FaxScopeDst, Dst: them, Effect: models.FaxEffectV17Off})
	// Another tenant's rule, an expired one and a bridge-only one don't apply.
	rule(db, models.FaxPolicyRule{TenantID: uptr(2), Scope: models.FaxScopeDst, Dst: them, Effect: models.FaxEffectSetVar, Var: "jitterbuffer_msec", Value: "1"})
	old := now.Add(-time.Hour)
	rule(db, models.FaxPolicyRule{TenantID: uptr(1), Scope: models.FaxScopeDst, Dst: them, Effect: models.FaxEffectSetVar, Var: "x_old", Value: "1", ExpiresAt: &old})
	rule(db, models.FaxPolicyRule{TenantID: uptr(1), Scope: models.FaxScopeDst, Dst: them, Effect: models.FaxEffectSetVar, Var: "x_bridge", Value: "1", AppliesTo: models.FaxAppliesBridge})
	// A system-wide variable applies.
	sys := rule(db, models.FaxPolicyRule{Scope: models.FaxScopeDst, Dst: them, Effect: models.FaxEffectSetVar, Var: "jitterbuffer_msec", Value: "100:200"})

	d := Resolve(db, 1, us, "1 (555) 555-0200", Softmodem, now)
	if d.T38 || reason(d, "t38").RuleID != pair.ID {
		t.Errorf("t38 = %v by %+v, want off by the pair rule", d.T38, reason(d, "t38"))
	}
	if !d.ECM || reason(d, "ecm").RuleID != manual.ID {
		t.Errorf("ecm = %v by %+v, want on by the manual rule", d.ECM, reason(d, "ecm"))
	}
	if d.V17 || reason(d, "v17").RuleID != v17off.ID {
		t.Errorf("v17 = %v by %+v, want off", d.V17, reason(d, "v17"))
	}
	if len(d.Vars) != 1 || d.Vars["jitterbuffer_msec"] != "100:200" || reason(d, "jitterbuffer_msec").RuleID != sys.ID {
		t.Errorf("vars = %v", d.Vars)
	}
	if got := d.ChannelVars(true); got[0] != [2]string{"fax_enable_t38", "false"} || got[3] != [2]string{"fax_disable_v17", "true"} ||
		got[4] != [2]string{"jitterbuffer_msec", "100:200"} {
		t.Errorf("channel vars = %v", got)
	}
}

// A learned rule about a remote number also applies when it calls in; a
// manual dst rule doesn't.
func TestAutoRulesMatchBothWays(t *testing.T) {
	db := testDB(t)
	rule(db, models.FaxPolicyRule{TenantID: uptr(1), Scope: models.FaxScopeDst, Dst: them, Effect: models.FaxEffectT38Off, Origin: models.FaxOriginAuto})
	rule(db, models.FaxPolicyRule{TenantID: uptr(1), Scope: models.FaxScopeDst, Dst: them, Effect: models.FaxEffectECMOff})
	d := Resolve(db, 1, them, us, Softmodem, time.Now())
	if d.T38 {
		t.Error("the learned rule should apply to the number as the caller")
	}
	if !d.ECM {
		t.Error("a manual dst rule shouldn't apply to the number as the caller")
	}
}

func TestProbing(t *testing.T) {
	db := testDB(t)
	now := time.Now()
	RecordPair(db, 1, us, them, Softmodem, Outcome{Negotiations: 1, T38Status: "negotiated", UsedT38: true})
	d := Resolve(db, 1, us, them, Softmodem, now)
	if d.T38 || reason(d, "t38").Source != "probe" {
		t.Fatalf("after a failure with T.38: %+v", reason(d, "t38"))
	}
	// A success settles it.
	RecordPair(db, 1, us, them, Softmodem, Outcome{Success: true, Negotiations: 1, T38Status: "off"})
	if d := Resolve(db, 1, us, them, Softmodem, now); !d.T38 || reason(d, "t38").Source != "default" {
		t.Errorf("after a success: %+v", reason(d, "t38"))
	}
	// A failure long ago doesn't probe; a call that never reached fax isn't recorded.
	RecordPair(db, 1, us, them, Softmodem, Outcome{Negotiations: 2, T38Status: "off"})
	if d := Resolve(db, 1, us, them, Softmodem, now.Add(ProbeWindow+time.Minute)); reason(d, "t38").Source != "default" {
		t.Errorf("stale probe used: %+v", reason(d, "t38"))
	}
	RecordPair(db, 1, us, them, Softmodem, Outcome{})
	var ps models.FaxPairState
	db.First(&ps)
	if ps.LastUsedT38 || !ps.LastFailed {
		t.Errorf("a call that never reached fax changed the pair: %+v", ps)
	}
	// A rule decides before probing.
	rule(db, models.FaxPolicyRule{TenantID: uptr(1), Scope: models.FaxScopeDst, Dst: them, Effect: models.FaxEffectT38On})
	if d := Resolve(db, 1, us, them, Softmodem, now); !d.T38 || reason(d, "t38").Source != "rule" {
		t.Errorf("rule should beat the probe: %+v", reason(d, "t38"))
	}
}

func TestEscalate(t *testing.T) {
	t.Setenv("FAX_RETRY_V17_OFF_AFTER", "")
	t.Setenv("FAX_RETRY_ECM_OFF_AFTER", "3")
	base := func() Decision {
		return Decision{T38: true, T38Request: true, ECM: true, V17: true,
			Reasons: []Reason{{Setting: "t38", Value: "on", Source: "default"}, {Setting: "ecm", Value: "on", Source: "default"}, {Setting: "v17", Value: "on", Source: "default"}}}
	}
	d := base()
	Escalate(&d, nil)
	if !d.T38 || !d.V17 {
		t.Fatal("first attempt changed")
	}
	// Busy: never reached fax, so T.38 stays.
	d = base()
	Escalate(&d, []models.FaxAttempt{{Attempt: 1, T38Requested: true, Outcome: models.FaxOutcomeFailure}})
	if !d.T38 || !d.V17 {
		t.Errorf("busy attempt escalated: %+v", d)
	}
	// T.38 refused on attempt 1.
	d = base()
	Escalate(&d, []models.FaxAttempt{{Attempt: 1, T38Requested: true, Negotiations: 1, T38Status: "off", Outcome: models.FaxOutcomeFailure}})
	if d.T38 || d.T38Request || reason(d, "t38").Source != "retry" || !strings.Contains(reason(d, "t38").Detail, "refused") {
		t.Errorf("refused: %+v", reason(d, "t38"))
	}
	// Renegotiated, then two failures: V.17 off (default after 2), ECM not yet (3).
	d = base()
	Escalate(&d, []models.FaxAttempt{
		{Attempt: 1, Negotiations: 3, T38Status: "negotiated", Outcome: models.FaxOutcomeFailure},
		{Attempt: 2, Outcome: models.FaxOutcomeFailure},
	})
	if d.T38 || d.V17 || !d.ECM {
		t.Errorf("after 2 failures: %+v", d)
	}
	if d.Summary() != "t38 off (retry), ecm on, v17 off (retry)" {
		t.Errorf("summary = %q", d.Summary())
	}
}

func TestLearnAndHeal(t *testing.T) {
	db := testDB(t)
	now := time.Now()
	fail := Outcome{Negotiations: 1, T38Status: "negotiated", BadRows: 12, UsedT38: true}
	effects := func() []string {
		var rs []models.FaxPolicyRule
		db.Where("origin = ?", models.FaxOriginAuto).Order("id").Find(&rs)
		var out []string
		for _, r := range rs {
			out = append(out, r.Effect)
		}
		return out
	}

	// A success for a number with no history records nothing.
	Learn(db, 1, them, Outcome{Success: true, Negotiations: 1, T38Status: "negotiated"}, now)
	var count int64
	if db.Model(&models.FaxNumberHealth{}).Count(&count); count != 0 {
		t.Error("a healthy number was recorded")
	}
	// Not a fax failure: nothing learned, nothing counted.
	if got := Learn(db, 1, them, Outcome{}, now); got != "" {
		t.Errorf("busy call learned %q", got)
	}
	// A clean success-less call on T.38 doesn't qualify either.
	if got := Learn(db, 1, them, Outcome{Negotiations: 1, T38Status: "negotiated"}, now); got != "" {
		t.Errorf("non-qualifying failure learned %q", got)
	}
	for i, want := range [][]string{
		{"t38_off"}, {"t38_off", "ecm_off"}, {"t38_off", "ecm_off", "v17_off"}, {"t38_off", "ecm_off", "v17_off"},
	} {
		Learn(db, 1, them, fail, now)
		if got := effects(); strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("after failure %d: %v, want %v", i+1, got, want)
		}
	}
	var r models.FaxPolicyRule
	db.Where("effect = ?", models.FaxEffectT38Off).First(&r)
	if r.FailureCount != 4 || r.ExpiresAt == nil || r.ExpiresAt.Before(now.Add(AutoRuleTTL-time.Minute)) || r.Dst != them {
		t.Errorf("learned rule = %+v", r)
	}
	if d := Resolve(db, 1, us, them, Softmodem, now); d.T38 || d.ECM || d.V17 {
		t.Errorf("learned rules not applied: %+v", d)
	}
	// Another tenant learned nothing.
	if d := Resolve(db, 2, us, them, Softmodem, now); !d.T38 {
		t.Error("a learned rule leaked to another tenant")
	}

	// Two successes, a failure (resets the run), then three successes heal.
	ok := Outcome{Success: true, Negotiations: 1, T38Status: "off"}
	Learn(db, 1, them, ok, now)
	Learn(db, 1, them, ok, now)
	Learn(db, 1, them, fail, now)
	Learn(db, 1, them, ok, now)
	Learn(db, 1, them, ok, now)
	if len(effects()) != 3 {
		t.Fatal("healed too early")
	}
	if got := Learn(db, 1, them, ok, now); !strings.HasPrefix(got, "healed") || len(effects()) != 0 {
		t.Fatalf("not healed: %q %v", got, effects())
	}
	var h models.FaxNumberHealth
	db.First(&h)
	if h.Failures != 0 || h.Successes != 0 || h.HealedAt == nil {
		t.Errorf("health after heal = %+v", h)
	}
	// The next failure starts again at T.38 off.
	Learn(db, 1, them, fail, now)
	if got := effects(); len(got) != 1 || got[0] != "t38_off" {
		t.Errorf("after healing: %v", got)
	}

	Cleanup(db, now.Add(AutoRuleTTL+time.Hour))
	if len(effects()) != 0 {
		t.Error("expired learned rule not removed")
	}
}

func TestLearnBridgeFailure(t *testing.T) {
	db := testDB(t)
	now := time.Now()
	if LearnBridgeFailure(db, 1, them, "NORMAL_CLEARING", true, now) || LearnBridgeFailure(db, 1, them, "INCOMPATIBLE_DESTINATION", false, now) {
		t.Fatal("learned from a call that doesn't qualify")
	}
	if !LearnBridgeFailure(db, 1, them, "INCOMPATIBLE_DESTINATION", true, now) {
		t.Fatal("not learned")
	}
	if d := Resolve(db, 1, us, them, Bridge, now); d.T38 {
		t.Error("bridge rule not applied to a bridge")
	}
	if d := Resolve(db, 1, us, them, Softmodem, now); !d.T38 {
		t.Error("bridge rule applied to the PBX's own fax")
	}
}

func TestValidateVarAndNormalize(t *testing.T) {
	for _, c := range []struct {
		name, value string
		ok          bool
	}{
		{"jitterbuffer_msec", "60:120", true},
		{"origination_uuid", "x", false},
		{"callsign_app", "x", false},
		{"Bad-Name", "x", false},
		{"fax_header", "a,b", false},
		{"fax_header", "it's", false},
	} {
		if err := ValidateVar(c.name, c.value); (err == nil) != c.ok {
			t.Errorf("ValidateVar(%q, %q) = %v", c.name, c.value, err)
		}
	}
	if got := models.CountryByCode("US").Number(" +1 (555) 555-0200 "); got != them {
		t.Errorf("Normalize = %q", got)
	}
}
