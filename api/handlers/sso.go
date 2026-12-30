package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/utils/oidc"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// Single sign-on with OpenID Connect (step S4 of SIGN_IN_SECURITY_DESIGN.md).
//
//  1. The admin sign-in page asks GET /auth/sso/options which providers the
//     domain's tenant (and the system) have.
//  2. GET /auth/sso/:id/start keeps the state, nonce and PKCE verifier for
//     10 minutes and sends the browser to the provider.
//  3. GET /auth/sso/callback checks the state, trades the code for the ID
//     token from the server, checks the token, finds the person's account,
//     and sends the browser back to the sign-in page with a one-time code in
//     the URL fragment (never the token: fragments don't reach servers or
//     their logs).
//  4. The page trades that code for a session at POST /auth/sso/exchange.
//
// It signs in system and tenant admins: user tokens carry no extension, so
// a plain user account has nothing to open. The phone portal keeps its own
// sign-in.

const (
	ssoStartTTL    = 10 * time.Minute
	ssoExchangeTTL = 2 * time.Minute
	ssoReturnPath  = "/admin/login"
)

// ssoCallbackURL is the address the provider sends the person back to, on
// the host they're using: sign-ins are kept per web address, and tenants
// may have their own. Register it with the provider.
func ssoCallbackURL(c *fiber.Ctx) string {
	scheme := c.Protocol()
	if p := c.Get("X-Forwarded-Proto"); p == "https" || p == "http" {
		scheme = p
	}
	return scheme + "://" + c.Hostname() + "/api/auth/sso/callback"
}

// providersFor lists the enabled providers someone at this domain may use:
// the tenant's, and the system's for system admins.
func (h *Handler) providersFor(c *fiber.Ctx, domain string) []models.IdentityProvider {
	var out []models.IdentityProvider
	q := h.DB.Where("enabled = ?", true)
	if domain != "" {
		var tenant models.Tenant
		if h.DB.Where("domain = ? AND enabled = ?", domain, true).First(&tenant).Error == nil {
			q = q.Where("tenant_id = ? OR tenant_id IS NULL", tenant.ID)
		} else {
			q = q.Where("tenant_id IS NULL")
		}
	} else {
		q = q.Where("tenant_id IS NULL")
	}
	q.Order("tenant_id IS NULL, name").Find(&out)
	return out
}

// SSOOptions lists the sign-in buttons for the admin sign-in page.
func (h *Handler) SSOOptions(c *fiber.Ctx) error {
	list := []fiber.Map{}
	for _, p := range h.providersFor(c, h.resolveTenantDomain(c, c.Query("domain"))) {
		list = append(list, fiber.Map{"id": p.ID, "name": p.Name, "type": p.Type, "system": p.TenantID == nil})
	}
	return c.JSON(fiber.Map{"data": list})
}

// ssoFail sends the browser back to the sign-in page with a message.
func (h *Handler) ssoFail(c *fiber.Ctx, p *models.IdentityProvider, msg, detail string) error {
	var tenantID uint
	if p != nil && p.TenantID != nil {
		tenantID = *p.TenantID
	}
	h.logWarn("AUTH", "SSO sign-in refused: "+msg, h.reqFields(c, map[string]interface{}{"detail": detail}))
	models.CreateAuditLog(h.DB, tenantID, 0, "", "", c.IP(), string(c.Request().Header.UserAgent()),
		models.AuditActionLogin, "sign_in", "", false, nil, map[string]interface{}{"method": models.SessionSSO, "event": msg})
	return c.Redirect(ssoReturnPath+"#sso_error="+url.QueryEscape(msg), http.StatusFound)
}

// StartSSO sends the browser to the provider.
func (h *Handler) StartSSO(c *fiber.Ctx) error {
	var p models.IdentityProvider
	if err := h.DB.Where("id = ? AND enabled = ?", c.Params("id"), true).First(&p).Error; err != nil {
		return h.ssoFail(c, nil, "That sign-in option isn't available.", "unknown provider")
	}
	if !h.tenantOn(p.TenantID) {
		return h.ssoFail(c, &p, "That sign-in option isn't available.", "tenant off")
	}
	prov, err := oidc.Discover(c.Context(), p.Issuer)
	if err != nil {
		return h.ssoFail(c, &p, "Couldn't reach "+p.Name+". Try again, or sign in with a password.", err.Error())
	}
	state, nonce, verifier := oidc.Random(32), oidc.Random(32), oidc.Random(48)
	redirect := ssoCallbackURL(c)
	row := models.SSOSignIn{Kind: models.SSOStart, KeyHash: models.SSOKeyHash(state), ProviderID: p.ID,
		Nonce: nonce, Verifier: verifier, RedirectURI: redirect, ExpiresAt: time.Now().UTC().Add(ssoStartTTL)}
	if err := h.DB.Create(&row).Error; err != nil {
		return h.ssoFail(c, &p, "Couldn't start the sign-in. Try again.", err.Error())
	}
	extra := url.Values{}
	// Google: a hint for the Workspace domain when there is just one.
	if p.Type == models.IdPGoogle && len(p.Domains()) == 1 {
		extra.Set("hd", p.Domains()[0])
	}
	return c.Redirect(prov.AuthURL(p.ClientID, redirect, state, nonce, verifier, extra), http.StatusFound)
}

