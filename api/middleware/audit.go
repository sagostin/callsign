package middleware

import (
	"callsign/models"
	"callsign/services/passon"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// auditSnapshot holds all context values captured before the goroutine runs.
// Fiber recycles *fiber.Ctx after the handler returns, so we must not access
// the context from a goroutine — doing so causes nil-pointer panics.
type auditSnapshot struct {
	Method    string
	Path      string
	Status    int
	IP        string
	UserAgent string
	TenantID  uint
	UserID    uint
	Username  string
	Role      string
	NewValue  interface{}
	OldValue  interface{}
	Error     string
}

// AuditMiddleware creates a middleware that logs audit events
func AuditMiddleware(db *gorm.DB) fiber.Handler {
	return func(c *fiber.Ctx) error {
		// Skip for certain paths
		path := c.Path()
		if shouldSkipAudit(path) {
			return c.Next()
		}

		// Only audit write operations
		method := c.Method()
		if method == "GET" || method == "OPTIONS" || method == "HEAD" {
			return c.Next()
		}

		// Get user info from context (set by auth middleware)
		claims, _ := c.Locals("claims").(*Claims)

		var tenantID, userID uint
		var username, role string

		if claims != nil {
			tenantID = GetTenantID(c) // Use helper to get scoped or actual tenant ID
			userID = claims.UserID
			username = claims.Username
			role = string(claims.Role)
		} else if key := GetAPIKey(c); key != nil {
			// A call with an API key is logged under the key's name.
			tenantID = key.TenantID
			username = "API key: " + key.Name + " (" + key.Prefix + ")"
			role = "api_key"
		}

		// Get request body for new value
		var newValue interface{}
		if method == "POST" || method == "PUT" || method == "PATCH" {
			body := c.Body()
			if len(body) > 0 {
				if json.Unmarshal(body, &newValue) == nil {
					newValue = redactSecrets(newValue)
				}
			}
		}

		// Store pre-request state
		c.Locals("audit_tenant_id", tenantID)
		c.Locals("audit_user_id", userID)
		c.Locals("audit_username", username)
		c.Locals("audit_role", role)
		c.Locals("audit_new_value", newValue)

		// Process request
		err := c.Next()
		if passon.Sent(c) {
			return err // the other server logs it
		}

		// Tenant scoping (a system admin working inside a tenant) is
		// resolved by middleware that runs after this one, so read the
		// tenant again now that the request has been handled.
		if claims != nil {
			if scoped := GetTenantID(c); scoped != 0 {
				tenantID = scoped
			}
		}

		// Capture everything we need from the context BEFORE launching the
		// goroutine.  Fiber recycles *fiber.Ctx objects after the handler
		// returns, so accessing c from a goroutine is a use-after-free bug
		// that causes nil-pointer panics (the 502s we were seeing).
		snap := auditSnapshot{
			Method:    method,
			Path:      path,
			Status:    c.Response().StatusCode(),
			IP:        c.IP(),
			UserAgent: c.Get("User-Agent"),
			TenantID:  tenantID,
			UserID:    userID,
			Username:  username,
			Role:      role,
			NewValue:  newValue,
			OldValue:  c.Locals("audit_old_value"),
		}
		if snap.Status >= 400 {
			if errMsg, ok := c.Locals("error").(string); ok {
				snap.Error = errMsg
			}
		}

		go logAuditEvent(db, snap)

		return err
	}
}

func shouldSkipAudit(path string) bool {
	// Skip health checks, static files, etc.
	skipPaths := []string{
		"/health",
		"/api/health",
		"/metrics",
		"/swagger",
		"/favicon",
		"/api/bell/seen", // looking at the alerts changes nothing
		"/api/system/bell/seen",
		"/api/devices/preview", // nor does seeing a settings file
		"/api/extensions/import/check",
		"/api/contacts/import/check",
		"/api/routing/plan",          // nor looking at the dial plan
		"/api/user/greetings/listen", // nor hearing a voice
		"/api/audio-library/voices/listen",
		"/api/audio-library/phrases/listen",
		"/api/system/audio-library/voices/listen",
		"/api/system/audio-library/phrases/listen",
	}

	for _, skip := range skipPaths {
		if strings.HasPrefix(path, skip) {
			return true
		}
	}
	return false
}

func logAuditEvent(db *gorm.DB, s auditSnapshot) {
	// Determine action
	var action models.AuditAction
	switch s.Method {
	case "POST":
		action = models.AuditActionCreate
	case "PUT", "PATCH":
		action = models.AuditActionUpdate
	case "DELETE":
		action = models.AuditActionDelete
	default:
		return
	}

	// Determine resource from path
	resource, resourceID := parseResourceFromPath(s.Path)

	// Check for auth endpoints
	if strings.Contains(s.Path, "/auth/login") {
		action = models.AuditActionLogin
		resource = "auth"
	} else if strings.Contains(s.Path, "/auth/logout") {
		action = models.AuditActionLogout
		resource = "auth"
	}

	// Create audit log
	entry := &models.AuditLog{
		TenantID:   s.TenantID,
		UserID:     s.UserID,
		Username:   s.Username,
		UserRole:   s.Role,
		IPAddress:  s.IP,
		UserAgent:  s.UserAgent,
		Action:     action,
		Resource:   resource,
		ResourceID: resourceID,
		Success:    s.Status >= 200 && s.Status < 400,
	}

	if s.OldValue != nil {
		if data, err := json.Marshal(s.OldValue); err == nil {
			// Round-trip through a generic value so struct fields are
			// redacted the same way as request bodies.
			var generic interface{}
			if json.Unmarshal(data, &generic) == nil {
				if clean, err := json.Marshal(redactSecrets(generic)); err == nil {
					data = clean
				}
			}
			entry.OldValue = data
		}
	}
	if s.NewValue != nil {
		if data, err := json.Marshal(s.NewValue); err == nil {
			entry.NewValue = data
		}
	}

	// Check for error message
	if s.Status >= 400 {
		entry.Error = s.Error
	}

	db.Create(entry)
}

func parseResourceFromPath(path string) (resource, resourceID string) {
	// Paths look like /api/<resource...>/<id>[/<action>], e.g.
	// /api/holidays/3, /api/voicemail/boxes/1001, /api/devices/1/reprovision.
	// The resource is everything before the first id-like segment.
	var parts []string
	for i, p := range strings.Split(strings.Trim(path, "/"), "/") {
		if p == "" || (i == 0 && p == "api") || (i <= 1 && p == "v1") {
			continue
		}
		parts = append(parts, p)
	}
	for i, p := range parts {
		if looksLikeID(p) {
			return strings.Join(parts[:i], "/"), p
		}
	}
	return strings.Join(parts, "/"), ""
}

var (
	auditUUID   = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	auditNumber = regexp.MustCompile(`^\+?[0-9*#]+$`)
)

// looksLikeID reports whether a path segment is a record id: a number, an
// extension or phone number, or a UUID.
func looksLikeID(s string) bool {
	return auditNumber.MatchString(s) || auditUUID.MatchString(s)
}

// secretKey matches field names whose values must never reach the audit
// log: passwords and passphrases, PINs, secrets, tokens and keys, and the
// headers a trunk sends its carrier.
var secretKey = regexp.MustCompile(`(?i)(password|passwd|passphrase|secret|token|pin$|^pin|api_?key|private_?key|auth_?key|credential|^sip_headers$)`)

// maxAuditString: longer strings (a document sent as base64) are cut in
// the audit log.
const maxAuditString = 2048

// redactSecrets replaces the value of every secret-looking field, at any
// depth, with "[redacted]".
func redactSecrets(v interface{}) interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		for k, val := range t {
			if secretKey.MatchString(k) {
				if val != nil && val != "" {
					t[k] = "[redacted]"
				}
				continue
			}
			if s, ok := val.(string); ok && len(s) > maxAuditString {
				t[k] = s[:64] + "… [" + strconv.Itoa(len(s)) + " characters]" // documents sent as base64
				continue
			}
			t[k] = redactSecrets(val)
		}
	case []interface{}:
		for i := range t {
			t[i] = redactSecrets(t[i])
		}
	}
	return v
}

// SetOldValue is a helper to store old value for audit logging
// Call this in handlers before updating a resource
func SetOldValue(c *fiber.Ctx, oldValue interface{}) {
	c.Locals("audit_old_value", oldValue)
}
