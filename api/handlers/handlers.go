package handlers

import (
	"callsign/config"
	"callsign/middleware"
	"callsign/models"
	"callsign/services/backup"
	"callsign/services/cdr"
	"callsign/services/email"
	"callsign/services/emergency"
	"callsign/services/esl"
	"callsign/services/livemedia"
	"callsign/services/logging"
	"callsign/services/messaging"
	"callsign/services/moving"
	"callsign/services/websocket"
	"callsign/services/xmlcache"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"callsign/services/passon"
	"callsign/services/push"
	"callsign/services/security"
	"callsign/services/trunks"
	"github.com/gofiber/fiber/v2"
	fiberws "github.com/gofiber/websocket/v2"
	log "github.com/sirupsen/logrus"

	"gorm.io/gorm"
)

// Handler holds all HTTP handlers and their dependencies
type Handler struct {
	// Emergency tells people about calls to emergency numbers.
	Emergency           *emergency.Notifier
	DB                  *gorm.DB
	Config              *config.Config
	Auth                *middleware.AuthMiddleware
	ESLManager          *esl.Manager
	Console             *Console
	NotificationManager *NotificationManager
	LogManager          *logging.LogManager
	WSHub               *websocket.Hub
	MsgManager          *messaging.Manager
	CHClient            *cdr.ClickHouseClient
	XMLCache            *xmlcache.XMLCache
	EmailService        *email.Service
	Sentry              *security.Sentry // nil when the IP sentry is disabled
	Trunks              *trunks.Directory
	Backups             *backup.Service
	Moves               *moving.Mover      // nil on a server that works alone
	LiveMedia           *livemedia.Manager // nil until main sets it
	Push                *push.Service
	Wake                Decliner       // nil until main sets it
	Pass                *passon.Sender // nil unless several servers share the load
	// ProvisionLimits turns away an address refused too often by the
	// provisioning fetch (nil: no limit, for tests).
	ProvisionLimits *middleware.ProvisionLimiter
}

// Decliner ends a ring shown on a closed app (the wake module).
type Decliner interface{ Decline(id string) bool }

// NewHandler creates a new Handler instance
func NewHandler(db *gorm.DB, cfg *config.Config) *Handler {
	return &Handler{
		DB:     db,
		Config: cfg,
		Auth:   middleware.NewAuthMiddleware(cfg, db),

		ProvisionLimits: middleware.NewProvisionLimiter(),
		Push:            push.New(db, cfg.PublicURL),
	}
}

// SetSentry sets the IP sentry (nil when disabled)
func (h *Handler) SetSentry(s *security.Sentry) {
	h.Sentry = s
}

// SetESLManager sets the ESL manager reference
func (h *Handler) SetESLManager(m *esl.Manager) {
	h.ESLManager = m
}

// SetWSHub sets the WebSocket hub reference
func (h *Handler) SetWSHub(hub *websocket.Hub) {
	h.WSHub = hub
}

// SetMsgManager sets the messaging manager reference
func (h *Handler) SetMsgManager(mgr *messaging.Manager) {
	h.MsgManager = mgr
}

// SetClickHouse sets the ClickHouse CDR client reference
func (h *Handler) SetClickHouse(ch *cdr.ClickHouseClient) {
	h.CHClient = ch
}

// SetEmailService sets the email service reference
func (h *Handler) SetEmailService(svc *email.Service) {
	h.EmailService = svc
}

// SetXMLCache sets the XML cache reference for cache invalidation
func (h *Handler) SetXMLCache(cache *xmlcache.XMLCache) {
	h.XMLCache = cache
}

// flushXMLCache invalidates the xmlcache so the next mod_xml_curl request
// from FreeSWITCH fetches fresh data from the database. Since all config
// (directory, dialplan, configuration, ACLs) is served dynamically via
// mod_xml_curl, no reloadxml command is needed — FreeSWITCH will pick up
// the changes on the next lookup. For cases where FreeSWITCH has cached
// stale data internally, use the manual "Reload XML" button in the UI.
func (h *Handler) flushXMLCache() {
	if h.XMLCache != nil {
		h.XMLCache.Flush()
		log.Debug("XML cache flushed")
	}
}