// takeSSO finds and removes a sign-in row, so it's used once.
func (h *Handler) takeSSO(kind, key string) (*models.SSOSignIn, bool) {
	if key == "" {
		return nil, false
	}
	var row models.SSOSignIn
	if h.DB.Where("kind = ? AND key_hash = ?", kind, models.SSOKeyHash(key)).First(&row).Error != nil {
		return nil, false
	}
	if h.DB.Delete(&models.SSOSignIn{}, row.ID).RowsAffected != 1 || time.Now().UTC().After(row.ExpiresAt) {
		return nil, false
	}
	return &row, true
}

// SSOCallback is where the provider sends the person back.
func (h *Handler) SSOCallback(c *fiber.Ctx) error {
	row, ok := h.takeSSO(models.SSOStart, c.Query("state"))
	if !ok {
		return h.ssoFail(c, nil, "This sign-in has timed out. Start again.", "unknown or used state")
	}
	var p models.IdentityProvider
	if h.DB.Where("id = ? AND enabled = ?", row.ProviderID, true).First(&p).Error != nil || !h.tenantOn(p.TenantID) {
		return h.ssoFail(c, nil, "That sign-in option isn't available.", "provider gone")
	}
	if e := c.Query("error"); e != "" {
		msg := p.Name + " didn't sign you in."
		if e == "access_denied" {
			msg = "The sign-in was cancelled or refused at " + p.Name + "."
		}
		return h.ssoFail(c, &p, msg, e+": "+c.Query("error_description"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	prov, err := oidc.Discover(ctx, p.Issuer)
	if err != nil {
		return h.ssoFail(c, &p, "Couldn't reach "+p.Name+". Try again.", err.Error())
	}
	raw, err := prov.Exchange(ctx, p.ClientID, models.OpenSecret(p.ClientSecretEncrypted), c.Query("code"), row.Verifier, row.RedirectURI)
	if err != nil {
		return h.ssoFail(c, &p, p.Name+" didn't finish the sign-in. Check the provider's settings here.", err.Error())
	}
	claims, err := prov.Verify(ctx, raw, p.ClientID, row.Nonce)
	if err != nil {
		return h.ssoFail(c, &p, p.Name+" sent a sign-in this server can't trust.", err.Error())
	}
	user, msg := h.ssoAccount(&p, claims)
	if user == nil {
		return h.ssoFail(c, &p, msg, "no account")
	}

	method := models.SessionSSO
	for _, a := range claims.Strings("amr") {
		if a == "mfa" || a == "otp" {
			method = models.SessionSSOMFA
		}
	}
	code := oidc.Random(32)
	ex := models.SSOSignIn{Kind: models.SSOExchange, KeyHash: models.SSOKeyHash(code), ProviderID: p.ID,
		UserID: user.ID, Method: method, ExpiresAt: time.Now().UTC().Add(ssoExchangeTTL)}
	if err := h.DB.Create(&ex).Error; err != nil {
		return h.ssoFail(c, &p, "Couldn't finish the sign-in. Try again.", err.Error())
	}
	return c.Redirect(ssoReturnPath+"#sso="+code, http.StatusFound)
}

// ssoEmail is the person's email as the provider vouches for it, or a
// reason it can't be used.
func ssoEmail(p *models.IdentityProvider, claims oidc.Claims) (string, string) {
	email := strings.ToLower(strings.TrimSpace(claims.String("email")))
	// Entra sends email only as an optional claim. Its preferred_username is
	// the person's sign-in name in the directory the issuer names (never a
	// shared one: those are refused), so it's used in its place.
	if email == "" && p.Type == models.IdPEntra {
		if u := strings.ToLower(strings.TrimSpace(claims.String("preferred_username"))); strings.Contains(u, "@") {
			email = u
		}
	}
	if email == "" || !strings.Contains(email, "@") {
		return "", p.Name + " didn't send an email address. Ask your administrator to include the email claim."
	}
	if v, ok := claims.Bool("email_verified"); ok && !v {
		return "", p.Name + " hasn't confirmed the email address " + email + "."
	}
	domains := p.Domains()
	if len(domains) > 0 {
		domain := email[strings.LastIndex(email, "@")+1:]
		if !contains(domains, domain) {
			return "", "Accounts at " + domain + " can't sign in here."
		}
		// Google: hd is the Workspace the account belongs to. Without it the
		// address is a personal Google account that happens to use it.
		if p.Type == models.IdPGoogle || claims.String("hd") != "" {
			if hd := strings.ToLower(claims.String("hd")); !contains(domains, hd) {
				return "", "Only " + strings.Join(domains, ", ") + " Workspace accounts can sign in here."
			}
		}
	}
	return email, ""
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// ssoAccount finds the account the provider's person signs in as, linking
// or creating it, and applies the group mapping. It returns a message when
// there's none they may use.
func (h *Handler) ssoAccount(p *models.IdentityProvider, claims oidc.Claims) (*models.User, string) {
	sub := claims.String("sub")
	email, msg := ssoEmail(p, claims)
	if email == "" {
		return nil, msg
	}
	notHere := "No administrator account here matches " + email + ". Ask your administrator to add you."
	belongs := func(u *models.User) bool {
		if p.TenantID == nil {
			return u.Role == models.RoleSystemAdmin
		}
		return u.TenantID != nil && *u.TenantID == *p.TenantID && u.Role != models.RoleSystemAdmin
	}

	var user models.User
	found := false
	var link models.UserIdentity
	if h.DB.Where("provider_id = ? AND subject = ?", p.ID, sub).First(&link).Error == nil {
		if h.DB.First(&user, link.UserID).Error == nil && belongs(&user) {
			found = true
		} else {
			h.DB.Delete(&link) // the user was deleted or moved
			link = models.UserIdentity{}
		}
	}
	if !found {
		q := h.DB.Where("LOWER(email) = ?", email)
		if p.TenantID == nil {
			q = q.Where("role = ?", models.RoleSystemAdmin)
		} else {
			q = q.Where("tenant_id = ? AND role <> ?", *p.TenantID, models.RoleSystemAdmin)
		}
		if q.First(&user).Error == nil {
			found = true
			// Someone else at this provider is already linked to the account.
			var other int64
			h.DB.Model(&models.UserIdentity{}).Where("provider_id = ? AND user_id = ? AND subject <> ?", p.ID, user.ID, sub).Count(&other)
			if other > 0 {
				return nil, "The account for " + email + " is linked to someone else at " + p.Name + "."
			}
		}
	}

	role, mapped := h.ssoRole(p, claims)
	if !found {
		if p.TenantID == nil || p.NewUsers != models.IdPCreate {
			return nil, notHere
		}
		if !mapped || role != models.RoleTenantAdmin {
			return nil, notHere
		}
		// Someone deleted here comes back when an administrator adds them
		// again, not by signing in.
		var deleted int64
		h.DB.Unscoped().Model(&models.User{}).Where("deleted_at IS NOT NULL AND (LOWER(email) = ? OR LOWER(username) = ?)", email, email).Count(&deleted)
		if deleted > 0 {
			return nil, "The account for " + email + " was deleted. Ask your administrator to add you again."
		}
		user = models.User{Username: email, Email: email, Role: role, TenantID: p.TenantID, PermissionGroupID: p.PermissionGroupID, Enabled: true,
			FirstName: claims.String("given_name"), LastName: claims.String("family_name")}
		user.SetPassword(oidc.Random(32)) // signs in through the provider; a reset can set a real one
		if err := h.DB.Create(&user).Error; err != nil {
			return nil, "An account for " + email + " already exists elsewhere on this system."
		}
	}
	if !user.Enabled {
		return nil, "This account is turned off. Ask your administrator."
	}
	if mapped && user.Role != role && user.Role != models.RoleSystemAdmin {
		h.DB.Model(&user).Update("role", role)
		user.Role = role
		models.RevokeUserSessions(h.DB, user.ID, "", models.RevokedAccountChanged)
	}
	if user.Role != models.RoleSystemAdmin && user.Role != models.RoleTenantAdmin {
		return nil, notHere
	}

	now := time.Now().UTC()
	if link.ID == 0 {
		link = models.UserIdentity{UserID: user.ID, ProviderID: p.ID, Subject: sub}
	}
	link.Email, link.LastUsedAt = email, now
	if err := h.DB.Save(&link).Error; err != nil {
		return nil, "Couldn't link your account. Try again."
	}
	return &user, ""
}

// ssoRole is the role the provider's groups give, when a tenant provider
// maps them.
func (h *Handler) ssoRole(p *models.IdentityProvider, claims oidc.Claims) (models.UserRole, bool) {
	admins := p.AdminGroupList()
	if p.TenantID == nil || len(admins) == 0 {
		return "", false
	}
	for _, g := range claims.Strings(p.Groups()) {
		for _, a := range admins {
			if strings.EqualFold(g, a) {
				return models.RoleTenantAdmin, true
			}
		}
	}
	return models.RoleUser, true
}

// ExchangeSSO trades the one-time code from the callback for a session.
func (h *Handler) ExchangeSSO(c *fiber.Ctx) error {
	var req struct {
		Code string `json:"code"`
	}
	c.BodyParser(&req)
	row, ok := h.takeSSO(models.SSOExchange, req.Code)
	if !ok {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "This sign-in has timed out. Start again."})
	}
	var user models.User
	if h.DB.First(&user, row.UserID).Error != nil || !user.Enabled || !h.tenantOn(user.TenantID) {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "This sign-in has timed out. Start again."})
	}
	account := middleware.AccountKey("sso", "", user.Email)
	// A provider that didn't check a second factor is the first step only
	// for an account with CallSign two-step sign-in.
	if row.Method == models.SessionSSO && h.mfaEnabled(&user, nil) {
		return h.mfaChallengeAfter(c, &user, account, models.SessionSSO)
	}
	return h.finishUserLogin(c, &user, account, row.Method)
}

