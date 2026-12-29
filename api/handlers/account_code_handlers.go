package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// A tenant's account codes (models.AccountCode): what callers enter for
// routing rules that ask for one.

// accountCodeInput is a code as it's saved. The digits are called pin so
// the audit log redacts them (middleware.redactSecrets).
type accountCodeInput struct {
	Name      string     `json:"name"`
	Pin       string     `json:"pin"` // empty keeps the saved one
	Account   string     `json:"account_code"`
	Tags      []string   `json:"tags"`
	Enabled   *bool      `json:"enabled"`
	ExpiresAt *time.Time `json:"expires_at"`
}

// codeRoute is a rule that asks this tenant's callers for a code.
type codeRoute struct {
	Name   string   `json:"name"`
	Global bool     `json:"global"`
	Tags   []string `json:"tags"`
	Codes  int      `json:"codes"` // how many work for it now
}

// ListAccountCodes: GET /api/account-codes
func (h *Handler) ListAccountCodes(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	codes := []models.AccountCode{}
	err := h.DB.Where("tenant_id = ?", tenantID).Order("name, id").Find(&codes).Error
	rules, err2 := models.RoutingRules(h.DB, tenantID)
	tags, err3 := models.TenantTags(h.DB, tenantID)
	if errors.Join(err, err2, err3) != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't load the account codes"})
	}
	routes := []codeRoute{}
	seen := map[uint]bool{}
	for i := range rules {
		for _, r := range []*models.DefaultOutboundRoute{&rules[i].Route, rules[i].Via} {
			if r == nil || !r.NeedsCode || seen[r.ID] {
				continue
			}
			seen[r.ID] = true
			route := codeRoute{Name: r.Name, Global: r.TenantID == nil, Tags: r.Tags}
			for j := range codes {
				if codes[j].Usable(time.Now()) && codes[j].Opens([][]string{r.Tags}) {
					route.Codes++
				}
			}
			routes = append(routes, route)
		}
	}
	return c.JSON(fiber.Map{"data": codes, "routes": routes, "tags": tags})
}

// applyAccountCode puts in on code. The error is for the person saving it.
func (h *Handler) applyAccountCode(in accountCodeInput, code *models.AccountCode) error {
	code.Name, code.Account, code.Tags, code.ExpiresAt = in.Name, in.Account, in.Tags, in.ExpiresAt
	if in.Enabled != nil {
		code.Enabled = *in.Enabled
	}
	if err := code.Clean(); err != nil {
		return errors.New(sentence(err))
	}
	if pin := strings.TrimSpace(in.Pin); pin != "" || code.ID == 0 {
		if err := code.SetDigits(h.DB, pin); err != nil {
			return errors.New(sentence(err))
		}
	}
	return nil
}

func (h *Handler) tooManyCodes(tenantID uint, more int) bool {
	var n int64
	h.DB.Model(&models.AccountCode{}).Where("tenant_id = ?", tenantID).Count(&n)
	return int(n)+more > models.MaxAccountCodes
}

// CreateAccountCode: POST /api/account-codes
func (h *Handler) CreateAccountCode(c *fiber.Ctx) error {
	var in accountCodeInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	code := models.AccountCode{TenantID: middleware.GetTenantID(c), Enabled: true}
	if h.tooManyCodes(code.TenantID, 1) {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": fmt.Sprintf("A tenant can have %d account codes", models.MaxAccountCodes)})
	}
	if err := h.applyAccountCode(in, &code); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if err := h.DB.Create(&code).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't save the account code"})
	}
	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": code})
}

// ImportAccountCodes: POST /api/account-codes/import. Ones that can't be
// added come back by row with the reason; the rest go in.
func (h *Handler) ImportAccountCodes(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	var in struct {
		Codes []accountCodeInput `json:"codes"`
	}
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	if h.tooManyCodes(tenantID, len(in.Codes)) {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": fmt.Sprintf("A tenant can have %d account codes", models.MaxAccountCodes)})
	}
	added, skipped := 0, []fiber.Map{}
	for i, row := range in.Codes {
		code := models.AccountCode{TenantID: tenantID, Enabled: true}
		err := h.applyAccountCode(row, &code)
		if err == nil && h.DB.Create(&code).Error != nil {
			err = errors.New("Couldn't be saved")
		}
		if err != nil {
			skipped = append(skipped, fiber.Map{"row": i + 1, "name": row.Name, "error": err.Error()})
			continue
		}
		added++
	}
	return c.JSON(fiber.Map{"data": fiber.Map{"added": added, "skipped": skipped}})
}

func (h *Handler) accountCodeOf(c *fiber.Ctx) (*models.AccountCode, bool) {
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)
	var code models.AccountCode
	err := h.DB.Where("id = ? AND tenant_id = ?", id, middleware.GetTenantID(c)).First(&code).Error
	return &code, err == nil
}

// UpdateAccountCode: PUT /api/account-codes/:id
func (h *Handler) UpdateAccountCode(c *fiber.Ctx) error {
	code, ok := h.accountCodeOf(c)
	if !ok {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Account code not found"})
	}
	var in accountCodeInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	if err := h.applyAccountCode(in, code); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	// Not its uses: a call may be counted meanwhile.
	if err := h.DB.Omit("uses", "last_used_at").Save(code).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't save the account code"})
	}
	return c.JSON(fiber.Map{"data": code})
}

// DeleteAccountCode: DELETE /api/account-codes/:id
func (h *Handler) DeleteAccountCode(c *fiber.Ctx) error {
	code, ok := h.accountCodeOf(c)
	if !ok {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Account code not found"})
	}
	if err := h.DB.Delete(code).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't delete the account code"})
	}
	return c.JSON(fiber.Map{"message": "Account code deleted"})
}