// reloadXML flushes the XML cache so FreeSWITCH picks up changes on next xml_curl request.
// No reloadxml ESL command is sent — all config is served dynamically via mod_xml_curl.
func (h *Handler) reloadXML() {
	h.flushXMLCache()
}

// reloadCallcenter flushes the XML cache. Callcenter config is fetched dynamically.
func (h *Handler) reloadCallcenter() {
	h.flushXMLCache()
}

// reloadACL flushes the XML cache. ACL config is fetched dynamically via xml_curl.
func (h *Handler) reloadACL() {
	h.flushXMLCache()
	go func() {
		if h.eslReady("access list change") {
			h.sofiaAPI("reloadacl")
		}
	}()
	h.trunksChanged()
}

// SetLogManager sets the LogManager reference
func (h *Handler) SetLogManager(lm *logging.LogManager) {
	h.LogManager = lm
}

// logRequest logs an API operation via the LogManager (if available).
func (h *Handler) logRequest(level log.Level, logType, message string, fields map[string]interface{}) {
	if h.LogManager != nil {
		h.LogManager.Log(level, logType, message, fields)
	}
}

// logInfo logs an info-level API operation.
func (h *Handler) logInfo(logType, message string, fields map[string]interface{}) {
	h.logRequest(log.InfoLevel, logType, message, fields)
}

// logWarn logs a warn-level API operation (e.g. validation failures, not-found).
func (h *Handler) logWarn(logType, message string, fields map[string]interface{}) {
	h.logRequest(log.WarnLevel, logType, message, fields)
}

// logError logs an error-level API operation (e.g. DB failures, internal errors).
func (h *Handler) logError(logType, message string, fields map[string]interface{}) {
	h.logRequest(log.ErrorLevel, logType, message, fields)
}

// reqFields builds a common fields map for request logging, combining request
// context (method, path, client IP) with any additional fields provided.
func (h *Handler) reqFields(c *fiber.Ctx, extra map[string]interface{}) map[string]interface{} {
	fields := map[string]interface{}{
		"method": c.Method(),
		"path":   c.Path(),
		"ip":     c.IP(),
	}
	for k, v := range extra {
		fields[k] = v
	}
	return fields
}

// =====================
// Helper utilities
// =====================

// getLocalsUint retrieves a uint value from Fiber locals with a default fallback
func getLocalsUint(c *fiber.Ctx, key string, defaultVal uint) uint {
	if val, ok := c.Locals(key).(uint); ok {
		return val
	}
	return defaultVal
}

// getLocalsString retrieves a string value from Fiber locals with a default fallback
func getLocalsString(c *fiber.Ctx, key string, defaultVal string) string {
	if val, ok := c.Locals(key).(string); ok {
		return val
	}
	return defaultVal
}

// =====================
// WebSocket
// =====================

// HandleWebSocket handles the general-purpose real-time event WebSocket endpoint
func (h *Handler) HandleWebSocket(c *fiber.Ctx) error {
	if sent, err := h.passSocket(c); sent {
		return err
	}
	return fiberws.New(func(conn *fiberws.Conn) {
		// Extract token from query param for authentication
		token := conn.Query("token")
		if token == "" {
			conn.WriteJSON(fiber.Map{"error": "token required"})
			conn.Close()
			return
		}

		// Verify token
		claims, err := h.Auth.VerifyToken(token)
		if err != nil {
			conn.WriteJSON(fiber.Map{"error": "invalid token"})
			conn.Close()
			return
		}

		// Create hub client
		clientID := fmt.Sprintf("ws-%d-%d", claims.UserID, time.Now().UnixNano())
		var tenantID uint
		if claims.TenantID != nil {
			tenantID = *claims.TenantID
		}

		// Register with the WebSocket hub using gorilla-compatible type
		// The fiberws.Conn embeds fasthttp/websocket.Conn which is API-compatible
		// For the hub we need a gorilla websocket.Conn, but since the hub
		// uses its own broadcast mechanism, we bridge via a simple read loop
		conn.WriteJSON(fiber.Map{
			"type":    "connected",
			"user_id": claims.UserID,
		})

		_ = clientID
		_ = tenantID

		// Simple keepalive loop — real-time events are pushed via the hub's
		// broadcast mechanism to Notification WS. This endpoint is a fallback.
		for {
			_, _, err := conn.ReadMessage()
			if err != nil {
				break
			}
		}
	})(c)
}

