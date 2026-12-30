package models

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Single sign-on with OpenID Connect (step S4 of SIGN_IN_SECURITY_DESIGN.md).
//
// A tenant signs its people in through its own identity provider; the
// system can have one for system admins. A person is linked to a user by
// the provider's subject (sub), so a changed email doesn't make a new
// account. The provider's ID token isn't stored.

// Identity provider types. The type only fills in defaults and turns on
// a provider's quirks.
const (
	IdPGeneric = "oidc"
	IdPEntra   = "entra"
	IdPGoogle  = "google"
	IdPOkta    = "okta"
)

// What happens to someone the provider vouches for who has no account.
const (
	IdPMatchOnly = "match_only" // only existing users with the same email
	IdPCreate    = "create"     // created as users on first sign-in
)

// GoogleIssuer is Google's one issuer.
const GoogleIssuer = "https://accounts.google.com"

// Session methods for single sign-on. "sso+mfa" is a provider that says it
// checked a second factor (amr); "sso+totp" and "sso+recovery" are a CallSign
// code after the provider.
const (
	SessionSSO         = "sso"
	SessionSSOMFA      = "sso+mfa"
	SessionSSOTOTP     = "sso+totp"
	SessionSSORecovery = "sso+recovery"
)

// IsSSOMethod reports whether a session method is a single sign-on.
func IsSSOMethod(m string) bool { return m == SessionSSO || strings.HasPrefix(m, "sso+") }

// IdentityProvider is an OpenID Connect provider people sign in through.
type IdentityProvider struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	// NULL is the system's provider, for system admins.
	TenantID *uint `json:"tenant_id" gorm:"index"`

	Name    string `json:"name" gorm:"not null"`
	Type    string `json:"type" gorm:"size:16;not null;default:'oidc'"`
	Enabled bool   `json:"enabled" gorm:"not null;default:true"`

	// The connection. The secret is sealed and never sent back.
	Issuer                string `json:"issuer" gorm:"not null"`
	ClientID              string `json:"client_id" gorm:"not null"`
	ClientSecretEncrypted string `json:"-"`

	// Who may sign in: emails in these domains (comma-separated; empty is
	// any domain the provider vouches for).
	AllowedDomains string `json:"allowed_domains"`

	// NewUsers is match_only or create. The system's provider only matches.
	NewUsers string `json:"new_users" gorm:"size:16;not null;default:'match_only'"`
	// PermissionGroupID is the group admins created here start in; null is
	// full access.
	PermissionGroupID *uint `json:"permission_group_id"`

	// Roles from groups, off while AdminGroups is empty. With it set, a
	// member of any of these groups (comma-separated, as the provider names
	// them: Entra sends object ids) is a tenant admin, and anyone else a user.
	GroupsClaim string `json:"groups_claim"`
	AdminGroups string `json:"admin_groups"`
}

func (p *IdentityProvider) BeforeCreate(tx *gorm.DB) error {
	if p.UUID == uuid.Nil {
		p.UUID = uuid.New()
	}
	return nil
}

// Domains is AllowedDomains as a lower-case list.
func (p *IdentityProvider) Domains() []string { return splitList(p.AllowedDomains) }

// AdminGroupList is AdminGroups as a list.
func (p *IdentityProvider) AdminGroupList() []string {
	var out []string
	for _, g := range strings.Split(p.AdminGroups, ",") {
		if g = strings.TrimSpace(g); g != "" {
			out = append(out, g)
		}
	}
	return out
}

// Groups is the claim that lists a person's groups.
func (p *IdentityProvider) Groups() string {
	if p.GroupsClaim != "" {
		return p.GroupsClaim
	}
	return "groups"
}

func splitList(s string) []string {
	var out []string
	for _, d := range strings.Split(s, ",") {
		if d = strings.ToLower(strings.TrimSpace(d)); d != "" {
			out = append(out, strings.TrimPrefix(d, "@"))
		}
	}
	return out
}

// UserIdentity links a user to a person at a provider.
type UserIdentity struct {
	ID         uint      `json:"id" gorm:"primaryKey"`
	CreatedAt  time.Time `json:"created_at"`
	UserID     uint      `json:"user_id" gorm:"index;not null"`
	ProviderID uint      `json:"provider_id" gorm:"uniqueIndex:idx_identity_subject;not null"`
	Subject    string    `json:"subject" gorm:"uniqueIndex:idx_identity_subject;not null"`
	Email      string    `json:"email"`
	LastUsedAt time.Time `json:"last_used_at"`
}

// SSOSignIn is a single sign-on in progress. A "start" row holds what the
// callback checks (state, nonce, PKCE verifier) for 10 minutes; the callback
// swaps it for an "exchange" row, whose one-time code the UI trades for the
// token within 2 minutes. Only hashes of the state and code are kept.
type SSOSignIn struct {
	ID          uint `gorm:"primaryKey"`
	CreatedAt   time.Time
	Kind        string `gorm:"size:16;not null"`
	KeyHash     string `gorm:"size:64;uniqueIndex;not null"`
	ProviderID  uint   `gorm:"not null"`
	Nonce       string
	Verifier    string
	RedirectURI string
	To          string `gorm:"size:16"` // admin or user: which sign-in page started it
	UserID      uint
	Method      string    `gorm:"size:32"`
	ExpiresAt   time.Time `gorm:"index;not null"`
}

const (
	SSOStart    = "start"
	SSOExchange = "exchange"
)

// SSOKeyHash is how a state or exchange code is looked up.
func SSOKeyHash(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// PurgeSSOSignIns removes sign-ins that were never finished.
func PurgeSSOSignIns(db *gorm.DB, now time.Time) (int64, error) {
	r := db.Where("expires_at < ?", now.UTC()).Delete(&SSOSignIn{})
	return r.RowsAffected, r.Error
}

// Password sign-in modes (Tenant.PasswordSignIn).
const (
	PasswordSignInAllowed = "allowed"
	PasswordSignInSSOOnly = "sso_only"
)

// SSOOnly reports whether the tenant signs in with SSO only. It needs an
// identity provider that's on: without one, passwords work, so turning the
// provider off (or deleting it) can't lock everyone out.
func SSOOnly(db *gorm.DB, tenantID uint) bool {
	var t Tenant
	if db.Select("id", "password_sign_in").First(&t, tenantID).Error != nil || t.PasswordSignIn != PasswordSignInSSOOnly {
		return false
	}
	var n int64
	db.Model(&IdentityProvider{}).Where("tenant_id = ? AND enabled = ?", tenantID, true).Count(&n)
	return n > 0
}

// PasswordRefused reports whether a user may not sign in, or reset their
// password, with a password: their tenant signs in with SSO only and they
// aren't an emergency access admin. System admins sign in as before.
func PasswordRefused(db *gorm.DB, u *User) bool {
	if u.TenantID == nil || u.Role == RoleSystemAdmin || u.BreakGlass {
		return false
	}
	return SSOOnly(db, *u.TenantID)
}
