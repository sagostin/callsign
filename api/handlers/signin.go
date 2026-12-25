package handlers

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// Sign-in plumbing shared by the three sign-in routes: attempt limits,
// sessions, and the audit trail (docs/SIGN_IN_SECURITY_DESIGN.md, S1).

// signInWait refuses a sign-in while its account or address is waiting
// after too many failures: blocked is true when it has answered.
func (h *Handler) signInWait(c *fiber.Ctx, account string) (blocked bool, err error) {
	if h.Auth == nil || h.Auth.Limits == nil {
		return false, nil
	}
	if w := h.Auth.Limits.Wait(account, c.IP()); w > 0 {
		c.Set("Retry-After", strconv.Itoa(int(w.Seconds())+1))
		return true, c.Status(http.StatusTooManyRequests).JSON(fiber.Map{"error": middleware.WaitMessage(w)})
	}
	return false, nil
}

// signInFailed counts a failed attempt and records a lock.
func (h *Handler) signInFailed(c *fiber.Ctx, account, name string, tenantID uint) {
	if h.Auth == nil || h.Auth.Limits == nil {
		return
	}
	if h.Auth.Limits.Failed(account, c.IP()) {
		h.logWarn("AUTH", "Sign-in paused after repeated failures", h.reqFields(c, map[string]interface{}{"username": name}))
		models.CreateAuditLog(h.DB, tenantID, 0, name, "", c.IP(), string(c.Request().Header.UserAgent()),
			models.AuditActionLogin, "sign_in", "", false, nil, map[string]string{"event": "paused after repeated failures"})
	}
}

// startSession records a successful sign-in and returns its first token.
// The session may be setup-only (setup is true): two-step sign-in is
// required and the account has none yet.
func (h *Handler) startSession(c *fiber.Ctx, account string, user *models.User, ext *models.Extension, method string) (tok string, setup bool, err error) {
	h.Auth.Limits.Succeeded(account)
	s, tok, err := h.Auth.StartSession(c, user, ext, method)
	if err != nil {
		return "", false, err
	}
	var tenantID, userID uint
	name, role := "", ""
	if user != nil {
		if user.TenantID != nil {
			tenantID = *user.TenantID
		}
		userID, name, role = user.ID, user.Username, string(user.Role)
	} else {
		tenantID, name, role = ext.TenantID, ext.Extension, string(models.RoleUser)
	}
	models.CreateAuditLog(h.DB, tenantID, userID, name, role, c.IP(), string(c.Request().Header.UserAgent()),
		models.AuditActionLogin, "sign_in", "", true, nil, map[string]interface{}{"method": method, "setup_only": s.SetupOnly})
	return tok, s.SetupOnly, nil
}

// bearer is the request's token, from the Authorization header.
func bearer(c *fiber.Ctx) string {
	parts := strings.SplitN(c.Get("Authorization"), " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "bearer") {
		return ""
	}
	return strings.TrimSpace(parts[1])
}

// sessionView is a sign-in as its owner sees it.
type sessionView struct {
	ID         uint      `json:"id"`
	Method     string    `json:"method"`
	IP         string    `json:"ip"`
	UserAgent  string    `json:"user_agent"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	Current    bool      `json:"current"`
}

// mySessions selects the caller's own sessions: their user's, or their
// extension's for a portal sign-in.
func (h *Handler) mySessions(c *fiber.Ctx) func(q *gorm.DB) *gorm.DB {
	claims := middleware.GetClaims(c)
	return func(q *gorm.DB) *gorm.DB {
		if claims.ExtensionID != nil {
			return q.Where("extension_id = ?", *claims.ExtensionID)
		}
		return q.Where("user_id = ?", claims.UserID)
	}
}

// ListMySessions lists where the caller is signed in.
func (h *Handler) ListMySessions(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil || claims.SessionID == "" {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}
	now := time.Now().UTC()
	var rows []models.AuthSession
	h.mySessions(c)(h.DB.Model(&models.AuthSession{})).
		Where("revoked_at IS NULL AND expires_at > ? AND idle_until > ?", now, now).
		Order("last_seen_at DESC").Find(&rows)
	out := make([]sessionView, 0, len(rows))
	for _, s := range rows {
		out = append(out, sessionView{ID: s.ID, Method: s.Method, IP: s.IP, UserAgent: s.UserAgent,
			CreatedAt: s.CreatedAt, LastSeenAt: s.LastSeenAt, ExpiresAt: s.ExpiresAt, Current: s.Key == claims.SessionID})
	}
	return c.JSON(fiber.Map{"data": out})
}

// EndMySession signs one of the caller's other sessions out.
func (h *Handler) EndMySession(c *fiber.Ctx) error {
	id, _ := strconv.Atoi(c.Params("id"))
	n := models.RevokeSessions(h.DB, func(q *gorm.DB) *gorm.DB {
		return h.mySessions(c)(q).Where("id = ?", id)
	}, models.RevokedBySelf)
	if n == 0 {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "That sign-in has already ended"})
	}
	return c.JSON(fiber.Map{"message": "Signed out"})
}

// EndMyOtherSessions signs the caller out everywhere but here.
func (h *Handler) EndMyOtherSessions(c *fiber.Ctx) error {
	sid := middleware.GetSessionID(c)
	n := models.RevokeSessions(h.DB, func(q *gorm.DB) *gorm.DB {
		return h.mySessions(c)(q).Where("key <> ?", sid)
	}, models.RevokedBySelf)
	return c.JSON(fiber.Map{"message": "Signed out", "ended": n})
}
