package handlers

import (
	"net/http"
	"strings"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// SetupTenant creates a tenant from the new-tenant wizard's spec
// (models/tenant_setup.go). With ?dry_run=true it only checks the spec and
// returns what would be created, for the wizard's review step. Problems come
// back as 422 with one error per field.
func (h *Handler) SetupTenant(c *fiber.Ctx) error {
	var spec models.TenantSetupSpec
	if err := c.BodyParser(&spec); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	plan, errs := models.PlanTenantSetup(h.DB, spec)
	if len(errs) > 0 {
		return c.Status(http.StatusUnprocessableEntity).JSON(fiber.Map{
			"error": errs[0].Message, "code": "setup_invalid", "errors": errs, "plan": plan,
		})
	}
	if c.QueryBool("dry_run") {
		return c.JSON(fiber.Map{"data": fiber.Map{"plan": plan}})
	}
	res, err := models.ApplyTenantSetup(h.DB, plan)
	if err != nil {
		h.logError("TENANT", "SetupTenant: failed", h.reqFields(c, map[string]interface{}{"error": err.Error(), "domain": plan.Domain}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't create the tenant: " + err.Error()})
	}
	h.syncNumbers(c)
	h.reloadXML()
	h.refreshDomainAliases()
	h.logInfo("TENANT", "SetupTenant: tenant created", h.reqFields(c, map[string]interface{}{
		"tenant_id": res.Tenant.ID, "domain": res.Tenant.Domain, "extensions": res.Extensions, "numbers": res.Numbers,
	}))
	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": fiber.Map{"plan": plan, "result": res}})
}

// GetSetupChecklist returns the current tenant's setup checklist.
func (h *Handler) GetSetupChecklist(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	var tenant models.Tenant
	if err := h.DB.Select("id", "domain", "settings").First(&tenant, tenantID).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Tenant not found"})
	}
	in := models.ChecklistInputs{
		Registrations: -1,
		EmailReady:    h.EmailService.ForTenant(tenant.Settings) != nil,
	}
	if h.ESLManager != nil && h.ESLManager.IsConnected() {
		if raw, err := h.ESLManager.API("sofia status profile internal reg"); err == nil {
			in.Registrations = countDomainRegistrations(raw, tenant.Domain)
		}
	}
	items, err := models.TenantChecklist(h.DB, tenantID, in)
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"data": items})
}

// countDomainRegistrations counts the "User: x@domain" lines of
// `sofia status profile internal reg` for one domain.
func countDomainRegistrations(raw, domain string) int {
	n := 0
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "User:") && strings.HasSuffix(line, "@"+domain) {
			n++
		}
	}
	return n
}