// ======================
// Setting providers up
// ======================

type idpInput struct {
	Name           string `json:"name"`
	Type           string `json:"type"`
	Enabled        *bool  `json:"enabled"`
	Issuer         string `json:"issuer"`
	ClientID       string `json:"client_id"`
	ClientSecret   string `json:"client_secret"` // empty keeps the current one
	AllowedDomains string `json:"allowed_domains"`
	NewUsers       string `json:"new_users"`
	GroupsClaim    string `json:"groups_claim"`
	AdminGroups    string `json:"admin_groups"`
	// PermissionGroupID: 0 is full access
	PermissionGroupID *uint `json:"permission_group_id"`
}

func idpView(p *models.IdentityProvider) fiber.Map {
	return fiber.Map{
		"id": p.ID, "name": p.Name, "type": p.Type, "enabled": p.Enabled, "issuer": p.Issuer,
		"client_id": p.ClientID, "has_secret": p.ClientSecretEncrypted != "",
		"allowed_domains": p.AllowedDomains, "new_users": p.NewUsers,
		"groups_claim": p.GroupsClaim, "admin_groups": p.AdminGroups, "system": p.TenantID == nil,
		"permission_group_id": p.PermissionGroupID,
	}
}

// idpScope is the tenant the request manages providers for, or nil for the
// system's (under /system).
func idpScope(c *fiber.Ctx) *uint {
	if strings.HasPrefix(c.Path(), "/api/system/") || strings.HasPrefix(c.Path(), "/system/") {
		return nil
	}
	id := middleware.GetTenantID(c)
	return &id
}

