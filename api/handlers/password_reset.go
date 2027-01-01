package handlers

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

const (
	resetLinkLife = time.Hour
	noResetEmail  = "This server can't send password emails. Ask another admin to set a new password for you."
	resetSent     = "If there's an account with that address, a link is on its way to it."
	resetLinkOver = "This link has expired or was already used. Ask for a new one."
)

// resetMail counts the reset emails being sent, for tests to wait for.
var resetMail sync.WaitGroup

// canEmailResets reports whether a reset email can be sent: with the
// system's own email server, never a tenant's (whoever manages that server
// could read another admin's link), and with the server's address set, as
// the link can't be built from a request's Host header.
func (h *Handler) canEmailResets() bool {
	return h.EmailService.IsEnabled() && h.Config != nil && h.Config.PublicURL != ""
}

// PasswordResetOptions tells the sign-in pages whether to offer a reset.
func (h *Handler) PasswordResetOptions(c *fiber.Ctx) error {
	return c.JSON(fiber.Map{"available": h.canEmailResets()})
}

// resetWait answers 429 when the address (or account) has tried too often.
// The counts are those of signing in.
func (h *Handler) resetWait(c *fiber.Ctx, account string) (blocked bool, err error) {
	if h.Auth == nil || h.Auth.Limits == nil {
		return false, nil
	}
	w := h.Auth.Limits.Wait(account, c.IP())
	if w <= 0 {
		return false, nil
	}
	c.Set("Retry-After", strconv.Itoa(int(w.Seconds())+1))
	return true, c.Status(http.StatusTooManyRequests).JSON(fiber.Map{
		"error": strings.Replace(middleware.WaitMessage(w), "failed sign-ins", "tries", 1)})
}

func (h *Handler) resetTried(c *fiber.Ctx, account string) {
	if h.Auth != nil && h.Auth.Limits != nil && h.Auth.Limits.Failed(account, c.IP()) {
		h.logWarn("AUTH", "Password resets paused after repeated tries", h.reqFields(c, nil))
	}
}

func resetTokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// RequestPasswordReset emails a link to choose a new password. The answer
// is the same whether or not there's an account.
func (h *Handler) RequestPasswordReset(c *fiber.Ctx) error {
	var req struct {
		Email string `json:"email"`
	}
	if err := c.BodyParser(&req); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	if !isValidEmail(email) {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Enter your email address"})
	}
	if !h.canEmailResets() {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": noResetEmail})
	}

	// Every request counts, for an account or not, so nobody's mailbox can
	// be flooded and the wait tells nothing.
	account := middleware.AccountKey("reset", "", email)
	if blocked, err := h.resetWait(c, account); blocked {
		return err
	}
	h.resetTried(c, account)

	h.DB.Unscoped().Where("expires_at < ?", time.Now().Add(-24*time.Hour)).Delete(&models.PasswordResetToken{})

	// Addresses are unique as typed, so two accounts can differ in case.
	var users []models.User
	h.DB.Where("LOWER(email) = ? AND enabled = ?", email, true).Limit(5).Find(&users)
	for i := range users {
		if err := h.sendPasswordReset(c, &users[i]); err != nil {
			// Not told apart either: it happens only when there's an account.
			h.logError("AUTH", "Password reset: failed to make a link", h.reqFields(c, map[string]interface{}{"error": err.Error(), "user_id": users[i].ID}))
		}
	}
	return c.JSON(fiber.Map{"message": resetSent})
}

