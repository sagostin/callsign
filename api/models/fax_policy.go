package models

import "time"

// Fax negotiation policy: which fax features a call uses (T.38, ECM, V.17,
// any channel variable), decided per remote number or pair of numbers.
// Rules are written by admins ("manual") or learned from failed calls
// ("auto"). services/fax/policy resolves and learns them.

// Rule scopes, most specific first.
const (
	FaxScopePair = "pair" // Src and Dst both match
	FaxScopeDst  = "dst"  // the number called (an auto rule also matches it as the caller)
	FaxScopeSrc  = "src"  // the number calling
)

// Rule effects.
const (
	FaxEffectT38Off = "t38_off"
	FaxEffectT38On  = "t38_on"
	FaxEffectECMOff = "ecm_off"
	FaxEffectECMOn  = "ecm_on"
	FaxEffectV17Off = "v17_off"
	FaxEffectV17On  = "v17_on"
	FaxEffectSetVar = "set_var" // Var=Value on the fax call
)

// What a rule applies to.
const (
	FaxAppliesBoth      = "both"
	FaxAppliesSoftmodem = "softmodem" // calls where the PBX sends or receives the fax
	FaxAppliesBridge    = "bridge"    // calls passed through to a fax machine (F2c)
)

// Where a rule came from.
const (
	FaxOriginManual = "manual"
	FaxOriginAuto   = "auto"
)

// FaxPolicyRule is one negotiation rule. TenantID nil is a system-wide rule.
type FaxPolicyRule struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	TenantID  *uint     `json:"tenant_id,omitempty" gorm:"index"`

	Scope     string `json:"scope" gorm:"size:8;not null"`
	Src       string `json:"src,omitempty" gorm:"size:32;index"`
	Dst       string `json:"dst,omitempty" gorm:"size:32;index"`
	Effect    string `json:"effect" gorm:"size:16;not null"`
	Var       string `json:"var,omitempty" gorm:"size:64"`
	Value     string `json:"value,omitempty" gorm:"size:255"`
	AppliesTo string `json:"applies_to" gorm:"size:16;not null;default:both"`

	Origin       string     `json:"origin" gorm:"size:8;not null;default:manual"`
	FailureCount int        `json:"failure_count"` // auto: the failures that taught it
	ExpiresAt    *time.Time `json:"expires_at,omitempty" gorm:"index"`
	Enabled      bool       `json:"enabled" gorm:"default:true"`
	Note         string     `json:"note,omitempty" gorm:"size:255"`
}

// FaxPairState remembers the last call between two numbers, so that after
// a failure the next call tries the other T.38 setting (probing) when no
// rule decides it.
type FaxPairState struct {
	ID          uint      `json:"id" gorm:"primaryKey"`
	UpdatedAt   time.Time `json:"updated_at" gorm:"index"`
	TenantID    uint      `json:"tenant_id" gorm:"uniqueIndex:idx_fax_pair;not null"`
	Src         string    `json:"src" gorm:"size:32;uniqueIndex:idx_fax_pair;not null"`
	Dst         string    `json:"dst" gorm:"size:32;uniqueIndex:idx_fax_pair;not null"`
	CallType    string    `json:"call_type" gorm:"size:16;uniqueIndex:idx_fax_pair;not null"`
	LastUsedT38 bool      `json:"last_used_t38"` // what was negotiated, not what was asked for
	LastFailed  bool      `json:"last_failed"`
}

// FaxNumberHealth is what has been learned about a remote fax number:
// every failure is counted (not only those that add a rule), and a run of
// successes heals it.
type FaxNumberHealth struct {
	ID            uint       `json:"id" gorm:"primaryKey"`
	UpdatedAt     time.Time  `json:"updated_at" gorm:"index"`
	TenantID      uint       `json:"tenant_id" gorm:"uniqueIndex:idx_fax_health;not null"`
	Number        string     `json:"number" gorm:"size:32;uniqueIndex:idx_fax_health;not null"`
	Failures      int        `json:"failures"`  // qualifying failures since the last heal
	Successes     int        `json:"successes"` // successes in a row
	LastFailureAt *time.Time `json:"last_failure_at,omitempty"`
	LastSuccessAt *time.Time `json:"last_success_at,omitempty"`
	HealedAt      *time.Time `json:"healed_at,omitempty"`
}