func scoped(db *gorm.DB, tid *uint) *gorm.DB {
	if tid == nil {
		return db.Where("tenant_id IS NULL")
	}
	return db.Where("tenant_id = ?", *tid)
}

// ListIdentityProviders lists the providers set up here, with the address
// to register with them.
func (h *Handler) ListIdentityProviders(c *fiber.Ctx) error {
	var list []models.IdentityProvider
	scoped(h.DB, idpScope(c)).Order("name").Find(&list)
	out := make([]fiber.Map, 0, len(list))
	for i := range list {
		out = append(out, idpView(&list[i]))
	}
	return c.JSON(fiber.Map{"data": out, "callback_url": ssoCallbackURL(c)})
}

// checkIdP validates a provider's settings and that the provider answers.
func checkIdP(ctx context.Context, p *models.IdentityProvider) string {
	p.Name, p.Issuer, p.ClientID = strings.TrimSpace(p.Name), strings.TrimRight(strings.TrimSpace(p.Issuer), "/"), strings.TrimSpace(p.ClientID)
	switch p.Type {
	case models.IdPGeneric, models.IdPEntra, models.IdPOkta:
	case models.IdPGoogle:
		if p.Issuer == "" {
			p.Issuer = models.GoogleIssuer
		}
	default:
		return "Choose a provider type"
	}
	if p.NewUsers != models.IdPCreate {
		p.NewUsers = models.IdPMatchOnly
	}
	if p.TenantID == nil {
		p.NewUsers, p.AdminGroups = models.IdPMatchOnly, ""
	}
	if p.Name == "" || p.Issuer == "" || p.ClientID == "" {
		return "A name, the issuer URL and the client ID are needed"
	}
	if !strings.HasPrefix(p.Issuer, "https://") && !oidcHTTPAllowed {
		return "The issuer URL must start with https://"
	}
	if p.NewUsers == models.IdPCreate && len(p.AdminGroupList()) == 0 {
		return "Creating accounts needs the admin groups: only the people they make administrators are created"
	}
	// Google's issuer has no trailing slash; Okta's and Entra's are kept as
	// entered (Entra's ends in /v2.0).
	oidc.Forget(p.Issuer)
	if _, err := oidc.Discover(ctx, p.Issuer); err != nil {
		if errors.Is(err, oidc.ErrPlaceholderIssuer) {
			return "That's a shared issuer for any directory. Use your own directory's: https://login.microsoftonline.com/<directory id>/v2.0"
		}
		return "The provider didn't answer as expected: " + err.Error()
	}
	return ""
}

