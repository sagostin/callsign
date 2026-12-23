package middleware

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"callsign/models"
	"callsign/services/apikeys"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// The public API (/api/v1) is called with API keys, never a portal login.
// Its errors are RFC 7807 problems.

// Problem answers with an RFC 7807 problem: code is a stable machine
// name ("insufficient_scope"), detail a sentence for people.
func Problem(c *fiber.Ctx, status int, code, detail string) error {
	c.Set("Content-Type", "application/problem+json")
	return c.Status(status).JSON(fiber.Map{
		"type": "https://callsign.dev/problems/" + code, "title": problemTitle(status),
		"status": status, "code": code, "detail": detail,
	})
}

func problemTitle(status int) string {
	switch status {
	case 400:
		return "Bad request"
	case 401:
		return "Unauthorized"
	case 403:
		return "Forbidden"
	case 404:
		return "Not found"
	case 409:
		return "Conflict"
	case 410:
		return "Gone"
	case 413:
		return "Payload too large"
	case 422:
		return "Unprocessable request"
	case 429:
		return "Too many requests"
	case 503:
		return "Service unavailable"
	}
	if status >= 500 {
		return "Server error"
	}
	return "Error"
}

// GetAPIKey is the request's API key, or nil.
func GetAPIKey(c *fiber.Ctx) *models.APIKey {
	k, _ := c.Locals("api_key").(*models.APIKey)
	return k
}

// RequireAPIKey checks the request's API key (Authorization: Bearer
// csk_…) and scopes the request to its tenant.
func RequireAPIKey(db *gorm.DB, limiter *RateLimiter) fiber.Handler {
	return func(c *fiber.Ctx) error {
		parts := strings.SplitN(c.Get("Authorization"), " ", 2)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "bearer") {
			c.Set("WWW-Authenticate", `Bearer realm="callsign"`)
			return Problem(c, 401, "unauthorized", "Send an API key as Authorization: Bearer csk_…")
		}
		token := strings.TrimSpace(parts[1])
		prefix := apikeys.Parse(token)
		if prefix == "" {
			return Problem(c, 401, "invalid_key", "That isn't an API key. Portal logins can't be used with the public API.")
		}
		var key models.APIKey
		if err := db.Where("prefix = ?", prefix).First(&key).Error; err != nil || !apikeys.Matches(token, key.SecretHash) {
			return Problem(c, 401, "invalid_key", "The API key isn't valid")
		}
		now := time.Now()
		switch {
		case key.RevokedAt != nil:
			return Problem(c, 401, "key_revoked", "The API key was revoked")
		case key.ExpiresAt != nil && now.After(*key.ExpiresAt):
			return Problem(c, 401, "key_expired", "The API key has expired")
		}
		ip := apikeys.ClientIP(c.IP(), c.Get("X-Forwarded-For"))
		if !apikeys.IPAllowed(ip, key.AllowedIPs) {
			return Problem(c, 403, "ip_not_allowed", "The API key can't be used from "+ip)
		}
		var tenant models.Tenant
		if err := db.Select("id", "enabled").First(&tenant, key.TenantID).Error; err != nil || !tenant.Enabled {
			return Problem(c, 403, "tenant_disabled", "The tenant is turned off")
		}
		if limiter != nil {
			ok, remaining, wait := limiter.Take(key.ID)
			c.Set("RateLimit-Limit", strconv.Itoa(limiter.Burst))
			c.Set("RateLimit-Remaining", strconv.Itoa(remaining))
			if !ok {
				secs := strconv.Itoa(int(math.Ceil(wait.Seconds())))
				c.Set("Retry-After", secs)
				c.Set("RateLimit-Reset", secs)
				return Problem(c, 429, "rate_limited", "Too many requests for this API key; slow down")
			}
		}
		// Last use, at most once a minute per key.
		db.Model(&models.APIKey{}).Where("id = ? AND (last_used_at IS NULL OR last_used_at < ?)", key.ID, now.Add(-time.Minute)).
			Updates(map[string]interface{}{"last_used_at": now, "last_used_ip": ip})

		c.Locals("api_key", &key)
		c.Locals("auth_kind", "api_key")
		c.Locals("tenant_id", key.TenantID)
		c.Locals("user_id", uint(0))
		return c.Next()
	}
}

// HasScope reports whether the request's key has scope.
func HasScope(c *fiber.Ctx, scope string) bool {
	if k := GetAPIKey(c); k != nil {
		for _, s := range k.Scopes {
			if s == scope {
				return true
			}
		}
	}
	return false
}

// RequireScope rejects requests whose key has none of scopes.
func RequireScope(scopes ...string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		for _, s := range scopes {
			if HasScope(c, s) {
				return c.Next()
			}
		}
		return Problem(c, 403, "insufficient_scope", "The API key needs the "+strings.Join(scopes, " or ")+" scope")
	}
}

