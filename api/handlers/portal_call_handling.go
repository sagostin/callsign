package handlers

import (
	"encoding/json"
	"net/http"

	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// ownExtension is the Local holding the portal user's extension.
const ownExtension = "own_extension"

// PortalCallHandling runs a call handling handler for the signed-in user's
// own extension, whatever the path says.
func (h *Handler) PortalCallHandling(next fiber.Handler) fiber.Handler {
	return func(c *fiber.Ctx) error {
		ext, ok := h.resolveExtension(c)
		if !ok {
			return nil
		}
		c.Locals(ownExtension, ext)
		return next(c)
	}
}

// PortalCallEdit is PortalCallHandling for a handler that changes something:
// the user's profile must leave their call handling to them.
func (h *Handler) PortalCallEdit(next fiber.Handler) fiber.Handler {
	return h.PortalCallHandling(func(c *fiber.Ctx) error {
		if l := models.CallLocksOf(h.DB, h.callHandlingExtension(c)); !l.UsersEdit {
			return callLocked(c, l.Refuses(models.RuleAnyCall))
		}
		return next(c)
	})
}

// callLocked refuses a change to call handling that a profile decides.
func callLocked(c *fiber.Ctx, why string) error {
	return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": why, "code": "setting_locked"})
}

// portalCallSettings are the fields of their extension a user may set as
// part of their call handling. Anything else sent is ignored.
var portalCallSettings = []string{
	"do_not_disturb", "call_timeout", "forward_all_enabled", "forward_all_destination",
	"forward_busy", "forward_no_answer", "forward_not_registered",
	"no_answer_action", "no_answer_forward_to", "follow_me_enabled", "follow_me_destinations",
}

// UpdatePortalCallHandling saves a user's own ring time, forwarding, follow
// me and do not disturb, with the checks an admin's save has.
func (h *Handler) UpdatePortalCallHandling(c *fiber.Ctx) error {
	var body map[string]json.RawMessage
	if json.Unmarshal(c.Body(), &body) != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Those settings can't be read"})
	}
	keep := map[string]json.RawMessage{}
	for _, k := range portalCallSettings {
		if v, ok := body[k]; ok {
			keep[k] = v
		}
	}
	if len(keep) == 0 {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Nothing to save"})
	}
	clean, err := json.Marshal(keep)
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Those settings can't be read"})
	}
	c.Request().SetBody(clean)
	c.Request().Header.SetContentType(fiber.MIMEApplicationJSON)
	if err := h.UpdateExtension(c); err != nil || c.Response().StatusCode() != http.StatusOK {
		return err
	}
	// The admin's answer is the whole extension; a user gets their list.
	c.Locals(ownExtension, nil)
	ext, ok := h.resolveExtension(c)
	if !ok {
		return nil
	}
	c.Locals(ownExtension, ext)
	return h.GetCallHandling(c)
}

// GetPortalDestinations lists where a user's rules can send a call: what
// they could dial themselves. People left out of the directory are left out
// here too.
func (h *Handler) GetPortalDestinations(c *fiber.Ctx) error {
	ext := h.callHandlingExtension(c)
	var hidden []string
	h.DB.Model(&models.Extension{}).Where("tenant_id = ? AND directory_visible = ? AND id <> ?", ext.TenantID, false, ext.ID).Pluck("extension", &hidden)
	skip := map[string]bool{}
	for _, n := range hidden {
		skip[n] = true
	}
	out := []models.DestinationChoice{}
	for _, t := range models.DestinationChoices(h.DB, ext.TenantID) {
		if t.Target == models.DestTargetFaxBox {
			continue
		}
		people := t.Type == models.DestExtension || t.Type == models.DestVoicemail
		options := []models.DestinationOption{}
		for _, o := range t.Options {
			if people && skip[o.Value] {
				continue
			}
			options = append(options, models.DestinationOption{Value: o.Value, ID: o.ID, Label: o.Label})
		}
		t.Options = options
		out = append(out, t)
	}
	return c.JSON(fiber.Map{"data": out})
}
