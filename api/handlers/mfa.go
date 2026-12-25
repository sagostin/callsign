package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/utils/totp"

	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v5"
	"gorm.io/gorm"
)

// Two-step sign-in (docs/SIGN_IN_SECURITY_DESIGN.md, step S2).
//
// Sign-in: a correct password for an account with a confirmed
// authenticator returns a challenge instead of a session. The challenge is
// a short signed token, good only at /auth/mfa/verify, which takes it with
// a code from the app (or a recovery code) and then starts the session.

const (
	mfaIssuer       = "callsign-mfa" // not "callsign": a challenge is never an access token
	mfaChallengeTTL = 5 * time.Minute
	totpIssuer      = "CallSign" // the name the authenticator app shows
)

// mfaClaims is a sign-in waiting for its second step.
type mfaClaims struct {
	UserID      uint   `json:"uid,omitempty"`
	ExtensionID uint   `json:"eid,omitempty"`
	Account     string `json:"acct"` // the limiter's key, so failed codes count with failed passwords
	// First is how the first step was done: "" for a password, "sso" for an
	// identity provider that didn't check a second factor.
	First string `json:"first,omitempty"`
	// The portal client's details, for finishing an extension sign-in.
	EndpointType string `json:"et,omitempty"`
	InstanceID   string `json:"iid,omitempty"`
	DeviceLabel  string `json:"dl,omitempty"`
	AppVersion   string `json:"av,omitempty"`
	OSInfo       string `json:"os,omitempty"`
	jwt.RegisteredClaims
}

// mfaEnabled reports whether the account signs in with a second step.
func (h *Handler) mfaEnabled(user *models.User, ext *models.Extension) bool {
	if user != nil {
		return models.HasMFA(h.DB, models.SubjectOfUser(user))
	}
	return models.HasMFA(h.DB, models.SubjectOfExtension(ext))
}

// mfaChallenge answers a correct password with the second step.
func (h *Handler) mfaChallenge(c *fiber.Ctx, user *models.User, ext *models.Extension, account string, req interface{}) error {
	return h.challenge(c, user, ext, account, req, "")
}

// mfaChallengeAfter asks for the second step after a single sign-on.
func (h *Handler) mfaChallengeAfter(c *fiber.Ctx, user *models.User, account, first string) error {
	return h.challenge(c, user, nil, account, nil, first)
}

func (h *Handler) challenge(c *fiber.Ctx, user *models.User, ext *models.Extension, account string, req interface{}, first string) error {
	now := time.Now()
	cl := mfaClaims{Account: account, First: first, RegisteredClaims: jwt.RegisteredClaims{Issuer: mfaIssuer,
		IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(mfaChallengeTTL))}}
	if user != nil {
		cl.UserID = user.ID
	} else {
		cl.ExtensionID = ext.ID
		if r, ok := req.(ExtensionLoginRequest); ok {
			cl.EndpointType, cl.InstanceID, cl.DeviceLabel, cl.AppVersion, cl.OSInfo =
				r.EndpointType, r.InstanceID, r.DeviceLabel, r.AppVersion, r.OSInfo
		}
	}
	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, cl).SignedString([]byte(h.Config.JWTSecret))
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to start the second step"})
	}
	return c.JSON(fiber.Map{"mfa_required": true, "challenge": tok, "methods": []string{models.MFATypeTOTP, "recovery"}})
}

func (h *Handler) readChallenge(raw string) (*mfaClaims, error) {
	cl := &mfaClaims{}
	t, err := jwt.ParseWithClaims(raw, cl, func(*jwt.Token) (interface{}, error) { return []byte(h.Config.JWTSecret), nil },
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}), jwt.WithIssuer(mfaIssuer), jwt.WithExpirationRequired())
	if err != nil || !t.Valid || (cl.UserID == 0) == (cl.ExtensionID == 0) {
		return nil, errors.New("bad challenge")
	}
	return cl, nil
}

// checkSecondFactor checks a code from the app, then a recovery code. It
// returns the session method it proves, or "".
func (h *Handler) checkSecondFactor(s models.MFASubject, code string) string {
	if f, ok := models.ConfirmedFactor(h.DB, s); ok {
		if step, ok := totp.Verify(models.OpenSecret(f.SecretEncrypted), code, time.Now(), f.LastStep); ok {
			// Only one request can use the step.
			now := time.Now().UTC()
			res := h.DB.Model(&models.MFAFactor{}).Where("id = ? AND last_step < ?", f.ID, step).
				Updates(map[string]interface{}{"last_step": step, "last_used_at": now})
			if res.RowsAffected == 1 {
				return models.SessionPasswordTOTP
			}
			return ""
		}
	}
	if models.UseRecoveryCode(h.DB, s, code) {
		return models.SessionPasswordRecovery
	}
	return ""
}

