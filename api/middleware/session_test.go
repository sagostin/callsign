package middleware

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"callsign/config"
	"callsign/models"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time        { return c.t }
func (c *clock) add(d time.Duration)   { c.t = c.t.Add(d) }
func ptrUint(v uint) *uint             { return &v }
func sessionsOf(db *gorm.DB) (n int64) { db.Model(&models.AuthSession{}).Count(&n); return }

func newAuth(t *testing.T) (*AuthMiddleware, *gorm.DB, *clock) {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", uuid.NewString())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Discard, NowFunc: func() time.Time { return time.Now().UTC() }})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.AuthSession{}, &models.User{}, &models.Extension{}, &models.SettingValue{}); err != nil {
		t.Fatal(err)
	}
	// Near the real time: the models end only sessions that haven't expired
	clk := &clock{t: time.Now().UTC().Truncate(time.Second)}
	a := NewAuthMiddleware(&config.Config{JWTSecret: strings.Repeat("s", 32)}, db)
	a.now = clk.now
	return a, db, clk
}

func user(t *testing.T, db *gorm.DB, role models.UserRole) *models.User {
	u := &models.User{Username: "pat-" + uuid.NewString()[:6], Email: uuid.NewString() + "@example.com", Password: "x",
		Role: role, TenantID: ptrUint(1), Enabled: true}
	if err := db.Create(u).Error; err != nil {
		t.Fatal(err)
	}
	return u
}

func TestSessionEndsTokens(t *testing.T) {
	a, db, _ := newAuth(t)
	u := user(t, db, models.RoleTenantAdmin)
	s, tok, err := a.StartSession(nil, u, nil, models.SessionPassword)
	if err != nil {
		t.Fatal(err)
	}
	c, err := a.VerifyToken(tok)
	if err != nil || c.SessionID != s.Key || c.UserID != u.ID || c.Role != models.RoleTenantAdmin {
		t.Fatalf("fresh token: %+v %v", c, err)
	}
	// Signing out ends it at once on this instance (no wait for the cache).
	models.RevokeUserSessions(db, u.ID, "", models.RevokedLogout)
	if _, err := a.VerifyToken(tok); err != ErrSessionEnded {
		t.Fatalf("after sign-out: %v", err)
	}
	if _, _, err := a.Refresh(tok); err != ErrSessionEnded {
		t.Fatalf("refresh after sign-out: %v", err)
	}
}

func TestTokenWithoutSessionRefused(t *testing.T) {
	a, _, clk := newAuth(t)
	// A token from before sessions: same secret, no sid.
	old := jwt.NewWithClaims(jwt.SigningMethodHS256, &Claims{UserID: 1, Role: models.RoleSystemAdmin,
		RegisteredClaims: jwt.RegisteredClaims{Issuer: "callsign", ExpiresAt: jwt.NewNumericDate(clk.t.Add(time.Hour))}})
	tok, _ := old.SignedString([]byte(strings.Repeat("s", 32)))
	if _, err := a.VerifyToken(tok); err != ErrSessionEnded {
		t.Fatalf("token without a session: %v", err)
	}
	if _, _, err := a.Refresh(tok); err != ErrSessionEnded {
		t.Fatalf("refresh without a session: %v", err)
	}
	// Another secret is refused outright.
	bad, _ := old.SignedString([]byte(strings.Repeat("x", 32)))
	if _, err := a.VerifyToken(bad); err == nil {
		t.Fatal("a token signed with another secret was accepted")
	}
}

func TestEndedElsewhereSeenWithinCheck(t *testing.T) {
	a, db, clk := newAuth(t)
	u := user(t, db, models.RoleUser)
	s, tok, _ := a.StartSession(nil, u, nil, models.SessionPassword)
	// Another API instance ends it: only the database knows.
	db.Model(&models.AuthSession{}).Where("id = ?", s.ID).Update("revoked_at", clk.t)
	if _, err := a.VerifyToken(tok); err != nil {
		t.Fatalf("within the cache time the token still works: %v", err)
	}
	clk.add(sessionCheck + time.Second)
	if _, err := a.VerifyToken(tok); err != ErrSessionEnded {
		t.Fatalf("after the cache time: %v", err)
	}
}

