package handlers

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/apikeys"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"gorm.io/datatypes"
)

// API keys for the public API (/api/v1), managed by tenant admins.

// maxAPIKeys is how many working keys a tenant can have.
const maxAPIKeys = 50

type apiKeyInput struct {
	Name        string                   `json:"name"`
	Scopes      []string                 `json:"scopes"`
	Constraints models.APIKeyConstraints `json:"constraints"`
	AllowedIPs  []string                 `json:"allowed_ips"`
	ExpiresAt   *time.Time               `json:"expires_at"`
}

// apply checks the input and copies it onto key; it returns a message
// for the admin, or "".
func (h *Handler) applyAPIKey(tenantID uint, in *apiKeyInput, key *models.APIKey) string {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 100 {
		return "Give the key a name of up to 100 characters, such as the system that uses it"
	}
	scopes, err := apikeys.NormalizeScopes(in.Scopes)
	if err != nil {
		return err.Error()
	}
	ips, err := apikeys.NormalizeIPs(in.AllowedIPs)
	if err != nil {
		return err.Error()
	}
	if in.ExpiresAt != nil && !in.ExpiresAt.After(time.Now()) {
		return "The expiry date must be in the future"
	}
	if n := len(in.Constraints.FaxBoxes); n > 0 {
		var found int64
		h.DB.Model(&models.FaxBox{}).Where("tenant_id = ? AND id IN ?", tenantID, in.Constraints.FaxBoxes).Count(&found)
		if int(found) != n {
			return "Choose fax boxes of this tenant"
		}
	}
	if e := in.Constraints.Extensions; e != nil {
		tags, err := models.NormalizeTags(e.Tags)
		if err != nil {
			return "Extension tags: " + err.Error()
		}
		if len(tags) == 0 {
			in.Constraints.Extensions = nil
		} else {
			e.Tags = tags
		}
	}
	if o := in.Constraints.Originate; o != nil && (o.MaxConcurrent < 0 || o.MaxConcurrent > models.MaxConcurrentCallsLimit) {
		return fmt.Sprintf("Calls at once must be 1 to %d", models.MaxConcurrentCallsLimit)
	}
	cons, _ := json.Marshal(in.Constraints)
	key.Name, key.Scopes, key.AllowedIPs, key.ExpiresAt = in.Name, scopes, ips, in.ExpiresAt
	key.Constraints = datatypes.JSON(cons)
	return ""
}

// ListAPIKeys lists the tenant's keys (never their secrets) and the
// scopes keys can have.
// GET /api/tenant/api-keys
func (h *Handler) ListAPIKeys(c *fiber.Ctx) error {
	var keys []models.APIKey
	h.DB.Where("tenant_id = ?", middleware.GetTenantID(c)).Order("revoked_at IS NOT NULL, created_at DESC").Find(&keys)
	return c.JSON(fiber.Map{"keys": keys, "scopes": apikeys.Scopes})
}

// CreateAPIKey makes a key. Its token is in this answer only.
// POST /api/tenant/api-keys
func (h *Handler) CreateAPIKey(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	var in apiKeyInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	var n int64
	h.DB.Model(&models.APIKey{}).Where("tenant_id = ? AND revoked_at IS NULL", tenantID).Count(&n)
	if n >= maxAPIKeys {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"error": "A tenant can have at most " + strconv.Itoa(maxAPIKeys) + " keys; revoke one first"})
	}
	key := models.APIKey{UUID: uuid.New(), TenantID: tenantID, CreatedBy: middleware.GetUserID(c)}
	if msg := h.applyAPIKey(tenantID, &in, &key); msg != "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	token, prefix, hash, err := apikeys.New()
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Could not make a key"})
	}
	key.Prefix, key.SecretHash = prefix, hash
	if err := h.DB.Create(&key).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Could not save the key"})
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"key": key, "token": token})
}

func (h *Handler) findAPIKey(c *fiber.Ctx) (*models.APIKey, error) {
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)
	var key models.APIKey
	err := h.DB.Where("id = ? AND tenant_id = ?", id, middleware.GetTenantID(c)).First(&key).Error
	return &key, err
}

// UpdateAPIKey changes a working key's name, scopes, limits or expiry.
// PUT /api/tenant/api-keys/:id
func (h *Handler) UpdateAPIKey(c *fiber.Ctx) error {
	key, err := h.findAPIKey(c)
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "API key not found"})
	}
	if key.RevokedAt != nil {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"error": "This key was revoked"})
	}
	var in apiKeyInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	middleware.SetOldValue(c, *key)
	if msg := h.applyAPIKey(key.TenantID, &in, key); msg != "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	if err := h.DB.Select("name", "scopes", "constraints", "allowed_ips", "expires_at", "updated_at").Save(key).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Could not save the key"})
	}
	return c.JSON(fiber.Map{"key": key})
}

// RevokeAPIKey stops a key working at once. The key stays listed, for
// the audit log.
// DELETE /api/tenant/api-keys/:id
func (h *Handler) RevokeAPIKey(c *fiber.Ctx) error {
	key, err := h.findAPIKey(c)
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "API key not found"})
	}
	if key.RevokedAt == nil {
		now := time.Now()
		h.DB.Model(key).Update("revoked_at", now)
	}
	return c.JSON(fiber.Map{"message": "API key revoked"})
}