// =====================
// Health & Status
// =====================

// Health returns the health status of the API
func (h *Handler) Health(c *fiber.Ctx) error {
	return c.JSON(fiber.Map{
		"status":    "ok",
		"timestamp": time.Now().UTC(),
		"version":   "1.0.0",
	})
}

// =====================
// Authentication
// =====================

// LoginRequest represents the login request payload
type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Domain   string `json:"domain"`
}

// resolveTenantDomain determines the tenant domain from the request.
// Priority: explicit domain field > Host header. Returns empty string
// for localhost / 127.x which means "no tenant scoping".
func (h *Handler) resolveTenantDomain(c *fiber.Ctx, explicit string) string {
	domain := strings.TrimSpace(explicit)
	if domain == "" {
		domain = c.Hostname()
	}
	// Strip port if present
	if idx := strings.Index(domain, ":"); idx != -1 {
		domain = domain[:idx]
	}
	// Skip tenant scoping for local development
	if domain == "" || domain == "localhost" || strings.HasPrefix(domain, "127.") {
		return ""
	}
	return domain
}

// Login authenticates a user and returns a JWT token
func (h *Handler) Login(c *fiber.Ctx) error {
	var req LoginRequest
	if err := c.BodyParser(&req); err != nil {
		h.logWarn("AUTH", "Login: invalid request payload", h.reqFields(c, map[string]interface{}{"error": err.Error()}))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	// Resolve tenant from the connected domain
	var user models.User
	var userErr error
	domain := h.resolveTenantDomain(c, req.Domain)
	account := middleware.AccountKey("user", domain, req.Username)
	if blocked, err := h.signInWait(c, account); blocked {
		return err
	}

	if domain != "" {
		var tenant models.Tenant
		if err := h.DB.Where("domain = ? AND enabled = true", domain).First(&tenant).Error; err != nil {
			h.logWarn("AUTH", "Login: tenant not found for domain", h.reqFields(c, map[string]interface{}{"domain": domain, "username": req.Username}))
			h.signInFailed(c, account, req.Username, 0)
			return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Invalid credentials"})
		}
		userErr = h.DB.Where("(username = ? OR email = ?) AND tenant_id = ?", req.Username, req.Username, tenant.ID).First(&user).Error
	} else {
		// No tenant resolved (localhost) – global lookup for backward compat
		userErr = h.DB.Where("username = ? OR email = ?", req.Username, req.Username).First(&user).Error
	}

	if userErr != nil {
		h.logWarn("AUTH", "Login: user not found", h.reqFields(c, map[string]interface{}{"username": req.Username, "domain": req.Domain}))
		h.signInFailed(c, account, req.Username, 0)
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Invalid credentials"})
	}

	if !user.CheckPassword(req.Password) {
		h.logWarn("AUTH", "Login: invalid password", h.reqFields(c, map[string]interface{}{"username": req.Username, "user_id": user.ID}))
		h.signInFailed(c, account, req.Username, tenantOf(&user))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Invalid credentials"})
	}
	if !user.Enabled {
		return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "This account is turned off. Ask your administrator."})
	}
	// Checked after the password, so a wrong guess can't learn who the
	// emergency access admins are.
	if models.PasswordRefused(h.DB, &user) {
		return h.passwordRefused(c, &user)
	}

	// With two-step sign-in on, a code from the person's app comes first.
	if h.mfaEnabled(&user, nil) {
		return h.mfaChallenge(c, &user, nil, account, nil)
	}
	return h.finishUserLogin(c, &user, account, models.SessionPassword)
}

