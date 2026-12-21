package handlers

import (
	"fmt"
	"regexp"
	"strings"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// Tenant-written dialplans run inside FreeSWITCH, so what a tenant admin can
// put in them is limited. System admins are trusted and not checked here.
//
// Without these checks a tenant admin could:
//   - save raw XML or a "system"/"lua" action and run commands on the
//     FreeSWITCH host;
//   - put a dialplan in the "global" or "${domain_name}" context, which is
//     loaded into every tenant's calls;
//   - transfer or bridge calls into another tenant's context.

// tenantDialplanApps are the applications a tenant dialplan may run.
var tenantDialplanApps = map[string]bool{
	"answer": true, "pre_answer": true, "ring_ready": true, "hangup": true,
	"transfer": true, "bridge": true, "set": true, "export": true, "unset": true,
	"playback": true, "endless_playback": true, "sleep": true, "say": true,
	"phrase": true, "gentones": true, "voicemail": true, "conference": true,
	"callcenter": true, "fifo": true, "ivr": true, "park": true,
	"valet_park": true, "record_session": true, "log": true, "respond": true,
	"redirect": true, "deflect": true, "limit": true, "privacy": true,
}

// apiExpansion matches ${api(args)}, which runs an API command (including
// "system") when the variable is expanded.
var apiExpansion = regexp.MustCompile(`\$\{[^}]*\(`)

// hookMarkers are channel variables that run applications or API commands
// later in the call (e.g. set execute_on_answer=system ...).
var hookMarkers = []string{
	"execute_on", "api_on", "api_hangup_hook", "api_after_bridge",
	"exec_after_bridge", "bridge_pre_execute", "_hook", "api_reporting_hook",
}

func isSystemAdmin(c *fiber.Ctx) bool {
	return middleware.GetRole(c) == models.RoleSystemAdmin
}

// tenantDomain returns the domain of the tenant, which is also the dialplan
// context its calls run in.
func (h *Handler) tenantDomain(tenantID uint) string {
	var t models.Tenant
	if err := h.DB.Select("domain").First(&t, tenantID).Error; err != nil {
		return ""
	}
	return t.Domain
}

// checkDialplanAction validates one application and its data for a tenant.
func checkDialplanAction(app, data, domain string) error {
	app = strings.TrimSpace(strings.ToLower(app))
	if app == "" {
		return nil
	}
	if !tenantDialplanApps[app] {
		return fmt.Errorf("application %q is not allowed in tenant dialplans", app)
	}
	lower := strings.ToLower(data)
	if apiExpansion.MatchString(data) || strings.Contains(data, "`") {
		return fmt.Errorf("%s: API expansion is not allowed in tenant dialplans", app)
	}
	for _, m := range hookMarkers {
		if strings.Contains(lower, m) {
			return fmt.Errorf("%s: %q variables are not allowed in tenant dialplans", app, m)
		}
	}
	// transfer <dest> XML <context>: the context must be the tenant's own.
	if app == "transfer" {
		f := strings.Fields(data)
		if len(f) >= 3 && strings.EqualFold(f[1], "xml") && !ownContext(f[2], domain) {
			return fmt.Errorf("transfer: context %q is not this tenant's", f[2])
		}
	}
	// loopback/<dest>/<context> in bridge or transfer data.
	if i := strings.Index(lower, "loopback/"); i >= 0 {
		parts := strings.Split(data[i+len("loopback/"):], "/")
		if len(parts) >= 2 {
			ctx := strings.FieldsFunc(parts[1], func(r rune) bool { return r == ',' || r == '|' || r == ' ' })
			if len(ctx) > 0 && !ownContext(ctx[0], domain) {
				return fmt.Errorf("loopback: context %q is not this tenant's", ctx[0])
			}
		}
	}
	return nil
}

func ownContext(ctx, domain string) bool {
	return ctx == domain || ctx == "${domain_name}"
}

// guardTenantDialplan checks a dialplan a tenant is saving. origXML is the
// stored dialplan_xml (empty when creating): tenants can keep it but not
// change it. allowedContexts lists the contexts this kind of dialplan may be
// saved in; the first is the default.
func (h *Handler) guardTenantDialplan(c *fiber.Ctx, dp *models.Dialplan, details []models.DialplanDetail, tenantID uint, origXML string, allowedContexts ...string) error {
	if isSystemAdmin(c) {
		return nil
	}
	if dp.DialplanXML != origXML {
		return fmt.Errorf("raw dialplan XML can only be set by a system admin")
	}
	if dp.DialplanContext == "" {
		dp.DialplanContext = allowedContexts[0]
	}
	ok := false
	for _, ctx := range allowedContexts {
		if dp.DialplanContext == ctx {
			ok = true
		}
	}
	if !ok {
		return fmt.Errorf("context %q is not allowed; use one of %s", dp.DialplanContext, strings.Join(allowedContexts, ", "))
	}
	domain := h.tenantDomain(tenantID)
	for _, d := range details {
		if err := checkDialplanAction(d.ActionApplication, d.ActionData, domain); err != nil {
			return err
		}
	}
	return nil
}

// guardDestinationAction checks the "app data" action of a tenant's number.
func (h *Handler) guardDestinationAction(c *fiber.Ctx, action string, tenantID uint) error {
	if isSystemAdmin(c) || strings.TrimSpace(action) == "" {
		return nil
	}
	app, data, _ := strings.Cut(strings.TrimSpace(action), " ")
	return checkDialplanAction(app, data, h.tenantDomain(tenantID))
}

// guardNumberOwnership stops a tenant claiming a number another tenant
// already has: inbound calls to it would reach whichever row matched first.
func (h *Handler) guardNumberOwnership(c *fiber.Ctx, number string, tenantID, selfID uint) error {
	if isSystemAdmin(c) || number == "" {
		return nil
	}
	var n int64
	h.DB.Model(&models.Destination{}).
		Where("destination_number = ? AND tenant_id <> ? AND id <> ?", number, tenantID, selfID).
		Count(&n)
	if n > 0 {
		return fmt.Errorf("number %s belongs to another tenant", number)
	}
	return nil
}

// bodyDetails reads "details" from the request body. bindRecord keeps the
// loaded associations, so handlers that replace details read them here.
func bodyDetails(c *fiber.Ctx) ([]models.DialplanDetail, error) {
	var body struct {
		Details []models.DialplanDetail `json:"details"`
	}
	if err := c.BodyParser(&body); err != nil {
		return nil, err
	}
	for i := range body.Details {
		body.Details[i].ID = 0
	}
	return body.Details, nil
}

// Custom dialplan feature codes run the same allowlist as tenant dialplans.
func init() { models.CustomDialplanValidator = checkDialplanAction }
