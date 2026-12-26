package handlers

import (
	"fmt"
	"net/http"
	"net/mail"
	"strings"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/messaging"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm/clause"
)

// Who is told when someone in the tenant dials an emergency number, and
// the calls that were made.

// maxEmergencyRecipients of each kind.
const maxEmergencyRecipients = 20

func (h *Handler) GetEmergencyAlerts(c *fiber.Ctx) error {
	return c.JSON(fiber.Map{"data": models.EmergencyAlertsOf(h.DB, middleware.GetTenantID(c))})
}

func (h *Handler) UpdateEmergencyAlerts(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	var in struct {
		Emails   []string `json:"emails"`
		Phones   []string `json:"phones"`
		TextFrom string   `json:"text_from"`
	}
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	a := models.EmergencyAlerts{TenantID: tenantID, Emails: cleanList(in.Emails), Phones: []string{}, TextFrom: strings.TrimSpace(in.TextFrom)}
	bad := func(format string, args ...interface{}) error {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": fmt.Sprintf(format, args...)})
	}
	for _, e := range a.Emails {
		if p, err := mail.ParseAddress(e); err != nil || p.Address != e {
			return bad("%q isn't an email address", e)
		}
	}
	for _, p := range cleanList(in.Phones) {
		n := messaging.E164(h.DB, tenantID, p)
		if !strings.HasPrefix(n, "+") || len(n) < 9 || !models.ValidCallerIDNumber(n) {
			return bad("%q isn't a phone number that can be texted", p)
		}
		a.Phones = append(a.Phones, n)
	}
	a.Phones = cleanList(a.Phones)
	if len(a.Emails) > maxEmergencyRecipients || len(a.Phones) > maxEmergencyRecipients {
		return bad("Up to %d email addresses and %d phone numbers", maxEmergencyRecipients, maxEmergencyRecipients)
	}
	if len(a.Phones) == 0 {
		a.TextFrom = ""
	} else {
		var n int64
		h.DB.Model(&models.Destination{}).Where("tenant_id = ? AND destination_number = ? AND sms_enabled = ?", tenantID, a.TextFrom, true).Count(&n)
		if a.TextFrom == "" || n == 0 {
			return bad("Choose one of your texting numbers to send the texts from")
		}
	}
	err := h.DB.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "tenant_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"emails", "phones", "text_from", "updated_at"})}).Create(&a).Error
	if err != nil {
		h.logError("EMERGENCY", "UpdateEmergencyAlerts: failed to save", h.reqFields(c, map[string]interface{}{"error": err.Error()}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save who is alerted"})
	}
	return c.JSON(fiber.Map{"data": a})
}

// cleanList trims a list and drops empty and repeated entries.
func cleanList(in []string) []string {
	out, seen := []string{}, map[string]bool{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if k := strings.ToLower(s); s != "" && !seen[k] {
			seen[k] = true
			out = append(out, s)
		}
	}
	return out
}

// TestEmergencyAlerts sends a test to everyone on the saved list.
func (h *Handler) TestEmergencyAlerts(c *fiber.Ctx) error {
	a := models.EmergencyAlertsOf(h.DB, middleware.GetTenantID(c))
	if a.Empty() {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Nobody is on the list yet"})
	}
	if h.Emergency == nil {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "Alerts aren't running"})
	}
	return c.JSON(fiber.Map{"data": h.Emergency.Test(a.TenantID, a)})
}

func (h *Handler) ListEmergencyCalls(c *fiber.Ctx) error {
	calls := []models.EmergencyCall{}
	if err := h.DB.Where("tenant_id = ?", middleware.GetTenantID(c)).Order("started_at DESC").Limit(100).Find(&calls).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to retrieve emergency calls"})
	}
	return c.JSON(fiber.Map{"data": calls})
}
