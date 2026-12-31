package middleware

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v5"
	"gorm.io/gorm"
)

// Sessions (docs/SIGN_IN_SECURITY_DESIGN.md, step S1): each sign-in is an
// AuthSession row. Its tokens are short and name it; a client renews its
// token while the session lives, and anything that ends the session (sign
// out, a password change, an admin) stops its tokens within sessionCheck.

// AccessTokenTTL is how long one token lasts; the UI renews it before then.
const AccessTokenTTL = 15 * time.Minute

// sessionCheck is how long a session's state is trusted from memory. An
// end on this instance takes effect at once (OnSessionsRevoked); on others,
// within this.
const sessionCheck = 30 * time.Second

// ErrSessionEnded: the token's session was ended, or ran out.
var ErrSessionEnded = errors.New("this sign-in has ended; sign in again")

// ErrNotNow: the database can't be asked, so nobody knows whether the session
// is alive. It isn't ended: whoever asks should try again.
var ErrNotNow = errors.New("sign-ins can't be checked at the moment")

// ErrSetupOnly: the session can only set up two-step sign-in.
var ErrSetupOnly = errors.New("set up two-step sign-in first")

// SetupRequiredCode is the "code" of the 403 a setup-only session gets
// anywhere else, for the UI to send the person to the setup page.
const SetupRequiredCode = "two_step_setup_required"

// setupRoute reports whether a setup-only session may use the request's
// route: who am I, sign out, and setting up two-step sign-in.
func setupRoute(c *fiber.Ctx) bool {
	p := strings.TrimSuffix(strings.TrimPrefix(c.Path(), "/api"), "/")
	switch {
	case p == "/auth/me" && c.Method() == fiber.MethodGet,
		p == "/auth/logout",
		p == "/auth/mfa" && c.Method() == fiber.MethodGet,
		p == "/auth/mfa/totp",
		strings.HasPrefix(p, "/auth/mfa/totp/") && strings.HasSuffix(p, "/confirm"):
		return true
	}
	return false
}

// GetSessionID is the request's session key ("" for API keys).
func GetSessionID(c *fiber.Ctx) string {
	s, _ := c.Locals("session_id").(string)
	return s
}

// StartSession records a sign-in for a user or an extension and returns
// the session and its first token. c, when given, supplies the client's
// address and browser.
func (a *AuthMiddleware) StartSession(c *fiber.Ctx, user *models.User, ext *models.Extension, method string) (*models.AuthSession, string, error) {
	now := a.now()
	idle, max := models.SessionLifetimes(a.DB)
	s := &models.AuthSession{Key: models.NewSessionKey(), Method: method,
		LastSeenAt: now, IdleUntil: now.Add(idle), ExpiresAt: now.Add(max)}
	if s.IdleUntil.After(s.ExpiresAt) {
		s.IdleUntil = s.ExpiresAt
	}
	switch {
	case user != nil:
		id := user.ID
		s.UserID, s.TenantID = &id, user.TenantID
	case ext != nil:
		id, tid := ext.ID, ext.TenantID
		s.ExtensionID, s.TenantID = &id, &tid
	default:
		return nil, "", errors.New("a session needs a user or an extension")
	}
	// A password sign-in to an account that must have two-step sign-in and
	// has none yet can only set it up.
	// A provider that checked a second factor (sso+mfa) meets the
	// requirement; a plain password or provider sign-in doesn't.
	s.SetupOnly = (method == models.SessionPassword || method == models.SessionSSO) && models.NeedsTwoStepSetup(a.DB, user, ext)
	if c != nil {
		s.IP = c.IP()
		s.UserAgent = truncate(string(c.Request().Header.UserAgent()), 300)
	}
	if err := a.DB.Create(s).Error; err != nil {
		return nil, "", err
	}
	tok, err := a.tokenFor(s, user, ext)
	if err != nil {
		return nil, "", err
	}
	a.sessions.put(s.Key, true, now)
	return s, tok, nil
}

// tokenFor signs a short token for a live session.
func (a *AuthMiddleware) tokenFor(s *models.AuthSession, user *models.User, ext *models.Extension) (string, error) {
	now := a.now()
	exp := now.Add(AccessTokenTTL)
	if exp.After(s.ExpiresAt) {
		exp = s.ExpiresAt
	}
	claims := &Claims{SessionID: s.Key, Setup: s.SetupOnly, RegisteredClaims: jwt.RegisteredClaims{
		ExpiresAt: jwt.NewNumericDate(exp), IssuedAt: jwt.NewNumericDate(now), Issuer: "callsign"}}
	if user != nil {
		claims.UserID, claims.Username, claims.Email, claims.Role, claims.TenantID =
			user.ID, user.Username, user.Email, user.Role, user.TenantID
	} else {
		tid, eid := ext.TenantID, ext.ID
		claims.Username, claims.Role, claims.TenantID, claims.ExtensionID = ext.Extension, models.RoleUser, &tid, &eid
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(a.Config.JWTSecret))
}