// VerifyMFA is the second step of signing in.
func (h *Handler) VerifyMFA(c *fiber.Ctx) error {
	var req struct {
		Challenge string `json:"challenge"`
		Code      string `json:"code"`
	}
	if err := c.BodyParser(&req); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	cl, err := h.readChallenge(req.Challenge)
	if err != nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "This sign-in has timed out. Start again."})
	}
	if blocked, err := h.signInWait(c, cl.Account); blocked {
		return err
	}

	if cl.UserID != 0 {
		var user models.User
		if h.DB.First(&user, cl.UserID).Error != nil || !user.Enabled || !h.tenantOn(user.TenantID) {
			return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "This sign-in has timed out. Start again."})
		}
		method := h.checkSecondFactor(models.SubjectOfUser(&user), req.Code)
		if method == "" {
			h.signInFailed(c, cl.Account, user.Username, tenantOf(&user))
			return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "That code isn't right. Try the newest one from your app."})
		}
		if method == models.SessionPasswordRecovery {
			h.recoveryCodeUsed(c, &user, nil)
		}
		if cl.First == models.SessionSSO {
			method = map[string]string{models.SessionPasswordTOTP: models.SessionSSOTOTP,
				models.SessionPasswordRecovery: models.SessionSSORecovery}[method]
		}
		return h.finishUserLogin(c, &user, cl.Account, method)
	}

	var ext models.Extension
	if h.DB.Where("id = ? AND enabled = true", cl.ExtensionID).First(&ext).Error != nil ||
		!models.EffectivePermissionsOf(h.DB, &ext).Portal {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "This sign-in has timed out. Start again."})
	}
	var tenant models.Tenant
	if h.DB.Where("id = ? AND enabled = true", ext.TenantID).First(&tenant).Error != nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "This sign-in has timed out. Start again."})
	}
	method := h.checkSecondFactor(models.SubjectOfExtension(&ext), req.Code)
	if method == "" {
		h.signInFailed(c, cl.Account, ext.Extension, ext.TenantID)
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "That code isn't right. Try the newest one from your app."})
	}
	if method == models.SessionPasswordRecovery {
		h.recoveryCodeUsed(c, nil, &ext)
	}
	return h.finishExtensionLogin(c, ExtensionLoginRequest{Extension: ext.Extension, EndpointType: cl.EndpointType,
		InstanceID: cl.InstanceID, DeviceLabel: cl.DeviceLabel, AppVersion: cl.AppVersion, OSInfo: cl.OSInfo},
		ext, tenant, cl.Account, method)
}

// tenantOn reports whether the user's tenant (if any) is still turned on:
// it may have been turned off since the password step.
func (h *Handler) tenantOn(id *uint) bool {
	if id == nil {
		return true
	}
	var n int64
	h.DB.Model(&models.Tenant{}).Where("id = ? AND enabled = true", *id).Count(&n)
	return n == 1
}

// recoveryCodeUsed records a sign-in with a recovery code, and tells the
// person by email: if it wasn't them, someone has their password and a code.
func (h *Handler) recoveryCodeUsed(c *fiber.Ctx, user *models.User, ext *models.Extension) {
	s, name, tenantID, to := h.subjectDetails(user, ext)
	left := models.RecoveryCodeCount(h.DB, s)
	h.auditMFA(c, tenantID, name, "signed in with a recovery code", map[string]interface{}{"codes_left": left})
	if to == "" || h.EmailService == nil || !h.EmailService.IsEnabled() {
		return
	}
	body := fmt.Sprintf("Someone signed in to CallSign as %s with one of your recovery codes, from %s, at %s.\n\n"+
		"You have %d recovery codes left. If this wasn't you, change your password and ask your administrator "+
		"to reset your two-step sign-in.\n", name, c.IP(), time.Now().UTC().Format("2006-01-02 15:04 UTC"), left)
	go h.EmailService.Send(to, "A recovery code was used to sign in", body, "")
}

func (h *Handler) subjectDetails(user *models.User, ext *models.Extension) (s models.MFASubject, name string, tenantID uint, email string) {
	if user != nil {
		return models.SubjectOfUser(user), user.Username, tenantOf(user), user.Email
	}
	return models.SubjectOfExtension(ext), ext.Extension, ext.TenantID, ext.VoicemailMailTo
}

