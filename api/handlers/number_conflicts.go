package handlers

import (
	"callsign/middleware"
	"callsign/models"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// rejectNumberConflict checks cand against the tenant's other numbers. When
// it collides it writes 409 {"error": <first reason>, "code":
// "number_conflict", "conflicts": [...]} and returns blocked = true.
func rejectNumberConflict(c *fiber.Ctx, db *gorm.DB, tenantID uint, cand models.NumberCandidate) (resp error, blocked bool) {
	conflicts, err := models.FindNumberConflicts(db, tenantID, cand)
	if err != nil {
		log.WithError(err).WithFields(log.Fields{"tenant_id": tenantID, "kind": cand.Kind}).Error("number conflict check failed")
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to check number conflicts"}), true
	}
	if len(conflicts) == 0 {
		return nil, false
	}
	return c.Status(http.StatusConflict).JSON(fiber.Map{
		"error":     conflicts[0].Reason,
		"code":      "number_conflict",
		"conflicts": conflicts,
	}), true
}

// numbersChanged reports whether an update needs a conflict check: the
// numbers it dials changed, or it went from disabled to enabled (disabled
// records don't hold their numbers).
func numbersChanged(before, after models.NumberCandidate, wasEnabled, isEnabled bool) bool {
	if !wasEnabled && isEnabled {
		return true
	}
	if before.Code != after.Code || before.Regex != after.Regex {
		return true
	}
	return !sameNumbers(before.Numbers, after.Numbers)
}

func sameNumbers(a, b []string) bool {
	norm := func(in []string) []string {
		out := make([]string, 0, len(in))
		for _, s := range in {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
		sort.Strings(out)
		return out
	}
	x, y := norm(a), norm(b)
	if len(x) != len(y) {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}
	return true
}

// CheckNumber lets the UI warn about a number while it is typed.
// GET /api/dial-codes/check?number=1001[&regex=^\*57(\d{2})$][&exclude_kind=extension&exclude_id=12]
// number is dialled literally unless regex is given, in which case number is
// the feature code's literal code and regex is what it matches.
// Responds {"available": bool, "conflicts": [...]}.
func (h *Handler) CheckNumber(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	if tenantID == 0 {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Tenant context required"})
	}
	number := strings.TrimSpace(c.Query("number"))
	regex := strings.TrimSpace(c.Query("regex"))
	if number == "" && regex == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "number is required"})
	}
	if regex != "" {
		if _, err := regexp.Compile(regex); err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "invalid regex: " + err.Error()})
		}
	}
	excludeID, _ := strconv.ParseUint(c.Query("exclude_id"), 10, 64)
	cand := models.NumberCandidate{Kind: c.Query("exclude_kind"), ID: uint(excludeID), Code: number, Regex: regex}

	conflicts, err := models.FindNumberConflicts(h.DB, tenantID, cand)
	if err != nil {
		h.logError("API", "CheckNumber: conflict check failed", h.reqFields(c, map[string]interface{}{"error": err.Error()}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to check number"})
	}
	if conflicts == nil {
		conflicts = []models.NumberConflict{}
	}
	return c.JSON(fiber.Map{"available": len(conflicts) == 0, "conflicts": conflicts})
}

// rejectChangedNumbers is rejectNumberConflict for an update of a record
// dialled by plain numbers: it only checks when the numbers changed or the
// record was just enabled.
func (h *Handler) rejectChangedNumbers(c *fiber.Ctx, tenantID uint, kind string, id uint, before, after []string, wasEnabled, isEnabled bool) (resp error, blocked bool) {
	return h.rejectChangedCandidate(c, tenantID,
		models.LiteralCandidate(kind, id, before...), models.LiteralCandidate(kind, id, after...), wasEnabled, isEnabled)
}

// rejectChangedCandidate is rejectChangedNumbers for a prepared candidate.
func (h *Handler) rejectChangedCandidate(c *fiber.Ctx, tenantID uint, b, a models.NumberCandidate, wasEnabled, isEnabled bool) (resp error, blocked bool) {
	if !numbersChanged(b, a, wasEnabled, isEnabled) {
		return nil, false
	}
	return rejectNumberConflict(c, h.DB, tenantID, a)
}

// derefOr returns *p, or def when p is nil.
func derefOr[T any](p *T, def T) T {
	if p == nil {
		return def
	}
	return *p
}
