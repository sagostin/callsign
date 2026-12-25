package models

import (
	"crypto/rand"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

// Two-step sign-in (docs/SIGN_IN_SECURITY_DESIGN.md, step S2): an
// account's second factor, and its one-time recovery codes. An account is a
// user or an extension's portal sign-in.

// MFAFactor is a second factor. Only authenticator apps (totp) for now;
// passkeys would be another type.
type MFAFactor struct {
	ID          uint      `json:"id" gorm:"primaryKey"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"-"`
	UserID      *uint     `json:"-" gorm:"index"`
	ExtensionID *uint     `json:"-" gorm:"index"`
	TenantID    *uint     `json:"-" gorm:"index"`
	Type        string    `json:"type" gorm:"size:16;not null"`
	Name        string    `json:"name" gorm:"size:64"`
	// SecretEncrypted is the TOTP secret, sealed like other credentials.
	SecretEncrypted string `json:"-" gorm:"type:text;not null"`
	// ConfirmedAt is set once a code from the app has been entered; until
	// then the factor doesn't count.
	ConfirmedAt *time.Time `json:"confirmed_at"`
	// LastStep is the last TOTP step used, so a code works once.
	LastStep   int64      `json:"-"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

// MFARecoveryCode is one of an account's one-time codes for when the app
// is lost. Only a hash is kept.
type MFARecoveryCode struct {
	ID          uint       `json:"-" gorm:"primaryKey"`
	CreatedAt   time.Time  `json:"-"`
	UserID      *uint      `json:"-" gorm:"index"`
	ExtensionID *uint      `json:"-" gorm:"index"`
	CodeHash    string     `json:"-" gorm:"size:100;not null"`
	UsedAt      *time.Time `json:"-"`
}

// MFA factor types.
const MFATypeTOTP = "totp"

// Session methods after a second step.
const (
	SessionPasswordTOTP     = "password+totp"
	SessionPasswordRecovery = "password+recovery"
)

// MFASubject is whose factors these are: one of the two is set.
type MFASubject struct {
	UserID      *uint
	ExtensionID *uint
	TenantID    *uint
}

// SubjectOfUser and SubjectOfExtension make subjects.
func SubjectOfUser(u *User) MFASubject {
	id := u.ID
	return MFASubject{UserID: &id, TenantID: u.TenantID}
}

func SubjectOfExtension(e *Extension) MFASubject {
	id, tid := e.ID, e.TenantID
	return MFASubject{ExtensionID: &id, TenantID: &tid}
}

// Scope narrows a query on MFAFactor or MFARecoveryCode to the subject.
func (s MFASubject) Scope(q *gorm.DB) *gorm.DB {
	if s.UserID != nil {
		return q.Where("user_id = ?", *s.UserID)
	}
	if s.ExtensionID != nil {
		return q.Where("extension_id = ?", *s.ExtensionID)
	}
	return q.Where("1 = 0")
}

// HasMFA reports whether the subject has a confirmed second factor.
func HasMFA(db *gorm.DB, s MFASubject) bool {
	var n int64
	s.Scope(db.Model(&MFAFactor{})).Where("confirmed_at IS NOT NULL").Count(&n)
	return n > 0
}

// ConfirmedFactor is the subject's confirmed authenticator, if any.
func ConfirmedFactor(db *gorm.DB, s MFASubject) (*MFAFactor, bool) {
	var f MFAFactor
	if s.Scope(db).Where("type = ? AND confirmed_at IS NOT NULL", MFATypeTOTP).Order("id DESC").First(&f).Error != nil {
		return nil, false
	}
	return &f, true
}

// RecoveryCodeCount is how many unused recovery codes are left.
func RecoveryCodeCount(db *gorm.DB, s MFASubject) int {
	var n int64
	s.Scope(db.Model(&MFARecoveryCode{})).Where("used_at IS NULL").Count(&n)
	return int(n)
}

// recoveryAlphabet leaves out look-alikes (0/o, 1/l/i).
const recoveryAlphabet = "abcdefghjkmnpqrstuvwxyz23456789"

// RecoveryCodes is how many codes a set has.
const RecoveryCodes = 10

func newRecoveryCode() string {
	n := len(recoveryAlphabet)
	limit := byte(256 / n * n) // bytes at or above this would favour some letters
	out := make([]byte, 0, 11)
	var buf [1]byte
	for len(out) < 11 {
		if len(out) == 5 {
			out = append(out, '-')
			continue
		}
		rand.Read(buf[:])
		if buf[0] >= limit {
			continue
		}
		out = append(out, recoveryAlphabet[int(buf[0])%n])
	}
	return string(out) // e.g. "k7mqp-3xtwa": about 49 bits
}

// NewRecoveryCodes replaces the subject's recovery codes with a new set and
// returns it, the only time the codes are seen.
func NewRecoveryCodes(db *gorm.DB, s MFASubject) ([]string, error) {
	codes := make([]string, RecoveryCodes)
	rows := make([]MFARecoveryCode, RecoveryCodes)
	for i := range codes {
		codes[i] = newRecoveryCode()
		h, err := bcrypt.GenerateFromPassword([]byte(codes[i]), bcrypt.DefaultCost)
		if err != nil {
			return nil, err
		}
		rows[i] = MFARecoveryCode{UserID: s.UserID, ExtensionID: s.ExtensionID, CodeHash: string(h)}
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := s.Scope(tx).Delete(&MFARecoveryCode{}).Error; err != nil {
			return err
		}
		return tx.Create(&rows).Error
	})
	if err != nil {
		return nil, err
	}
	return codes, nil
}

// normalizeRecovery accepts a code typed with or without its dash, in any
// case.
func normalizeRecovery(code string) string {
	c := strings.ToLower(strings.Join(strings.Fields(code), ""))
	c = strings.ReplaceAll(c, "-", "")
	if len(c) != 10 {
		return ""
	}
	return c[:5] + "-" + c[5:]
}

// UseRecoveryCode spends one of the subject's codes, reporting whether
// code was one.
func UseRecoveryCode(db *gorm.DB, s MFASubject, code string) bool {
	code = normalizeRecovery(code)
	if code == "" {
		return false
	}
	var rows []MFARecoveryCode
	s.Scope(db).Where("used_at IS NULL").Find(&rows)
	for _, r := range rows {
		if bcrypt.CompareHashAndPassword([]byte(r.CodeHash), []byte(code)) == nil {
			// Only one request can spend it.
			res := db.Model(&MFARecoveryCode{}).Where("id = ? AND used_at IS NULL", r.ID).Update("used_at", time.Now().UTC())
			return res.RowsAffected == 1
		}
	}
	return false
}

// RemoveMFA deletes the subject's factors and recovery codes.
func RemoveMFA(db *gorm.DB, s MFASubject) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := s.Scope(tx).Delete(&MFAFactor{}).Error; err != nil {
			return err
		}
		return s.Scope(tx).Delete(&MFARecoveryCode{}).Error
	})
}

// ---- Requiring it (step S3) ----

// TwoStepRequirement is a tenant's require_two_step value.
func TwoStepRequirement(db *gorm.DB, tenantID uint) string {
	return settingString(tenantLayers(db, tenantID), SettingsSignIn, SetSIRequireTwoStep)
}

// TwoStepRequired reports whether the account must sign in with a second
// step: system admins by the system setting, tenant users and portal
// sign-ins by their tenant's.
func TwoStepRequired(db *gorm.DB, user *User, ext *Extension) bool {
	switch {
	case user != nil && user.Role == RoleSystemAdmin:
		return settingBool(tenantLayers(db, 0), SettingsSignIn, SetSIRequireTwoStepSystemAdmins)
	case user != nil && user.TenantID != nil:
		r := TwoStepRequirement(db, *user.TenantID)
		return r == TwoStepEveryone || (r == TwoStepAdmins && user.Role == RoleTenantAdmin)
	case ext != nil:
		return TwoStepRequirement(db, ext.TenantID) == TwoStepEveryone
	}
	return false
}

// NeedsTwoStepSetup reports whether the account must set up two-step
// sign-in before it can do anything else.
func NeedsTwoStepSetup(db *gorm.DB, user *User, ext *Extension) bool {
	if !TwoStepRequired(db, user, ext) {
		return false
	}
	if user != nil {
		return !HasMFA(db, SubjectOfUser(user))
	}
	return !HasMFA(db, SubjectOfExtension(ext))
}

// TwoStepMissing counts the tenant's accounts that must have two-step
// sign-in and don't yet: tenant admins, and with "everyone" also users and
// extensions that can sign in to the portal (they have a web password).
func TwoStepMissing(db *gorm.DB, tenantID uint, requirement string) (admins, others int64) {
	if requirement == TwoStepOff || requirement == "" {
		return 0, 0
	}
	noFactor := "NOT EXISTS (SELECT 1 FROM mfa_factors f WHERE f.confirmed_at IS NOT NULL AND f.%s = %s.id)"
	db.Model(&User{}).Where("tenant_id = ? AND enabled = ? AND role = ?", tenantID, true, RoleTenantAdmin).
		Where(fmt.Sprintf(noFactor, "user_id", "users")).Count(&admins)
	if requirement != TwoStepEveryone {
		return admins, 0
	}
	var users, exts int64
	db.Model(&User{}).Where("tenant_id = ? AND enabled = ? AND role <> ?", tenantID, true, RoleTenantAdmin).
		Where(fmt.Sprintf(noFactor, "user_id", "users")).Count(&users)
	db.Model(&Extension{}).Where("tenant_id = ? AND enabled = ? AND web_password IS NOT NULL AND web_password <> ''", tenantID, true).
		Where(fmt.Sprintf(noFactor, "extension_id", "extensions")).Count(&exts)
	return admins, users + exts
}