func (h *Handler) auditMFA(c *fiber.Ctx, tenantID uint, name, event string, extra map[string]interface{}) {
	v := map[string]interface{}{"event": event}
	for k, x := range extra {
		v[k] = x
	}
	models.CreateAuditLog(h.DB, tenantID, middleware.GetUserID(c), name, string(middleware.GetRole(c)), c.IP(),
		string(c.Request().Header.UserAgent()), models.AuditActionUpdate, "two_step_sign_in", "", true, nil, v)
}

// ---- Setting it up: the signed-in person's own account ----

// me is the signed-in account: a user, or an extension's portal sign-in.
func (h *Handler) me(c *fiber.Ctx) (*models.User, *models.Extension, error) {
	claims := middleware.GetClaims(c)
	if claims == nil {
		return nil, nil, errors.New("not signed in")
	}
	if claims.ExtensionID != nil {
		var e models.Extension
		if err := h.DB.First(&e, *claims.ExtensionID).Error; err != nil {
			return nil, nil, err
		}
		return nil, &e, nil
	}
	var u models.User
	if err := h.DB.First(&u, claims.UserID).Error; err != nil {
		return nil, nil, err
	}
	return &u, nil, nil
}

// passwordOK checks the account's password (the web password for an
// extension), asked for again before 2FA changes.
func passwordOK(user *models.User, ext *models.Extension, pw string) bool {
	if pw == "" {
		return false
	}
	if user != nil {
		return user.CheckPassword(pw)
	}
	return ext.CheckWebPassword(pw)
}

// totpLabel is the account's name in the authenticator app.
func (h *Handler) totpLabel(user *models.User, ext *models.Extension) string {
	if user != nil {
		if user.Email != "" {
			return user.Email
		}
		return user.Username
	}
	var t models.Tenant
	if h.DB.Select("domain").First(&t, ext.TenantID).Error == nil && t.Domain != "" {
		return ext.Extension + "@" + t.Domain
	}
	return ext.Extension
}

// GetMyMFA says whether two-step sign-in is on for the caller.
func (h *Handler) GetMyMFA(c *fiber.Ctx) error {
	user, ext, err := h.me(c)
	if err != nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}
	s, _, _, _ := h.subjectDetails(user, ext)
	out := fiber.Map{"enabled": false, "recovery_codes_left": 0}
	if f, ok := models.ConfirmedFactor(h.DB, s); ok {
		out = fiber.Map{"enabled": true, "factor": fiber.Map{"name": f.Name, "confirmed_at": f.ConfirmedAt, "last_used_at": f.LastUsedAt},
			"recovery_codes_left": models.RecoveryCodeCount(h.DB, s)}
	}
	return c.JSON(out)
}

// StartTOTP begins setting up an authenticator app: the password, then a
// new secret, which counts once a code from the app confirms it.
func (h *Handler) StartTOTP(c *fiber.Ctx) error {
	user, ext, err := h.me(c)
	if err != nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}
	var req struct {
		Password string `json:"password"`
		Name     string `json:"name"`
	}
	c.BodyParser(&req)
	if !passwordOK(user, ext, req.Password) {
		return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "Enter your current password to set this up"})
	}
	s, _, _, _ := h.subjectDetails(user, ext)
	// A setup that was never finished is replaced.
	s.Scope(h.DB).Where("confirmed_at IS NULL").Delete(&models.MFAFactor{})
	name := req.Name
	if name == "" || len(name) > 64 {
		name = "Authenticator app"
	}
	secret := totp.NewSecret()
	f := models.MFAFactor{UserID: s.UserID, ExtensionID: s.ExtensionID, TenantID: s.TenantID, Type: models.MFATypeTOTP,
		Name: name, SecretEncrypted: models.SealSecret(secret)}
	if err := h.DB.Create(&f).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't start the setup"})
	}
	return c.JSON(fiber.Map{"id": f.ID, "secret": secret, "uri": totp.URI(totpIssuer, h.totpLabel(user, ext), secret)})
}