// AdminLogin authenticates an admin user
func (h *Handler) AdminLogin(c *fiber.Ctx) error {
	var req LoginRequest
	if err := c.BodyParser(&req); err != nil {
		h.logWarn("AUTH", "AdminLogin: invalid request payload", h.reqFields(c, map[string]interface{}{"error": err.Error()}))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	adminRoles := []models.UserRole{models.RoleSystemAdmin, models.RoleTenantAdmin}

	var user models.User
	var userErr error
	domain := h.resolveTenantDomain(c, req.Domain)
	account := middleware.AccountKey("admin", domain, req.Username)
	if blocked, err := h.signInWait(c, account); blocked {
		return err
	}

	if domain != "" {
		var tenant models.Tenant
		if err := h.DB.Where("domain = ? AND enabled = true", domain).First(&tenant).Error; err != nil {
			// No tenant for this domain — allow global system_admin login only
			h.logInfo("AUTH", "AdminLogin: no tenant for domain, trying global system_admin lookup", h.reqFields(c, map[string]interface{}{"domain": domain, "username": req.Username}))
			userErr = h.DB.Where("(username = ? OR email = ?) AND role = ?",
				req.Username, req.Username, models.RoleSystemAdmin).First(&user).Error
		} else {
			// Tenant-scoped lookup for tenant_admin; system_admin can log in from any domain
			userErr = h.DB.Where("(username = ? OR email = ?) AND role IN ? AND (tenant_id = ? OR role = ?)",
				req.Username, req.Username, adminRoles, tenant.ID, models.RoleSystemAdmin).First(&user).Error
		}
	} else {
		userErr = h.DB.Where("(username = ? OR email = ?) AND role IN ?", req.Username, req.Username, adminRoles).First(&user).Error
	}

	if userErr != nil {
		h.logWarn("AUTH", "AdminLogin: admin user not found or insufficient permissions", h.reqFields(c, map[string]interface{}{"username": req.Username, "domain": req.Domain}))
		h.signInFailed(c, account, req.Username, 0)
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Invalid credentials or insufficient permissions"})
	}

	if !user.CheckPassword(req.Password) {
		h.logWarn("AUTH", "AdminLogin: invalid password", h.reqFields(c, map[string]interface{}{"username": req.Username, "user_id": user.ID}))
		h.signInFailed(c, account, req.Username, tenantOf(&user))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Invalid credentials"})
	}
	if !user.Enabled {
		return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "This account is turned off. Ask your administrator."})
	}
	// Checked after the password, so a wrong guess can't learn who the
	// emergency access admins are.
	if models.PasswordRefused(h.DB, &user) {
		return h.passwordRefused(c, &user)
	}

	// With two-step sign-in on, a code from the person's app comes first.
	if h.mfaEnabled(&user, nil) {
		return h.mfaChallenge(c, &user, nil, account, nil)
	}
	return h.finishUserLogin(c, &user, account, models.SessionPassword)
}