// oidcHTTPAllowed lets tests use a stand-in provider over plain HTTP.
var oidcHTTPAllowed = false

func (in idpInput) apply(p *models.IdentityProvider) {
	p.Name, p.Type, p.Issuer, p.ClientID = in.Name, in.Type, in.Issuer, in.ClientID
	p.AllowedDomains, p.NewUsers, p.GroupsClaim, p.AdminGroups = in.AllowedDomains, in.NewUsers, strings.TrimSpace(in.GroupsClaim), in.AdminGroups
	if in.PermissionGroupID != nil {
		p.PermissionGroupID = in.PermissionGroupID
		if *in.PermissionGroupID == 0 {
			p.PermissionGroupID = nil
		}
	}
	if in.Enabled != nil {
		p.Enabled = *in.Enabled
	}
	if in.ClientSecret != "" {
		p.ClientSecretEncrypted = models.SealSecret(in.ClientSecret)
	}
}

// CreateIdentityProvider adds a provider.
func (h *Handler) CreateIdentityProvider(c *fiber.Ctx) error {
	var in idpInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	p := models.IdentityProvider{TenantID: idpScope(c), Enabled: true}
	in.apply(&p)
	if in.ClientSecret == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "The client secret is needed"})
	}
	if msg := h.checkPermissionGroup(p.TenantID, p.PermissionGroupID); msg != "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	if msg := checkIdP(c.Context(), &p); msg != "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	if err := h.DB.Create(&p).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't save the provider"})
	}
	h.auditIdP(c, &p, "created")
	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": idpView(&p)})
}

// UpdateIdentityProvider changes a provider.
func (h *Handler) UpdateIdentityProvider(c *fiber.Ctx) error {
	var p models.IdentityProvider
	if scoped(h.DB, idpScope(c)).Where("id = ?", c.Params("id")).First(&p).Error != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Provider not found"})
	}
	var in idpInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	in.apply(&p)
	if msg := h.checkPermissionGroup(p.TenantID, p.PermissionGroupID); msg != "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	if msg := checkIdP(c.Context(), &p); msg != "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	if err := h.DB.Save(&p).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't save the provider"})
	}
	h.auditIdP(c, &p, "changed")
	return c.JSON(fiber.Map{"data": idpView(&p)})
}

// DeleteIdentityProvider removes a provider and its links. Sessions it
// started run on until they end.
func (h *Handler) DeleteIdentityProvider(c *fiber.Ctx) error {
	var p models.IdentityProvider
	if scoped(h.DB, idpScope(c)).Where("id = ?", c.Params("id")).First(&p).Error != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Provider not found"})
	}
	h.DB.Where("provider_id = ?", p.ID).Delete(&models.UserIdentity{})
	h.DB.Where("provider_id = ?", p.ID).Delete(&models.SSOSignIn{})
	h.DB.Delete(&p)
	oidc.Forget(p.Issuer)
	h.auditIdP(c, &p, "deleted")
	return c.JSON(fiber.Map{"message": "Provider removed"})
}

func (h *Handler) auditIdP(c *fiber.Ctx, p *models.IdentityProvider, event string) {
	var tid uint
	if p.TenantID != nil {
		tid = *p.TenantID
	}
	claims := middleware.GetClaims(c)
	name, role := "", ""
	if claims != nil {
		name, role = claims.Username, string(claims.Role)
	}
	models.CreateAuditLog(h.DB, tid, middleware.GetUserID(c), name, role, c.IP(), string(c.Request().Header.UserAgent()),
		models.AuditActionUpdate, "identity_provider", p.UUID.String(), true, nil, map[string]interface{}{"event": event, "name": p.Name, "issuer": p.Issuer})
}