func TestRefreshKeepsSessionAlive(t *testing.T) {
	a, db, clk := newAuth(t)
	u := user(t, db, models.RoleUser)
	_, tok, _ := a.StartSession(nil, u, nil, models.SessionPassword)

	// The token runs out after 15 minutes; the session doesn't.
	clk.add(AccessTokenTTL + time.Minute)
	if _, err := a.VerifyToken(tok); err == nil {
		t.Fatal("an expired token was accepted")
	}
	tok2, c, err := a.Refresh(tok)
	if err != nil || c.UserID != u.ID {
		t.Fatalf("refresh of an expired token in a live session: %v", err)
	}
	if _, err := a.VerifyToken(tok2); err != nil {
		t.Fatalf("refreshed token: %v", err)
	}

	// A role change shows in the next token.
	db.Model(u).Update("role", models.RoleTenantAdmin)
	_, c, _ = a.Refresh(tok2)
	if c.Role != models.RoleTenantAdmin {
		t.Fatalf("role after refresh: %s", c.Role)
	}

	// Used every 11 hours, it outlives the 12-hour idle limit...
	for i := 0; i < 5; i++ {
		clk.add(11 * time.Hour)
		if tok2, _, err = a.Refresh(tok2); err != nil {
			t.Fatalf("refresh %d: %v", i, err)
		}
	}
	// ...but not the 7-day limit (55 hours so far).
	clk.add(7*24*time.Hour - 55*time.Hour)
	if _, _, err := a.Refresh(tok2); err != ErrSessionEnded {
		t.Fatalf("after 7 days: %v", err)
	}
}

func TestIdleSessionEnds(t *testing.T) {
	a, db, clk := newAuth(t)
	u := user(t, db, models.RoleUser)
	_, tok, _ := a.StartSession(nil, u, nil, models.SessionPassword)
	clk.add(12*time.Hour + time.Minute)
	if _, _, err := a.Refresh(tok); err != ErrSessionEnded {
		t.Fatalf("after 12 idle hours: %v", err)
	}
}

func TestRefreshRefusesTurnedOffAccounts(t *testing.T) {
	a, db, _ := newAuth(t)
	u := user(t, db, models.RoleUser)
	_, tok, _ := a.StartSession(nil, u, nil, models.SessionPassword)
	db.Model(u).Update("enabled", false)
	if _, _, err := a.Refresh(tok); err != ErrSessionEnded {
		t.Fatalf("turned-off account: %v", err)
	}
	var s models.AuthSession
	db.First(&s)
	if s.RevokedAt == nil || s.RevokedReason != models.RevokedAccountOff {
		t.Fatalf("its session wasn't ended: %+v", s)
	}

	ext := &models.Extension{TenantID: 1, Extension: "1001", Enabled: true}
	db.Create(ext)
	_, etok, err := a.StartSession(nil, nil, ext, models.SessionPassword)
	if err != nil {
		t.Fatal(err)
	}
	c, err := a.VerifyToken(etok)
	if err != nil || c.ExtensionID == nil || *c.ExtensionID != ext.ID || c.UserID != 0 {
		t.Fatalf("extension token: %+v %v", c, err)
	}
	if _, _, err := a.Refresh(etok); err != nil {
		t.Fatalf("extension sessions refresh too: %v", err)
	}
	db.Model(ext).Update("enabled", false)
	if _, _, err := a.Refresh(etok); err != ErrSessionEnded {
		t.Fatalf("turned-off extension: %v", err)
	}
}

func TestSessionBelongsToItsSubject(t *testing.T) {
	a, db, clk := newAuth(t)
	u := user(t, db, models.RoleUser)
	other := user(t, db, models.RoleSystemAdmin)
	s, _, _ := a.StartSession(nil, u, nil, models.SessionPassword)
	// A token naming someone else's session (it would need the secret,
	// but the check holds anyway).
	forged := jwt.NewWithClaims(jwt.SigningMethodHS256, &Claims{UserID: other.ID, Role: models.RoleSystemAdmin, SessionID: s.Key,
		RegisteredClaims: jwt.RegisteredClaims{Issuer: "callsign", ExpiresAt: jwt.NewNumericDate(clk.t.Add(time.Minute))}})
	tok, _ := forged.SignedString([]byte(strings.Repeat("s", 32)))
	a.sessions = newSessionCache()
	if _, err := a.VerifyToken(tok); err != ErrSessionEnded {
		t.Fatalf("another subject's session: %v", err)
	}
}