// RateLimiter is a token bucket per API key.
type RateLimiter struct {
	Rate  float64 // tokens a second
	Burst int
	mu    sync.Mutex
	b     map[uint]*bucket
}

type bucket struct {
	tokens float64
	at     time.Time
}

// NewRateLimiter allows rate requests a second per key, with bursts up
// to burst.
func NewRateLimiter(rate float64, burst int) *RateLimiter {
	return &RateLimiter{Rate: rate, Burst: burst, b: map[uint]*bucket{}}
}

// Take spends a token for key: whether it may go ahead, the tokens left
// and, when not, how long until the next one.
func (l *RateLimiter) Take(key uint) (bool, int, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	b := l.b[key]
	if b == nil {
		b = &bucket{tokens: float64(l.Burst), at: now}
		l.b[key] = b
	}
	b.tokens = math.Min(float64(l.Burst), b.tokens+now.Sub(b.at).Seconds()*l.Rate)
	b.at = now
	if b.tokens < 1 {
		return false, 0, time.Duration((1 - b.tokens) / l.Rate * float64(time.Second))
	}
	b.tokens--
	return true, int(b.tokens), 0
}

// idempotencyTTL is how long a POST's answer is kept for retries.
const idempotencyTTL = 24 * time.Hour

// Idempotent replays the first answer to a POST retried with the same
// Idempotency-Key, so a client that lost the answer can retry safely.
// The same key with a different request is refused, and so is a retry
// while the first request is still running. Server errors aren't kept.
func Idempotent(db *gorm.DB) fiber.Handler {
	return func(c *fiber.Ctx) error {
		idem := strings.TrimSpace(c.Get("Idempotency-Key"))
		key := GetAPIKey(c)
		if c.Method() != fiber.MethodPost || idem == "" || key == nil {
			return c.Next()
		}
		if len(idem) > 255 {
			return Problem(c, 400, "invalid_idempotency_key", "The Idempotency-Key can be at most 255 characters")
		}
		hash, err := requestHash(c)
		if err != nil {
			return Problem(c, 400, "invalid_request", "The request body can't be read")
		}
		db.Where("api_key_id = ? AND key = ? AND created_at < ?", key.ID, idem, time.Now().Add(-idempotencyTTL)).Delete(&models.APIIdempotency{})
		row := models.APIIdempotency{APIKeyID: key.ID, Key: idem, RequestHash: hash}
		if err := db.Create(&row).Error; err != nil {
			var prev models.APIIdempotency
			if db.Where("api_key_id = ? AND key = ?", key.ID, idem).First(&prev).Error != nil {
				return Problem(c, 500, "server_error", "The request couldn't be recorded")
			}
			switch {
			case prev.RequestHash != hash:
				return Problem(c, 422, "idempotency_key_reused", "This Idempotency-Key was used for a different request")
			case prev.Status == 0:
				return Problem(c, 409, "request_in_progress", "A request with this Idempotency-Key is still being handled")
			}
			c.Set("Idempotent-Replayed", "true")
			c.Set("Content-Type", prev.ContentType)
			return c.Status(prev.Status).Send(prev.Body)
		}
		err = c.Next()
		status := c.Response().StatusCode()
		if err != nil || status >= 500 {
			db.Delete(&row)
			return err
		}
		db.Model(&row).Updates(map[string]interface{}{
			"status": status, "content_type": string(c.Response().Header.ContentType()),
			"body": append([]byte(nil), c.Response().Body()...),
		})
		return nil
	}
}

// requestHash identifies a request's content. Multipart bodies are
// hashed by their fields and files, not their bytes, since a client's
// retry may use a new boundary.
func requestHash(c *fiber.Ctx) (string, error) {
	h := sha256.New()
	io.WriteString(h, c.Method()+" "+c.Path()+"\n")
	if !strings.HasPrefix(string(c.Request().Header.ContentType()), "multipart/") {
		h.Write(c.Body())
		return hex.EncodeToString(h.Sum(nil)), nil
	}
	form, err := c.MultipartForm()
	if err != nil {
		return "", err
	}
	keys := make([]string, 0, len(form.Value))
	for k := range form.Value {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		io.WriteString(h, k+"="+strings.Join(form.Value[k], "\x00")+"\n")
	}
	fkeys := make([]string, 0, len(form.File))
	for k := range form.File {
		fkeys = append(fkeys, k)
	}
	sort.Strings(fkeys)
	for _, k := range fkeys {
		for _, f := range form.File[k] {
			io.WriteString(h, k+":"+f.Filename+"\n")
			r, err := f.Open()
			if err != nil {
				return "", err
			}
			_, err = io.Copy(h, r)
			r.Close()
			if err != nil {
				return "", errors.New("unreadable file")
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