func (h *Handler) sendPasswordReset(c *fiber.Ctx, user *models.User) error {
	// With SSO only, a reset would be a way around the provider.
	if models.PasswordRefused(h.DB, user) {
		h.logInfo("AUTH", "Password reset refused: SSO only", h.reqFields(c, map[string]interface{}{"user_id": user.ID}))
		return nil
	}
	token, err := generateSecureToken(32)
	if err != nil {
		return err
	}
	token = strings.TrimRight(token, "=") // mail programs may leave it out of the link
	// Only a hash is stored, so whoever reads the database can't use it.
	if err := h.DB.Create(&models.PasswordResetToken{
		Token: resetTokenHash(token), UserID: user.ID, ExpiresAt: time.Now().Add(resetLinkLife),
	}).Error; err != nil {
		return err
	}
	h.logInfo("AUTH", "Password reset asked for", h.reqFields(c, map[string]interface{}{"user_id": user.ID}))

	// The token goes after a #, which browsers keep to themselves: it's in
	// no server's log and no Referer. Sent in the background, so the time
	// the answer takes doesn't tell that there's an account.
	to, name, id := user.Email, user.Username, user.ID
	link := h.Config.PublicURL + "/reset-password#token=" + token
	resetMail.Add(1)
	go func() {
		defer resetMail.Done()
		if err := h.EmailService.SendPasswordResetEmail(to, name, link); err != nil {
			h.logError("AUTH", "Password reset email failed", map[string]interface{}{"user_id": id, "error": err.Error()})
		}
	}()
	return nil
}

var errResetLinkOver = errors.New("reset link used or expired")

// ConfirmPasswordReset sets a new password with the token from the email.
// It doesn't sign in: that's done as usual, with two-step sign-in if it's on.
func (h *Handler) ConfirmPasswordReset(c *fiber.Ctx) error {
	var req struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if err := c.BodyParser(&req); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	if blocked, err := h.resetWait(c, ""); blocked {
		return err
	}
	over := func() error {
		h.resetTried(c, "")
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": resetLinkOver, "code": "link_over"})
	}

	now := time.Now()
	var link models.PasswordResetToken
	if h.DB.Where("token = ? AND used_at IS NULL AND expires_at > ?", resetTokenHash(req.Token), now).First(&link).Error != nil {
		return over()
	}
	var user models.User
	if h.DB.First(&user, link.UserID).Error != nil || !user.Enabled {
		return over()
	}
	if models.PasswordRefused(h.DB, &user) {
		return h.passwordRefused(c, &user)
	}
	if len(req.Password) < 8 {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Password must be at least 8 characters"})
	}
	if len(req.Password) > 72 { // what bcrypt takes
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Password is too long: use at most 72 characters"})
	}
	if err := user.SetPassword(req.Password); err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to set password"})
	}

	err := h.DB.Transaction(func(tx *gorm.DB) error {
		// Of two tries at once, one marks the link used.
		r := tx.Model(&models.PasswordResetToken{}).Where("id = ? AND used_at IS NULL", link.ID).Update("used_at", now)
		if r.Error != nil {
			return r.Error
		}
		if r.RowsAffected != 1 {
			return errResetLinkOver
		}
		return tx.Model(&models.User{}).Where("id = ?", user.ID).Update("password", user.Password).Error
	})
	if errors.Is(err, errResetLinkOver) {
		return over()
	}
	if err != nil {
		h.logError("AUTH", "Password reset: failed to save", h.reqFields(c, map[string]interface{}{"error": err.Error(), "user_id": user.ID}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save the password. Try again."})
	}
	models.VoidPasswordResets(h.DB, user.ID)
	models.RevokeUserSessions(h.DB, user.ID, "", models.RevokedPassword)
	models.CreateAuditLog(h.DB, tenantOf(&user), user.ID, user.Username, string(user.Role), c.IP(), string(c.Request().Header.UserAgent()),
		models.AuditActionUpdate, "password", "", true, nil, map[string]string{"event": "reset by email"})
	h.logInfo("AUTH", "Password reset by email", h.reqFields(c, map[string]interface{}{"user_id": user.ID}))

	// A tenant's admins sign in at their tenant's address, which may not be
	// the one the link opened.
	domain := ""
	if user.Role != models.RoleSystemAdmin && user.TenantID != nil {
		h.DB.Model(&models.Tenant{}).Where("id = ?", *user.TenantID).Pluck("domain", &domain)
	}
	return c.JSON(fiber.Map{"message": "Your password is changed", "username": user.Username, "domain": domain})
}