// RegisterRequest represents a user registration payload
type RegisterRequest struct {
	Username  string `json:"username"`
	Email     string `json:"email"`
	Password  string `json:"password"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
}

// Register creates a new user account
func (h *Handler) Register(c *fiber.Ctx) error {
	var req RegisterRequest
	if err := c.BodyParser(&req); err != nil {
		h.logWarn("AUTH", "Register: invalid request payload", h.reqFields(c, map[string]interface{}{"error": err.Error()}))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	// Guard: validate required fields are present
	if req.Email == "" || req.Password == "" || req.Username == "" {
		h.logWarn("AUTH", "Register: missing required fields", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Email, password, and username are required"})
	}

	// Guard: validate email format
	if !isValidEmail(req.Email) {
		h.logWarn("AUTH", "Register: invalid email format", h.reqFields(c, map[string]interface{}{"email": req.Email}))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid email format"})
	}

	// Guard: validate password strength
	if len(req.Password) < 8 {
		h.logWarn("AUTH", "Register: password too short", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Password must be at least 8 characters"})
	}

	// Guard: check if user with email already exists
	var existingUser models.User
	if err := h.DB.Where("email = ? OR username = ?", req.Email, req.Username).First(&existingUser).Error; err == nil {
		h.logWarn("AUTH", "Register: user already exists", h.reqFields(c, map[string]interface{}{"email": req.Email, "username": req.Username}))
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "User with this email or username already exists"})
	}

	// Create new user with hashed password
	user := models.User{
		Username:  req.Username,
		Email:     req.Email,
		FirstName: req.FirstName,
		LastName:  req.LastName,
		Role:      models.RoleUser, // Default role for self-registration
	}

	if err := user.SetPassword(req.Password); err != nil {
		h.logError("AUTH", "Register: failed to hash password", h.reqFields(c, map[string]interface{}{"error": err.Error()}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to process registration"})
	}

	if err := h.DB.Create(&user).Error; err != nil {
		h.logError("AUTH", "Register: failed to create user", h.reqFields(c, map[string]interface{}{"error": err.Error()}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create user"})
	}

	h.logInfo("AUTH", "Register: successful", h.reqFields(c, map[string]interface{}{"user_id": user.ID, "username": user.Username, "email": user.Email}))
	return c.Status(http.StatusCreated).JSON(fiber.Map{
		"message": "User registered successfully",
		"user": fiber.Map{
			"id":         user.ID,
			"uuid":       user.UUID,
			"username":   user.Username,
			"email":      user.Email,
			"first_name": user.FirstName,
			"last_name":  user.LastName,
			"role":       user.Role,
		},
	})
}

// isValidEmail performs basic email format validation
func isValidEmail(email string) bool {
	if email == "" {
		return false
	}
	// Basic format check: contains @ and has domain portion
	atIndex := strings.Index(email, "@")
	if atIndex < 1 || atIndex == len(email)-1 {
		return false
	}
	domain := email[atIndex+1:]
	if domain == "" || !strings.Contains(domain, ".") {
		return false
	}
	return true
}

// ExtensionLoginRequest represents a client/extension login payload
type ExtensionLoginRequest struct {
	Extension    string `json:"extension"`
	Password     string `json:"password"`
	Domain       string `json:"domain"`
	EndpointType string `json:"endpoint_type"` // web_client, mobile_app, desktop_app
	InstanceID   string `json:"instance_id"`   // Client-generated unique ID
	DeviceLabel  string `json:"device_label"`  // e.g. "Chrome Browser"
	AppVersion   string `json:"app_version"`
	OSInfo       string `json:"os_info"`
}

// ExtensionLogin authenticates an extension user and returns a JWT + SIP credentials
// extensionAddressHint is what to type when the portal's address doesn't
// name the tenant.
const extensionAddressHint = "Sign in with your extension's full address, like 1001@your-company.example"

func (h *Handler) ExtensionLogin(c *fiber.Ctx) error {
	var req ExtensionLoginRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	// The extension's own address, 1001@example.com, names the tenant. So
	// does the portal's address when it's the tenant's domain; a shared
	// portal address (or a local one) doesn't.
	typed := false
	if ext, dom, ok := strings.Cut(strings.TrimSpace(req.Extension), "@"); ok {
		req.Extension, req.Domain, typed = strings.TrimSpace(ext), strings.ToLower(strings.TrimSpace(dom)), true
	}
	if req.Extension == "" || req.Password == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Extension and password are required"})
	}

	domain := h.resolveTenantDomain(c, req.Domain)
	if domain == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": extensionAddressHint, "code": "domain_required"})
	}

	account := middleware.AccountKey("extension", domain, req.Extension)
	if blocked, err := h.signInWait(c, account); blocked {
		return err
	}
	var tenant models.Tenant
	if err := h.DB.Where("domain = ? AND enabled = true", domain).First(&tenant).Error; err != nil {
		log.WithField("domain", domain).Debug("ExtensionLogin: tenant not found for domain")
		h.signInFailed(c, account, req.Extension, 0)
		if !typed {
			// The portal's address isn't a tenant's: they need to say which.
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": extensionAddressHint, "code": "domain_required"})
		}
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Invalid credentials"})
	}

	// Look up extension within this tenant
	var ext models.Extension
	if err := h.DB.Where("extension = ? AND tenant_id = ? AND enabled = true", req.Extension, tenant.ID).First(&ext).Error; err != nil {
		h.signInFailed(c, account, req.Extension, tenant.ID)
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Invalid credentials"})
	}

	// Verify web login password
	if !ext.CheckWebPassword(req.Password) {
		h.signInFailed(c, account, req.Extension, tenant.ID)
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Invalid credentials"})
	}
	if !models.EffectivePermissionsOf(h.DB, &ext).Portal {
		return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "Portal access is turned off for this extension"})
	}

	// With two-step sign-in on, a code from the person's app comes first.
	if h.mfaEnabled(nil, &ext) {
		return h.mfaChallenge(c, nil, &ext, account, req)
	}
	return h.finishExtensionLogin(c, req, ext, tenant, account, models.SessionPassword)
}

// finishExtensionLogin starts the portal session and returns it with the
// SIP credentials the web client needs.
func (h *Handler) finishExtensionLogin(c *fiber.Ctx, req ExtensionLoginRequest, ext models.Extension, tenant models.Tenant, account, method string) error {
	// Start the portal session
	token, setup, err := h.startSession(c, account, nil, &ext, method)
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to generate token"})
	}

	// Two-step sign-in is required and not set up: the session can only
	// set it up, so no SIP credentials yet. The person signs in again after.
	if setup {
		return c.JSON(fiber.Map{
			"token": token,
			"extension": fiber.Map{
				"id":        ext.ID,
				"uuid":      ext.UUID,
				"extension": ext.Extension,
				"tenant_id": ext.TenantID,
				"caller_id": ext.EffectiveCallerIDName,
			},
			"sip_domain":              tenant.Domain,
			"softphone_enabled":       false,
			"two_step_setup_required": true,
		})
	}

	// Softphone off for this extension or tenant: the portal still works, but
	// no SIP credentials are issued.
	if !models.SoftphoneAllowed(h.DB, &ext) {
		return c.JSON(fiber.Map{
			"token": token,
			"extension": fiber.Map{
				"id":        ext.ID,
				"uuid":      ext.UUID,
				"extension": ext.Extension,
				"tenant_id": ext.TenantID,
				"caller_id": ext.EffectiveCallerIDName,
			},
			"sip_domain":        tenant.Domain,
			"softphone_enabled": false,
		})
	}

	// Determine endpoint type, default to web_client
	endpointType := models.EndpointTypeWebClient
	switch models.EndpointType(req.EndpointType) {
	case models.EndpointTypeMobileApp, models.EndpointTypeDesktopApp, models.EndpointTypeWebClient:
		endpointType = models.EndpointType(req.EndpointType)
	}

	// Auto-generate instance ID if not provided
	instanceID := req.InstanceID
	if instanceID == "" {
		instanceID = ext.UUID.String()[:8]
	}

	// Check for existing registration for this extension + instance + type
	var reg models.ClientRegistration
	reused := false
	if err := h.DB.Where(
		"extension_id = ? AND instance_id = ? AND endpoint_type = ? AND tenant_id = ?",
		ext.ID, instanceID, endpointType, tenant.ID,
	).First(&reg).Error; err == nil {
		reused = true
	} else {
		// Provision a new client registration
		regUser := models.GenerateRegistrationUser(endpointType, ext.Extension, instanceID)
		reg = models.ClientRegistration{
			TenantID:         tenant.ID,
			ExtensionID:      &ext.ID,
			EndpointType:     endpointType,
			RegistrationUser: regUser,
			InstanceID:       instanceID,
			DisplayName:      ext.EffectiveCallerIDName,
			DeviceLabel:      req.DeviceLabel,
			AppVersion:       req.AppVersion,
			OSInfo:           req.OSInfo,
			AllowOutbound:    true,
			WebRTC:           endpointType == models.EndpointTypeWebClient,
			Status:           "provisioned",
			Enabled:          true,
		}
		if ext.UserID != nil {
			reg.UserID = ext.UserID
		}

		if err := h.DB.Create(&reg).Error; err != nil {
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to provision SIP credentials"})
		}
		h.reloadXML()
	}

	return c.JSON(fiber.Map{
		"token": token,
		"extension": fiber.Map{
			"id":        ext.ID,
			"uuid":      ext.UUID,
			"extension": ext.Extension,
			"tenant_id": ext.TenantID,
			"caller_id": ext.EffectiveCallerIDName,
		},
		"sip_user":          reg.RegistrationUser,
		"sip_password":      reg.RegistrationPass,
		"sip_domain":        tenant.Domain,
		"reused":            reused,
		"softphone_enabled": true,
	})
}

// RequestPasswordReset initiates a password reset
func (h *Handler) RequestPasswordReset(c *fiber.Ctx) error {
	var req struct {
		Email string `json:"email"`
	}
	if err := c.BodyParser(&req); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	// Fail fast: validate email presence
	if strings.TrimSpace(req.Email) == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Email is required"})
	}

	// Normalize and validate email format
	email := strings.ToLower(strings.TrimSpace(req.Email))
	if !isValidEmail(email) {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid email format"})
	}

	// Look up user by email (silently fail to prevent email enumeration)
	var user models.User
	if err := h.DB.Where("email = ?", email).First(&user).Error; err != nil {
		return c.JSON(fiber.Map{"message": "If an account exists, a reset link has been sent"})
	}
	// With SSO only, a reset would be a way around the provider. The answer
	// is the same, so it doesn't tell who signs in how.
	if models.PasswordRefused(h.DB, &user) {
		h.logInfo("Auth", "PasswordReset refused: SSO only", map[string]interface{}{"user_id": user.ID})
		return c.JSON(fiber.Map{"message": "If an account exists, a reset link has been sent"})
	}

	// Generate cryptographically secure reset token
	token, err := generateSecureToken(32)
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to generate reset token"})
	}

	// Store only a SHA-256 hash, so a database or log reader can't use it.
	// The step that consumes the token must hash what the user presents and
	// compare against this.
	sum := sha256.Sum256([]byte(token))
	resetToken := &models.PasswordResetToken{
		Token:     hex.EncodeToString(sum[:]),
		UserID:    user.ID,
		ExpiresAt: time.Now().Add(time.Hour),
	}
	if err := h.DB.Create(resetToken).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to store reset token"})
	}

	h.logInfo("Auth", "PasswordReset", map[string]interface{}{"user_id": user.ID})

	// Send reset email via email service
	if h.EmailService != nil {
		if err := h.EmailService.SendPasswordResetEmail(email, token); err != nil {
			h.logInfo("Auth", "PasswordResetEmailFailed", map[string]interface{}{
				"user_id": user.ID,
				"email":   email,
				"error":   err.Error(),
			})
		}
	}

	return c.JSON(fiber.Map{
		"message": "If an account exists, a reset link has been sent",
	})
}

// generateSecureToken creates a cryptographically secure random token
func generateSecureToken(length int) (string, error) {
	bytes := make([]byte, length)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return base64.URLEncoding.EncodeToString(bytes), nil
}

// GetProfile returns the current user's profile
// publicTenant is the part of a tenant any of its users may see: not the
// provisioning secret (which unlocks phone configs with SIP passwords) or the
// settings JSON (which holds SMTP and messaging credentials).
func publicTenant(t *models.Tenant) fiber.Map {
	if t == nil {
		return nil
	}
	return fiber.Map{
		"id":      t.ID,
		"uuid":    t.UUID,
		"name":    t.Name,
		"domain":  t.Domain,
		"enabled": t.Enabled,
	}
}

func (h *Handler) GetProfile(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	// Extension logins carry no user: answer from the extension instead.
	if claims.UserID == 0 && claims.ExtensionID != nil {
		var ext models.Extension
		if err := h.DB.Preload("Tenant").Where("id = ? AND enabled = ?", *claims.ExtensionID, true).First(&ext).Error; err != nil {
			return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Extension not found"})
		}
		return c.JSON(fiber.Map{
			"id":                      ext.ID,
			"uuid":                    ext.UUID,
			"username":                ext.Extension,
			"extension":               ext.Extension,
			"extension_id":            ext.ID,
			"display_name":            ext.EffectiveCallerIDName,
			"role":                    models.RoleUser,
			"tenant_id":               ext.TenantID,
			"tenant":                  publicTenant(&ext.Tenant),
			"two_step_setup_required": claims.Setup,
		})
	}

	var user models.User
	if err := h.DB.Preload("Tenant").First(&user, claims.UserID).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "User not found"})
	}

	return c.JSON(fiber.Map{
		"id":                      user.ID,
		"uuid":                    user.UUID,
		"username":                user.Username,
		"email":                   user.Email,
		"first_name":              user.FirstName,
		"last_name":               user.LastName,
		"phone_number":            user.PhoneNumber,
		"extension":               user.Extension,
		"role":                    user.Role,
		"access":                  h.adminAccess(&user),
		"tenant_id":               user.TenantID,
		"tenant":                  publicTenant(user.Tenant),
		"last_login":              user.LastLogin,
		"created_at":              user.CreatedAt,
		"two_step_setup_required": claims.Setup,
	})
}

// ChangePasswordRequest represents the change password payload
type ChangePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

// ChangePassword updates the authenticated user's password
func (h *Handler) ChangePassword(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	var req ChangePasswordRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	var user models.User
	if err := h.DB.First(&user, claims.UserID).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "User not found"})
	}

	if !user.CheckPassword(req.CurrentPassword) {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Current password is incorrect"})
	}

	if err := user.SetPassword(req.NewPassword); err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to set password"})
	}

	if err := h.DB.Save(&user).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save password"})
	}
	// Anyone else signed in as this user is signed out; this session stays.
	models.RevokeUserSessions(h.DB, user.ID, middleware.GetSessionID(c), models.RevokedPassword)

	return c.JSON(fiber.Map{"message": "Password updated successfully"})
}

// Logout ends the request's session: its tokens stop working.
func (h *Handler) Logout(c *fiber.Ctx) error {
	if sid := middleware.GetSessionID(c); sid != "" {
		models.RevokeSessions(h.DB, func(q *gorm.DB) *gorm.DB { return q.Where("key = ?", sid) }, models.RevokedLogout)
	}
	return c.JSON(fiber.Map{"message": "Logged out successfully"})
}

// RefreshToken gives a new short token for a session that's still alive.
// It's a public route: the token it's given may have expired, as long as
// its session hasn't (a laptop that slept keeps its sign-in).
func (h *Handler) RefreshToken(c *fiber.Ctx) error {
	token, _, err := h.Auth.Refresh(bearer(c))
	if errors.Is(err, middleware.ErrNotNow) {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "The database can't be reached. Try again in a moment"})
	}
	if err != nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Your sign-in has ended. Sign in again."})
	}
	return c.JSON(fiber.Map{"token": token})
}

func tenantOf(u *models.User) uint {
	if u.TenantID == nil {
		return 0
	}
	return *u.TenantID
}

// finishUserLogin starts a user's session and returns it.
func (h *Handler) finishUserLogin(c *fiber.Ctx, user *models.User, account, method string) error {
	now := time.Now()
	h.DB.Model(user).Update("last_login", now)

	token, setup, err := h.startSession(c, account, user, nil, method)
	if err != nil {
		h.logError("AUTH", "Sign-in: failed to generate token", h.reqFields(c, map[string]interface{}{"error": err.Error(), "user_id": user.ID}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to generate token"})
	}

	h.logInfo("AUTH", "Sign-in: successful", h.reqFields(c, map[string]interface{}{"user_id": user.ID, "username": user.Username, "role": user.Role, "method": method}))
	return c.JSON(fiber.Map{
		"token": token,
		"user": fiber.Map{
			"id":        user.ID,
			"uuid":      user.UUID,
			"username":  user.Username,
			"email":     user.Email,
			"role":      user.Role,
			"access":    h.adminAccess(user),
			"tenant_id": user.TenantID,
		},
		"two_step_setup_required": setup,
	})
}
