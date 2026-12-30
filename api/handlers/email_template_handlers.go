package handlers

import (
	"net/http"
	"strings"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm/clause"
)

const maxEmailBody = 20000

type emailTemplateView struct {
	models.EmailTemplateKind
	Subject    string `json:"subject"`
	Body       string `json:"body"`
	Customised bool   `json:"customised"`
	// What this owner gets without its own wording: the system's
	// ("system") or the built-in one ("default").
	InheritedSubject string `json:"inherited_subject"`
	InheritedBody    string `json:"inherited_body"`
	InheritedFrom    string `json:"inherited_from"`
}

// emailView describes one kind for an owner (a tenant, or 0 for the
// system).
func (h *Handler) emailView(owner uint, k models.EmailTemplateKind) emailTemplateView {
	v := emailTemplateView{EmailTemplateKind: k}
	v.InheritedSubject, v.InheritedBody, v.InheritedFrom = models.InheritedEmail(h.DB, owner, k.Kind)
	v.Subject, v.Body = v.InheritedSubject, v.InheritedBody
	var row models.EmailTemplate
	if h.DB.Where("tenant_id = ? AND kind = ?", owner, k.Kind).First(&row).Error == nil {
		v.Subject, v.Body, v.Customised = row.Subject, row.Body, true
	}
	return v
}

// SystemEmailScope goes before the email template handlers on the system
// routes, so they edit the system-wide templates.
func (h *Handler) SystemEmailScope(c *fiber.Ctx) error {
	c.Locals("emailScope", "system")
	return c.Next()
}

// emailOwner is the tenant the request edits, or 0 on the system routes.
func emailOwner(c *fiber.Ctx) uint {
	if c.Locals("emailScope") == "system" {
		return models.SystemEmailTenantID
	}
	return middleware.GetTenantID(c)
}

// ListEmailTemplates returns every notification with the owner's wording
// (a tenant's, or the system's on /system routes), what it inherits, and
// the placeholders it can use.
func (h *Handler) ListEmailTemplates(c *fiber.Ctx) error {
	owner := emailOwner(c)
	out := make([]emailTemplateView, 0, len(models.EmailTemplateKinds))
	for _, k := range models.EmailTemplateKinds {
		out = append(out, h.emailView(owner, k))
	}
	return c.JSON(fiber.Map{"data": out})
}

type emailTemplateInput struct {
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

// checkEmailTemplate validates a draft for a kind; it returns the cleaned
// subject and body, or an error message for the admin.
func checkEmailTemplate(k models.EmailTemplateKind, in emailTemplateInput) (string, string, fiber.Map) {
	subject := strings.TrimSpace(in.Subject)
	body := strings.ReplaceAll(in.Body, "\r\n", "\n")
	switch {
	case subject == "":
		return "", "", fiber.Map{"error": "Subject is required"}
	case strings.ContainsAny(subject, "\r\n"):
		return "", "", fiber.Map{"error": "Subject must be one line"}
	case len(subject) > 255:
		return "", "", fiber.Map{"error": "Subject is too long (255 characters at most)"}
	case strings.TrimSpace(body) == "":
		return "", "", fiber.Map{"error": "Body is required"}
	case len(body) > maxEmailBody:
		return "", "", fiber.Map{"error": "Body is too long"}
	}
	if bad := models.UnknownEmailVars(k, subject+"\n"+body); len(bad) > 0 {
		return "", "", fiber.Map{
			"error":   "Unknown placeholder: {" + strings.Join(bad, "}, {") + "}",
			"unknown": bad,
		}
	}
	return subject, body, nil
}

// UpdateEmailTemplate saves the owner's wording for one notification.
// Saving the inherited wording unchanged drops the override.
func (h *Handler) UpdateEmailTemplate(c *fiber.Ctx) error {
	tenantID := emailOwner(c)
	k, ok := models.EmailTemplateKindOf(c.Params("kind"))
	if !ok {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Unknown email template"})
	}
	var in emailTemplateInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	subject, body, bad := checkEmailTemplate(k, in)
	if bad != nil {
		return c.Status(http.StatusBadRequest).JSON(bad)
	}
	if is, ib, _ := models.InheritedEmail(h.DB, tenantID, k.Kind); subject == is && body == ib {
		h.DB.Where("tenant_id = ? AND kind = ?", tenantID, k.Kind).Delete(&models.EmailTemplate{})
		return c.JSON(fiber.Map{"data": h.emailView(tenantID, k)})
	}
	row := models.EmailTemplate{TenantID: tenantID, Kind: k.Kind, Subject: subject, Body: body}
	if err := h.DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "kind"}},
		DoUpdates: clause.AssignmentColumns([]string{"subject", "body", "updated_at"}),
	}).Create(&row).Error; err != nil {
		h.logWarn("SETTINGS", "UpdateEmailTemplate: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Could not save the template"})
	}
	return c.JSON(fiber.Map{"data": h.emailView(tenantID, k)})
}

// ResetEmailTemplate drops the owner's wording, so it inherits again.
func (h *Handler) ResetEmailTemplate(c *fiber.Ctx) error {
	tenantID := emailOwner(c)
	k, ok := models.EmailTemplateKindOf(c.Params("kind"))
	if !ok {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Unknown email template"})
	}
	h.DB.Where("tenant_id = ? AND kind = ?", tenantID, k.Kind).Delete(&models.EmailTemplate{})
	return c.JSON(fiber.Map{"data": h.emailView(tenantID, k)})
}

// TestEmailTemplate sends the draft in the request, filled with sample
// values, to the signed-in admin: for a tenant through the server its
// notifications use, for the system through the global server.
func (h *Handler) TestEmailTemplate(c *fiber.Ctx) error {
	owner := emailOwner(c)
	k, ok := models.EmailTemplateKindOf(c.Params("kind"))
	if !ok {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Unknown email template"})
	}
	var in emailTemplateInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	subject, body, bad := checkEmailTemplate(k, in)
	if bad != nil {
		return c.Status(http.StatusBadRequest).JSON(bad)
	}
	claims := middleware.GetClaims(c)
	if claims == nil || claims.Email == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Your account has no email address to send the test to"})
	}
	vars := models.SampleEmailVars(k)
	mailer := h.EmailService
	if owner != models.SystemEmailTenantID {
		var tenant models.Tenant
		if err := h.DB.Select("id", "settings").First(&tenant, owner).Error; err != nil {
			return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Tenant not found"})
		}
		mailer = h.EmailService.ForTenant(tenant.Settings)
		for _, name := range []string{"tenant_name", "domain", "date", "time"} {
			delete(vars, name) // the tenant's real ones
		}
	}
	if !mailer.IsEnabled() {
		msg := "No email server is set up for this tenant (Tenant Settings → Email server)"
		if owner == models.SystemEmailTenantID {
			msg = "No email server is set up (Global Settings → Email server)"
		}
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	subj, text := models.RenderEmailText(h.DB, owner, subject, body, vars)
	if err := mailer.Send(claims.Email, "[Test] "+subj, text, ""); err != nil {
		return c.Status(http.StatusBadGateway).JSON(fiber.Map{"error": "Sending failed: " + err.Error()})
	}
	return c.JSON(fiber.Map{"message": "Test email sent", "recipient": claims.Email})
}
