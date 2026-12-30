package policy

import (
	"strings"
	"time"

	"callsign/models"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Outcome is what a finished fax call tells the policy.
type Outcome struct {
	Success      bool
	Negotiations int
	BadRows      int
	T38Status    string
	UsedT38      bool
	Transferred  int
}

// reachedFax says whether the call got as far as fax negotiation; busy,
// no answer and other call failures teach nothing about the fax.
func (o Outcome) reachedFax() bool {
	return o.Negotiations > 0 || o.Transferred > 0 || o.T38Status != ""
}

// Qualifies says whether a failed call is the kind learning acts on: it
// reached fax negotiation and renegotiated, had bad rows, or didn't end
// up on T.38.
func (o Outcome) Qualifies() bool {
	if o.Success || !o.reachedFax() {
		return false
	}
	return o.Negotiations > 1 || o.BadRows > 0 || !strings.EqualFold(o.T38Status, "negotiated")
}

// RecordPair remembers how the last call between two numbers went, for
// probing. Only calls that reached fax negotiation count.
func RecordPair(db *gorm.DB, tenantID uint, src, dst, callType string, o Outcome) {
	if !o.reachedFax() {
		return
	}
	ps := models.FaxPairState{TenantID: tenantID, Src: Normalize(db, tenantID, src), Dst: Normalize(db, tenantID, dst), CallType: callType,
		LastUsedT38: o.UsedT38, LastFailed: !o.Success, UpdatedAt: time.Now()}
	db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "src"}, {Name: "dst"}, {Name: "call_type"}},
		DoUpdates: clause.AssignmentColumns([]string{"last_used_t38", "last_failed", "updated_at"}),
	}).Create(&ps)
}

// Learn updates what's known about a remote fax number after a call
// where the PBX sent or received the fax:
//   - a qualifying failure is counted, and the number gets a learned rule
//     per step reached (T.38 off, then ECM off, then V.17 off), each
//     lasting AutoRuleTTL from now;
//   - HealAfter successes in a row delete its learned rules and start
//     the count again, so T.38 is tried again.
//
// It returns what changed, for the logs ("" when nothing did).
func Learn(db *gorm.DB, tenantID uint, remote string, o Outcome, now time.Time) string {
	remote = Normalize(db, tenantID, remote)
	if remote == "" || tenantID == 0 {
		return ""
	}
	if !o.Success && !o.Qualifies() {
		return ""
	}
	changed := ""
	err := db.Transaction(func(tx *gorm.DB) error {
		var h models.FaxNumberHealth
		if err := tx.Where("tenant_id = ? AND number = ?", tenantID, remote).First(&h).Error; err != nil {
			if o.Success {
				return nil // nothing learned about it, so nothing to heal
			}
			h = models.FaxNumberHealth{TenantID: tenantID, Number: remote}
		}
		if o.Success {
			h.Successes++
			h.LastSuccessAt = &now
			if h.Successes >= HealAfter && h.Failures > 0 {
				res := tx.Where("tenant_id = ? AND origin = ? AND scope = ? AND dst = ? AND applies_to = ?",
					tenantID, models.FaxOriginAuto, models.FaxScopeDst, remote, models.FaxAppliesSoftmodem).
					Delete(&models.FaxPolicyRule{})
				if res.RowsAffected > 0 {
					changed = "healed: learned rules removed"
				}
				h.Failures, h.Successes, h.HealedAt = 0, 0, &now
			}
			return tx.Save(&h).Error
		}

		h.Failures++
		h.Successes = 0
		h.LastFailureAt = &now
		if err := tx.Save(&h).Error; err != nil {
			return err
		}
		expires := now.Add(AutoRuleTTL)
		for i, effect := range learnSteps {
			if i >= h.Failures {
				break
			}
			var r models.FaxPolicyRule
			err := tx.Where("tenant_id = ? AND origin = ? AND scope = ? AND dst = ? AND effect = ? AND applies_to = ?",
				tenantID, models.FaxOriginAuto, models.FaxScopeDst, remote, effect, models.FaxAppliesSoftmodem).First(&r).Error
			if err != nil {
				tid := tenantID
				r = models.FaxPolicyRule{TenantID: &tid, Scope: models.FaxScopeDst, Dst: remote, Effect: effect,
					AppliesTo: models.FaxAppliesSoftmodem, Origin: models.FaxOriginAuto, Enabled: true,
					Note: "Learned from failed faxes"}
				changed = "learned " + effect
			}
			r.FailureCount, r.ExpiresAt = h.Failures, &expires
			if err := tx.Save(&r).Error; err != nil {
				return err
			}
		}
		if changed == "" {
			changed = "failure counted"
		}
		return nil
	})
	if err != nil {
		return ""
	}
	return changed
}

// bridgeT38Causes are hangup causes that, on a bridged call offered T.38,
// mean the other side can't take it.
var bridgeT38Causes = map[string]bool{
	"INCOMPATIBLE_DESTINATION":  true,
	"NOT_ACCEPTABLE_HERE":       true,
	"MEDIA_NEGOTIATION_FAILED":  true,
	"BEARERCAPABILITY_NOTAVAIL": true,
	"BEARERCAPABILITY_NOTIMPL":  true,
	"FACILITY_REJECTED":         true,
}

// LearnBridgeFailure adds a bridge-only "T.38 off" rule for a number when
// a bridged call that offered T.38 failed for a media reason. It reports
// whether it did.
func LearnBridgeFailure(db *gorm.DB, tenantID uint, number, hangupCause string, offeredT38 bool, now time.Time) bool {
	number = Normalize(db, tenantID, number)
	if !offeredT38 || !bridgeT38Causes[hangupCause] || number == "" || tenantID == 0 {
		return false
	}
	expires := now.Add(AutoRuleTTL)
	var r models.FaxPolicyRule
	err := db.Where("tenant_id = ? AND origin = ? AND scope = ? AND dst = ? AND effect = ? AND applies_to = ?",
		tenantID, models.FaxOriginAuto, models.FaxScopeDst, number, models.FaxEffectT38Off, models.FaxAppliesBridge).First(&r).Error
	if err != nil {
		tid := tenantID
		r = models.FaxPolicyRule{TenantID: &tid, Scope: models.FaxScopeDst, Dst: number, Effect: models.FaxEffectT38Off,
			AppliesTo: models.FaxAppliesBridge, Origin: models.FaxOriginAuto, Enabled: true,
			Note: "Learned: " + hangupCause + " on a bridged call with T.38"}
	}
	r.FailureCount++
	r.ExpiresAt = &expires
	return db.Save(&r).Error == nil
}

// Cleanup removes expired learned rules, pair states past the probe
// window and number health untouched for AutoRuleTTL.
func Cleanup(db *gorm.DB, now time.Time) {
	db.Where("origin = ? AND expires_at < ?", models.FaxOriginAuto, now).Delete(&models.FaxPolicyRule{})
	db.Where("updated_at < ?", now.Add(-24*time.Hour)).Delete(&models.FaxPairState{})
	db.Where("updated_at < ?", now.Add(-AutoRuleTTL)).Delete(&models.FaxNumberHealth{})
}

// Forget clears what was learned about a number: its health and learned
// rules.
func Forget(db *gorm.DB, tenantID uint, number string) {
	number = Normalize(db, tenantID, number)
	db.Where("tenant_id = ? AND number = ?", tenantID, number).Delete(&models.FaxNumberHealth{})
	db.Where("tenant_id = ? AND origin = ? AND dst = ?", tenantID, models.FaxOriginAuto, number).Delete(&models.FaxPolicyRule{})
}