// sessionLive checks the token's session, from memory when it was checked
// recently. Each check from the database also counts as use.
func (a *AuthMiddleware) sessionLive(claims *Claims) error {
	if claims.SessionID == "" {
		return ErrSessionEnded // issued before sessions: sign in again
	}
	now := a.now()
	if live, ok := a.sessions.get(claims.SessionID, now); ok {
		if !live {
			return ErrSessionEnded
		}
		return nil
	}
	s, err := a.loadSession(claims.SessionID)
	if errors.Is(err, ErrNotNow) {
		return err
	}
	if err != nil || !owns(s, claims) || !s.Live(now) {
		a.sessions.put(claims.SessionID, false, now)
		return ErrSessionEnded
	}
	a.touch(s, now)
	a.sessions.put(claims.SessionID, true, now)
	return nil
}

func (a *AuthMiddleware) loadSession(key string) (*models.AuthSession, error) {
	var s models.AuthSession
	if err := a.DB.Where("key = ?", key).First(&s).Error; err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("%w: %v", ErrNotNow, err)
		}
		return nil, err
	}
	return &s, nil
}

// owns reports whether the session is the one the token's subject holds.
func owns(s *models.AuthSession, c *Claims) bool {
	if c.ExtensionID != nil {
		return s.ExtensionID != nil && *s.ExtensionID == *c.ExtensionID
	}
	return s.UserID != nil && *s.UserID == c.UserID
}

// touch moves a session's idle limit on (at most once a minute).
func (a *AuthMiddleware) touch(s *models.AuthSession, now time.Time) {
	if now.Sub(s.LastSeenAt) < time.Minute {
		return
	}
	until := s.IdleLimit(a.DB, now)
	a.DB.Model(&models.AuthSession{}).Where("id = ? AND revoked_at IS NULL", s.ID).
		Updates(map[string]interface{}{"last_seen_at": now, "idle_until": until})
	s.LastSeenAt, s.IdleUntil = now, until
}

// Refresh gives a new token for a live session. The old token may have
// expired (a tab asleep for an hour still holds its session); its
// signature must be good and its session alive. The account is read
// again, so a changed role or name applies.
func (a *AuthMiddleware) Refresh(tokenString string) (string, *Claims, error) {
	claims, err := a.parse(tokenString, false)
	if err != nil {
		return "", nil, err
	}
	if claims.SessionID == "" {
		return "", nil, ErrSessionEnded
	}
	now := a.now()
	s, err := a.loadSession(claims.SessionID)
	if errors.Is(err, ErrNotNow) {
		return "", nil, err
	}
	if err != nil || !owns(s, claims) || !s.Live(now) {
		return "", nil, ErrSessionEnded
	}
	var user *models.User
	var ext *models.Extension
	if s.UserID != nil {
		var u models.User
		err := a.DB.First(&u, *s.UserID).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return "", nil, fmt.Errorf("%w: %v", ErrNotNow, err)
		}
		if err != nil || !u.Enabled {
			models.RevokeSessions(a.DB, keyIs(s.Key), models.RevokedAccountOff)
			return "", nil, ErrSessionEnded
		}
		user = &u
	} else {
		var e models.Extension
		err := a.DB.Where("id = ? AND enabled = true", *s.ExtensionID).First(&e).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return "", nil, fmt.Errorf("%w: %v", ErrNotNow, err)
		}
		if err != nil ||
			!models.EffectivePermissionsOf(a.DB, &e).Portal {
			models.RevokeSessions(a.DB, keyIs(s.Key), models.RevokedAccountOff)
			return "", nil, ErrSessionEnded
		}
		ext = &e
	}
	// No longer setup-only once two-step sign-in is set up, or no longer
	// required.
	if s.SetupOnly && !models.NeedsTwoStepSetup(a.DB, user, ext) {
		a.DB.Model(s).Update("setup_only", false)
		s.SetupOnly = false
	}
	a.touch(s, now)
	tok, err := a.tokenFor(s, user, ext)
	if err != nil {
		return "", nil, err
	}
	a.sessions.put(s.Key, true, now)
	fresh, _ := a.parse(tok, true)
	return tok, fresh, nil
}

func keyIs(key string) func(*gorm.DB) *gorm.DB {
	return func(q *gorm.DB) *gorm.DB { return q.Where("key = ?", key) }
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// sessionCache remembers recent session checks.
type sessionCache struct {
	mu sync.Mutex
	m  map[string]sessionEntry
}

type sessionEntry struct {
	live bool
	at   time.Time
}

func newSessionCache() *sessionCache { return &sessionCache{m: map[string]sessionEntry{}} }

func (c *sessionCache) get(key string, now time.Time) (live, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[key]
	if !ok || now.Sub(e.at) > sessionCheck {
		return false, false
	}
	return e.live, true
}

func (c *sessionCache) put(key string, live bool, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.m) > 50000 { // a bound, not an expected size
		for k, e := range c.m {
			if now.Sub(e.at) > sessionCheck {
				delete(c.m, k)
			}
		}
	}
	c.m[key] = sessionEntry{live: live, at: now}
}

func (c *sessionCache) forget(keys []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	for _, k := range keys {
		c.m[k] = sessionEntry{live: false, at: now.Add(24 * time.Hour)} // ended for good
	}
}