// ConfirmTOTP finishes the setup with a code from the app. The first time,
// it also makes the recovery codes; and it signs the account out
// everywhere else, since those sign-ins had no second step.
func (h *Handler) ConfirmTOTP(c *fiber.Ctx) error {
	user, ext, err := h.me(c)
	if err != nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}
	var req struct {
		Code string `json:"code"`
	}
	c.BodyParser(&req)
	s, name, tenantID, _ := h.subjectDetails(user, ext)
	id, _ := strconv.Atoi(c.Params("id"))
	var f models.MFAFactor
	if s.Scope(h.DB).Where("id = ? AND confirmed_at IS NULL", id).First(&f).Error != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Start the setup again"})
	}
	step, ok := totp.Verify(models.OpenSecret(f.SecretEncrypted), req.Code, time.Now(), 0)
	if !ok {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "That code isn't right. Check the app shows CallSign and try the newest code."})
	}
	now := time.Now().UTC()
	var codes []string
	err = h.DB.Transaction(func(tx *gorm.DB) error {
		// One authenticator per account: a new one replaces the old.
		if err := s.Scope(tx).Where("id <> ?", f.ID).Delete(&models.MFAFactor{}).Error; err != nil {
			return err
		}
		return tx.Model(&f).Updates(map[string]interface{}{"confirmed_at": now, "last_step": step, "last_used_at": now}).Error
	})
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't save it"})
	}
	if models.RecoveryCodeCount(h.DB, s) == 0 {
		if codes, err = models.NewRecoveryCodes(h.DB, s); err != nil {
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't make recovery codes"})
		}
	}
	h.endOtherSessions(c, s)
	h.auditMFA(c, tenantID, name, "turned on two-step sign-in", nil)
	return c.JSON(fiber.Map{"enabled": true, "recovery_codes": codes})
}

func (h *Handler) endOtherSessions(c *fiber.Ctx, s models.MFASubject) {
	keep := middleware.GetSessionID(c)
	if s.UserID != nil {
		models.RevokeUserSessions(h.DB, *s.UserID, keep, models.RevokedAccountChanged)
	} else if s.ExtensionID != nil {
		models.RevokeExtensionSessions(h.DB, *s.ExtensionID, keep, models.RevokedAccountChanged)
	}
}

// NewMyRecoveryCodes replaces the caller's recovery codes.
func (h *Handler) NewMyRecoveryCodes(c *fiber.Ctx) error {
	user, ext, err := h.me(c)
	if err != nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}
	var req struct {
		Password string `json:"password"`
	}
	c.BodyParser(&req)
	if !passwordOK(user, ext, req.Password) {
		return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "Enter your current password"})
	}
	s, name, tenantID, _ := h.subjectDetails(user, ext)
	if !models.HasMFA(h.DB, s) {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Two-step sign-in isn't on"})
	}
	codes, err := models.NewRecoveryCodes(h.DB, s)
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't make recovery codes"})
	}
	h.auditMFA(c, tenantID, name, "made new recovery codes", nil)
	return c.JSON(fiber.Map{"recovery_codes": codes})
}

// TurnOffMyMFA removes the caller's authenticator and recovery codes.
func (h *Handler) TurnOffMyMFA(c *fiber.Ctx) error {
	user, ext, err := h.me(c)
	if err != nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}
	var req struct {
		Password string `json:"password"`
	}
	c.BodyParser(&req)
	if !passwordOK(user, ext, req.Password) {
		return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "Enter your current password"})
	}
	s, name, tenantID, _ := h.subjectDetails(user, ext)
	if err := models.RemoveMFA(h.DB, s); err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't turn it off"})
	}
	h.auditMFA(c, tenantID, name, "turned off two-step sign-in", nil)
	return c.JSON(fiber.Map{"enabled": false})
}

// ---- Admins ----

// ResetUserMFA removes a user's two-step sign-in, for someone who lost
// their phone and their codes, and signs them out everywhere.
func (h *Handler) ResetUserMFA(c *fiber.Ctx) error {
	id, _ := strconv.Atoi(c.Params("id"))
	user, err := h.findManagedUser(c, id)
	if err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "User not found"})
	}
	if err := models.RemoveMFA(h.DB, models.SubjectOfUser(user)); err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't reset it"})
	}
	models.RevokeUserSessions(h.DB, user.ID, "", models.RevokedByAdmin)
	h.auditMFA(c, tenantOf(user), user.Username, "two-step sign-in reset by an admin", nil)
	return c.JSON(fiber.Map{"message": "Two-step sign-in is off for " + user.Username + "; they set it up again after signing in"})
}

// ResetExtensionMFA does the same for an extension's portal sign-in.
func (h *Handler) ResetExtensionMFA(c *fiber.Ctx) error {
	id, _ := strconv.Atoi(c.Params("ext"))
	var ext models.Extension
	if h.DB.Where("id = ? AND tenant_id = ?", id, middleware.GetTenantID(c)).First(&ext).Error != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Extension not found"})
	}
	if err := models.RemoveMFA(h.DB, models.SubjectOfExtension(&ext)); err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't reset it"})
	}
	models.RevokeExtensionSessions(h.DB, ext.ID, "", models.RevokedByAdmin)
	h.auditMFA(c, ext.TenantID, ext.Extension, "two-step sign-in reset by an admin", nil)
	return c.JSON(fiber.Map{"message": "Two-step sign-in is off for extension " + ext.Extension})
}
