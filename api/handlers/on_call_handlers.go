package handlers

import (
	"fmt"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/messaging"
	"callsign/services/oncall"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm/clause"
)

// On-call lists: who a mailbox tells about a new message.

// onCallView is a list and who is first on it now.
func (h *Handler) onCallView(l models.OnCallList) fiber.Map {
	first := ""
	if o := l.Order(time.Now().In(models.TenantLocation(h.DB, l.TenantID))); len(o) > 0 {
		first = o[0].Name
	}
	return fiber.Map{"data": l, "first_now": first}
}

func (h *Handler) GetOnCallList(c *fiber.Ctx) error {
	var box models.VoicemailBox
	if h.findVoicemailBox(c, &box) != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Voicemail box not found"})
	}
	l, err := models.OnCallListOf(h.DB, box.TenantID, box.ID)
	if err != nil {
		h.logError("VOICEMAIL", "GetOnCallList: failed to read", h.reqFields(c, map[string]interface{}{"error": err.Error()}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to read the on-call list"})
	}
	return c.JSON(h.onCallView(l))
}

func (h *Handler) UpdateOnCallList(c *fiber.Ctx) error {
	var box models.VoicemailBox
	if h.findVoicemailBox(c, &box) != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Voicemail box not found"})
	}
	var l models.OnCallList
	if err := c.BodyParser(&l); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	l.ID, l.TenantID, l.BoxID, l.UpdatedAt = 0, box.TenantID, box.ID, time.Now()
	if err := h.checkOnCallList(&l); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	err := h.DB.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "box_id"}}, DoUpdates: clause.AssignmentColumns([]string{
		"updated_at", "enabled", "contacts", "rounds", "wait_minutes", "rotate", "rotate_from", "rotate_hour", "call_from", "text_from", "missed_email",
	})}).Create(&l).Error
	if err != nil {
		h.logError("VOICEMAIL", "UpdateOnCallList: failed to save", h.reqFields(c, map[string]interface{}{"error": err.Error()}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save the on-call list"})
	}
	return c.JSON(h.onCallView(l))
}

// checkOnCallList tidies a list and says what's wrong with it. What can't
// work is refused now, rather than found out at night.
func (h *Handler) checkOnCallList(l *models.OnCallList) error {
	if l.Contacts == nil {
		l.Contacts = []models.OnCallContact{}
	}
	if len(l.Contacts) > oncall.MaxContacts {
		return fmt.Errorf("Up to %d people", oncall.MaxContacts)
	}
	if l.Enabled && len(l.Contacts) == 0 {
		return fmt.Errorf("Add someone to tell first")
	}
	if l.Rounds < 1 || l.Rounds > oncall.MaxRounds {
		return fmt.Errorf("Go through the list 1 to %d times", oncall.MaxRounds)
	}
	if l.WaitMinutes < 1 || l.WaitMinutes > oncall.MaxWait {
		return fmt.Errorf("The wait must be 1 to %d minutes", oncall.MaxWait)
	}
	l.CallFrom, l.TextFrom, l.MissedEmail = strings.TrimSpace(l.CallFrom), strings.TrimSpace(l.TextFrom), strings.TrimSpace(l.MissedEmail)
	calls, texts := false, false
	for i := range l.Contacts {
		p := &l.Contacts[i]
		p.Name, p.Number = strings.TrimSpace(p.Name), strings.TrimSpace(p.Number)
		if p.Name == "" || len(p.Name) > 60 {
			return fmt.Errorf("Give person %d a name, up to 60 characters", i+1)
		}
		var ext int64
		if err := h.DB.Model(&models.Extension{}).Where("tenant_id = ? AND extension = ?", l.TenantID, p.Number).Count(&ext).Error; err != nil {
			return fmt.Errorf("Couldn't check %s's number, try again", p.Name)
		}
		outside := ext == 0
		if outside {
			n := messaging.E164(h.DB, l.TenantID, p.Number)
			if !models.IsE164(n) {
				return fmt.Errorf("%s: %q is neither one of your extensions nor a full phone number", p.Name, p.Number)
			}
			p.Number = n
		}
		switch p.By {
		case models.OnCallByCall, models.OnCallByText, models.OnCallByBoth:
		default:
			return fmt.Errorf("Choose how %s is told", p.Name)
		}
		if p.By != models.OnCallByCall {
			if !outside {
				return fmt.Errorf("%s: an extension can't be texted. Use a mobile number, or a call", p.Name)
			}
			texts = true
		}
		if outside && p.By != models.OnCallByText {
			if _, err := oncall.PickRoute(h.DB, l.TenantID, p.Number); err != nil {
				return fmt.Errorf("%s can't be called: %s", p.Name, err.Error())
			}
			calls = true
		}
	}
	if !calls {
		l.CallFrom = ""
	} else if !models.OwnsNumber(h.DB, l.TenantID, l.CallFrom) {
		return fmt.Errorf("Choose which of your numbers the calls come from")
	}
	if !texts {
		l.TextFrom = ""
	} else {
		var n int64
		h.DB.Model(&models.Destination{}).Where("tenant_id = ? AND destination_number = ? AND sms_enabled = ?", l.TenantID, l.TextFrom, true).Count(&n)
		if l.TextFrom == "" || n == 0 {
			return fmt.Errorf("Choose one of your texting numbers to send the texts from")
		}
		if l.Enabled && !models.ModuleEnabled(h.DB, l.TenantID, models.ModuleTexting) {
			return fmt.Errorf("Texting is turned off for this tenant, so nobody can be told by text")
		}
	}
	switch l.Rotate {
	case models.OnCallRotateNever:
		l.RotateFrom, l.RotateHour = "", 0
	case models.OnCallRotateDaily, models.OnCallRotateWeekly:
		if _, err := time.Parse("2006-01-02", l.RotateFrom); err != nil {
			return fmt.Errorf("Choose the day the first person starts")
		}
		if l.RotateHour < 0 || l.RotateHour > 23 {
			return fmt.Errorf("The handover hour must be 0 to 23")
		}
	default:
		return fmt.Errorf("The list can stay as it is, or change daily or weekly")
	}
	if l.MissedEmail != "" {
		if p, err := mail.ParseAddress(l.MissedEmail); err != nil || p.Address != l.MissedEmail {
			return fmt.Errorf("%q isn't an email address", l.MissedEmail)
		}
	}
	return nil
}

// ListOnCallAlerts lists the tenant's latest alerts, newest first.
func (h *Handler) ListOnCallAlerts(c *fiber.Ctx) error {
	alerts := []models.OnCallAlert{}
	if err := h.DB.Where("tenant_id = ?", middleware.GetTenantID(c)).Order("id DESC").Limit(100).Find(&alerts).Error; err != nil {
		h.logError("VOICEMAIL", "ListOnCallAlerts: failed to read", h.reqFields(c, map[string]interface{}{"error": err.Error()}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to read the on-call alerts"})
	}
	return c.JSON(fiber.Map{"data": alerts})
}

func (h *Handler) StopOnCallAlert(c *fiber.Ctx) error {
	id, err := strconv.ParseUint(c.Params("id"), 10, 32)
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid alert ID"})
	}
	if !oncall.Stop(h.DB, middleware.GetTenantID(c), uint(id)) {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "This alert is already over"})
	}
	return c.JSON(fiber.Map{"message": "Alert stopped"})
}
