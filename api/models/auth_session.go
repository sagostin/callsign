package models

import (
	"crypto/rand"
	"encoding/base64"
	"sync"
	"time"

	"gorm.io/gorm"
)

// AuthSession is one sign-in: every token names one (its sid claim), and a
// token whose session has ended is refused. See
// docs/SIGN_IN_SECURITY_DESIGN.md, step S1.
type AuthSession struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"-"`

	// Key is the sid in the session's tokens.
	Key string `json:"-" gorm:"uniqueIndex;size:64;not null"`

	// Whose it is: a user, or an extension's portal sign-in.
	UserID      *uint `json:"user_id,omitempty" gorm:"index"`
	ExtensionID *uint `json:"extension_id,omitempty" gorm:"index"`
	TenantID    *uint `json:"tenant_id,omitempty" gorm:"index"`

	// Method is how it started: password (S2 adds password+totp, S4 sso).
	Method    string `json:"method" gorm:"size:32"`
	IP        string `json:"ip" gorm:"size:64"`
	UserAgent string `json:"user_agent" gorm:"size:300"`

	LastSeenAt time.Time `json:"last_seen_at"`
	// IdleUntil moves on with use; ExpiresAt is fixed at sign-in.
	IdleUntil     time.Time  `json:"idle_until"`
	ExpiresAt     time.Time  `json:"expires_at" gorm:"index"`
	RevokedAt     *time.Time `json:"revoked_at,omitempty" gorm:"index"`
	RevokedReason string     `json:"revoked_reason,omitempty" gorm:"size:64"`
	// SetupOnly: two-step sign-in is required and the account has none
	// yet, so the session can only set it up (step S3).
	SetupOnly bool `json:"setup_only" gorm:"not null;default:false"`
	// RingsClosed: its app rings while closed, so not being used doesn't
	// end it (SetSIRingClosed).
	RingsClosed bool `json:"-" gorm:"not null;default:false"`
}

// Session methods.
const SessionPassword = "password"

// Why sessions end.
const (
	RevokedLogout         = "signed out"
	RevokedPassword       = "password changed"
	RevokedByAdmin        = "signed out by an admin"
	RevokedBySelf         = "signed out from another session"
	RevokedAccountChanged = "account changed"
	RevokedAccountOff     = "account turned off"
	RevokedAccountDeleted = "account deleted"
	RevokedTenantOff      = "tenant turned off"
	RevokedSSOOnly        = "password sign-in turned off"
)

// Live reports whether the session can still be used at now.
func (s *AuthSession) Live(now time.Time) bool {
	return s.RevokedAt == nil && now.Before(s.ExpiresAt) && now.Before(s.IdleUntil)
}

// NewSessionKey makes a random session key.
func NewSessionKey() string {
	b := make([]byte, 24)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

var (
	revokedMu        sync.Mutex
	revokedListeners []func(keys []string)
)

// OnSessionsRevoked adds a listener for the keys of sessions just ended,
// so a cache of live sessions (the auth middleware's, open WebSockets) can
// drop them at once rather than when its entries run out.
func OnSessionsRevoked(fn func(keys []string)) {
	revokedMu.Lock()
	defer revokedMu.Unlock()
	revokedListeners = append(revokedListeners, fn)
}

func sessionsRevoked(keys []string) {
	revokedMu.Lock()
	ls := append([]func([]string){}, revokedListeners...)
	revokedMu.Unlock()
	for _, fn := range ls {
		fn(keys)
	}
}

// RevokeSessions ends the live sessions q selects (a query on AuthSession)
// and returns how many.
func RevokeSessions(db *gorm.DB, q func(*gorm.DB) *gorm.DB, reason string) int {
	var keys []string
	now := time.Now().UTC() // UTC: SQLite (the tests) compares times as text
	live := q(db.Model(&AuthSession{})).Where("revoked_at IS NULL AND expires_at > ?", now)
	if live.Pluck("key", &keys).Error != nil || len(keys) == 0 {
		return 0
	}
	db.Model(&AuthSession{}).Where("key IN ? AND revoked_at IS NULL", keys).
		Updates(map[string]interface{}{"revoked_at": now, "revoked_reason": reason})
	sessionsRevoked(keys)
	return len(keys)
}

// RevokeUserSessions ends a user's sessions, apart from keep (a session
// key, or "").
func RevokeUserSessions(db *gorm.DB, userID uint, keep, reason string) int {
	return RevokeSessions(db, func(q *gorm.DB) *gorm.DB {
		q = q.Where("user_id = ?", userID)
		if keep != "" {
			q = q.Where("key <> ?", keep)
		}
		return q
	}, reason)
}

// RevokeExtensionSessions ends an extension's portal sessions, apart from
// keep.
func RevokeExtensionSessions(db *gorm.DB, extensionID uint, keep, reason string) int {
	return RevokeSessions(db, func(q *gorm.DB) *gorm.DB {
		q = q.Where("extension_id = ?", extensionID)
		if keep != "" {
			q = q.Where("key <> ?", keep)
		}
		return q
	}, reason)
}

// RevokeTenantSessions ends every session of a tenant's users and
// extensions. System admins working in the tenant keep theirs.
func RevokeTenantSessions(db *gorm.DB, tenantID uint, reason string) int {
	return RevokeSessions(db, func(q *gorm.DB) *gorm.DB { return q.Where("tenant_id = ?", tenantID) }, reason)
}

// sessionKeep is how long ended sessions stay listed.
const sessionKeep = 30 * 24 * time.Hour

// PurgeEndedSessions removes sessions that ended more than 30 days ago.
func PurgeEndedSessions(db *gorm.DB, now time.Time) (int64, error) {
	cut := now.UTC().Add(-sessionKeep)
	r := db.Where("expires_at < ? OR idle_until < ? OR revoked_at < ?", cut, cut, cut).Delete(&AuthSession{})
	return r.RowsAffected, r.Error
}