func TestPurgeEndedSessions(t *testing.T) {
	a, db, _ := newAuth(t)
	u := user(t, db, models.RoleUser)
	a.now = func() time.Time { return time.Now().UTC().Add(-40 * 24 * time.Hour) }
	a.StartSession(nil, u, nil, models.SessionPassword) // ended 33 days ago
	a.now = func() time.Time { return time.Now().UTC() }
	a.StartSession(nil, u, nil, models.SessionPassword)
	if n, err := models.PurgeEndedSessions(db, time.Now()); err != nil || n != 1 || sessionsOf(db) != 1 {
		t.Fatalf("purged %d (%v), %d left", n, err, sessionsOf(db))
	}
}

func TestSignInLimiter(t *testing.T) {
	l := NewSignInLimiter()
	clk := &clock{t: time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)}
	l.now = clk.now
	acct := AccountKey("admin", "Example.com", " Pat ")
	if acct != AccountKey("admin", "example.com", "pat") {
		t.Fatal("account keys should ignore case and spaces")
	}
	for i := 1; i <= 4; i++ {
		if l.Failed(acct, "203.0.113.5") || l.Wait(acct, "203.0.113.5") != 0 {
			t.Fatalf("failure %d already waits", i)
		}
	}
	if !l.Failed(acct, "203.0.113.5") {
		t.Fatal("the fifth failure should lock")
	}
	if w := l.Wait(acct, "203.0.113.5"); w != 30*time.Second {
		t.Fatalf("wait after 5: %v", w)
	}
	l.Failed(acct, "203.0.113.5")
	if w := l.Wait(acct, "198.51.100.7"); w != time.Minute {
		t.Fatalf("wait after 6 (any address): %v", w)
	}
	for i := 0; i < 10; i++ {
		l.Failed(acct, "203.0.113.5")
	}
	if w := l.Wait(acct, ""); w != accountMaxWait {
		t.Fatalf("the wait stops growing at %v: %v", accountMaxWait, w)
	}
	// Other accounts aren't affected, and success clears this one.
	if w := l.Wait("admin|example.com|sam", "198.51.100.7"); w != 0 {
		t.Fatalf("another account waits %v", w)
	}
	l.Succeeded(acct)
	if w := l.Wait(acct, "198.51.100.7"); w != 0 {
		t.Fatalf("after success: %v", w)
	}
	// Failures age out of the window.
	for i := 0; i < 5; i++ {
		l.Failed("user|x|y", "")
	}
	clk.add(signInWindow + time.Second)
	if w := l.Wait("user|x|y", ""); w != 0 {
		t.Fatalf("after the window: %v", w)
	}

	// One address trying many accounts waits too.
	for i := 0; i < addressFree; i++ {
		l.Failed(fmt.Sprintf("user|x|n%d", i), "192.0.2.9")
	}
	if w := l.Wait("user|x|fresh", "192.0.2.9"); w <= 0 || w > signInWindow {
		t.Fatalf("busy address waits %v", w)
	}
	if !strings.Contains(WaitMessage(90*time.Second), "2 minutes") || !strings.Contains(WaitMessage(10*time.Second), "11 seconds") {
		t.Fatal(WaitMessage(90 * time.Second))
	}
}

// A database that can't be asked doesn't end sign-ins, nor is that remembered.
func TestDatabaseAwayKeepsSessions(t *testing.T) {
	a, db, _ := newAuth(t)
	u := user(t, db, models.RoleTenantAdmin)
	_, tok, err := a.StartSession(nil, u, nil, models.SessionPassword)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("ALTER TABLE auth_sessions RENAME TO away").Error; err != nil {
		t.Fatal(err)
	}
	a.sessions = newSessionCache()
	if _, err := a.VerifyToken(tok); !errors.Is(err, ErrNotNow) {
		t.Fatalf("verify: %v", err)
	}
	if _, _, err := a.Refresh(tok); !errors.Is(err, ErrNotNow) {
		t.Fatalf("refresh: %v", err)
	}
	if err := db.Exec("ALTER TABLE away RENAME TO auth_sessions").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := a.VerifyToken(tok); err != nil {
		t.Fatalf("back again: %v", err)
	}
}
