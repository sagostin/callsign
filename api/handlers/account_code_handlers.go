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
	"callsign/services/codecheck"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm/clause"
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
	Any    bool     `json:"any"`   // takes whatever is entered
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
			route := codeRoute{Name: r.Name, Global: r.TenantID == nil, Tags: r.Tags, Any: r.AnyCode}
			for j := range codes {
				if codes[j].Usable(time.Now()) && codes[j].Opens([][]string{r.Tags}) {
					route.Codes++
				}
			}
			routes = append(routes, route)
		}
	}
	check, connector := models.CodeCheckOf(h.DB, tenantID)
	return c.JSON(fiber.Map{"data": codes, "routes": routes, "tags": tags, "check": check,
		"check_works": check != nil && check.Enabled && connector != nil && connector.Enabled})
}

// SetAccountCodeCheck: PUT /api/account-codes/check. Which of the tenant's
// connectors decides on codes that aren't on its list; connector_id 0 stops
// asking anyone.
func (h *Handler) SetAccountCodeCheck(c *fiber.Ctx) error {
	var in models.AccountCodeCheck
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	in.TenantID = middleware.GetTenantID(c)
	if in.ConnectorID == 0 {
		if err := h.DB.Where("tenant_id = ?", in.TenantID).Delete(&models.AccountCodeCheck{}).Error; err != nil {
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't save it"})
		}
		return c.JSON(fiber.Map{"data": nil})
	}
	if err := in.Clean(h.DB); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": sentence(err)})
	}
	err := h.DB.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "tenant_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"connector_id", "path", "enabled", "updated_at"})}).Create(&in).Error
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't save it"})
	}
	return c.JSON(fiber.Map{"data": in})
}

// TryAccountCodeCheck: POST /api/account-codes/check/test. Asks the saved
// connector about a code, as a call would.
func (h *Handler) TryAccountCodeCheck(c *fiber.Ctx) error {
	var in struct {
		Pin    string   `json:"pin"`
		Number string   `json:"number"`
		Tags   []string `json:"tags"` // what a rule would ask for
	}
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	tenantID := middleware.GetTenantID(c)
	check, connector := models.CodeCheckOf(h.DB, tenantID)
	if check == nil || connector == nil {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "Pick a connector and save first"})
	}
	pin := strings.TrimSpace(in.Pin)
	if len(pin) == 0 || len(pin) > models.MaxCodeLen || strings.Trim(pin, "0123456789") != "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": fmt.Sprintf("Enter a code of up to %d digits", models.MaxCodeLen)})
	}
	tags, err := models.NormalizeTags(in.Tags)
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": sentence(err)})
	}
	need := [][]string{}
	if len(tags) > 0 {
		need = append(need, tags)
	}
	number := strings.TrimSpace(in.Number)
	code, r, err := codecheck.Ask(h.DB, tenantID, check, connector, codecheck.Question{Code: pin, Dialed: number, NeedsTags: need,
		Number: models.TenantCountry(h.DB, tenantID).ToE164(number), Test: true})
	out := fiber.Map{"status": r.Status, "ms": r.MS, "valid": code != nil, "error": ""}
	switch {
	case errors.Is(err, codecheck.ErrNoAnswer):
		out["error"] = r.Error
	case err != nil:
		out["error"] = sentence(err)
	case code != nil:
		out["name"], out["account_code"], out["tags"], out["opens"] = code.Name, code.OnRecord(), code.Tags, code.Opens(need)
	}
	return c.JSON(fiber.Map{"data": out})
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
