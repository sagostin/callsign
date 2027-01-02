package handlers

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/esl"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

// The operator panel's call controls: transfer, park and listen in. :uuid is
// the leg of the person the action is about (panelParty.UUID).

// callLeg finds the leg :uuid names among the tenant's calls, by the same
// rules as the panel. A leg of another tenant's on the same call isn't
// theirs to control.
func (h *Handler) callLeg(c *fiber.Ctx) (leg, domain string, tenantID uint, status int, err error) {
	tenantID = middleware.GetTenantID(c)
	if tenantID == 0 {
		return "", "", 0, http.StatusBadRequest, errors.New("Select a tenant first")
	}
	leg = c.Params("uuid")
	if !channelUUIDRe.MatchString(leg) {
		return "", "", 0, http.StatusBadRequest, errors.New("Invalid call UUID")
	}
	if h.ESLManager == nil || !h.ESLManager.IsConnected() {
		return "", "", 0, http.StatusServiceUnavailable, errors.New("The phone system isn't connected")
	}
	raw, err := h.ESLManager.API("show channels as json")
	if err != nil {
		return "", "", 0, http.StatusBadGateway, errors.New("The phone system didn't answer")
	}
	domain = h.tenantDomain(tenantID)
	legs, _ := parsePanelLegs(raw)
	dom := h.channelVar(leg, "domain_name")
	if !tenantLeg(legs, leg, domain) || (dom != "" && !strings.EqualFold(dom, domain)) {
		return "", "", 0, http.StatusNotFound, errors.New("That call has ended")
	}
	return leg, domain, tenantID, 0, nil
}

// tenantLeg reports whether leg is on one of domain's calls and isn't
// another domain's phone.
func tenantLeg(legs []panelLeg, leg, domain string) bool {
	for _, group := range tenantCalls(legs, domain) {
		for _, l := range group {
			if l.UUID == leg {
				_, dom, _ := strings.Cut(l.PresenceID, "@")
				return dom == "" || strings.EqualFold(dom, domain)
			}
		}
	}
	return false
}

var writtenNumber = regexp.MustCompile(`^\+?[\d\s().\-]+$`)

// dialled is a number as someone wrote it, "(555) 010-1234", as it's dialled.
func dialled(s string) string {
	if s = strings.TrimSpace(s); writtenNumber.MatchString(s) {
		return strings.Map(func(r rune) rune {
			if r == '+' || (r >= '0' && r <= '9') {
				return r
			}
			return -1
		}, s)
	}
	return s
}

// TransferCall sends someone on a call to an extension, queue or number.
// A blind transfer that goes nowhere loses the call, so to is tried first
// (models.TryRoute). One the routing rules refuse isn't made. One that would
// find nothing, or ask the caller for a code, is made only with anyway.
// POST /api/live/calls/:uuid/transfer {to, anyway}
func (h *Handler) TransferCall(c *fiber.Ctx) error {
	var req struct {
		To     string `json:"to"`
		Anyway bool   `json:"anyway"`
	}
	if c.BodyParser(&req) != nil || strings.TrimSpace(req.To) == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Enter where to send the call"})
	}
	leg, domain, tenantID, status, err := h.callLeg(c)
	if err != nil {
		return c.Status(status).JSON(fiber.Map{"error": err.Error()})
	}
	to := dialled(req.To)
	permsOf := func(number string) models.EffectivePermissions {
		var ext models.Extension
		if h.DB.Where("tenant_id = ? AND extension = ?", tenantID, number).First(&ext).Error != nil {
			return models.EffectivePermissions{TollAllow: models.TollNone} // deleted meanwhile
		}
		return models.EffectivePermissionsOf(h.DB, &ext)
	}
	if dialableRE.MatchString(to) {
		call := models.RouteCall{Number: to}
		if ext := esl.TransferrerOf(h.ESLManager, leg); ext != "" {
			perms := permsOf(ext)
			call.Extension = ext
			call.TollAllow, call.Tags, call.Location = perms.TollAllow, perms.Tags, perms.Location
		}
		trial, err := models.TryRoute(h.DB, tenantID, call)
		if err != nil {
			h.logError("LIVE", "TransferCall: "+err.Error(), h.reqFields(c, nil))
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't load the routing rules"})
		}
		switch {
		case trial.Outcome == models.TrialRefused:
			return c.Status(http.StatusConflict).JSON(fiber.Map{"code": "refused", "error": "Not transferred: a call to " + to + " isn't allowed (" + trial.Reason + ")"})
		case req.Anyway:
		case trial.Outcome == models.TrialNoRoute:
			return c.Status(http.StatusConflict).JSON(fiber.Map{"code": "no_route", "error": "Nothing here answers " + to + ", so the call could be lost."})
		case trial.Outcome == models.TrialCode:
			return c.Status(http.StatusConflict).JSON(fiber.Map{"code": "needs_code", "error": "The person you transfer would be asked for an account code."})
		}
	}
	err = esl.MoveLeg(h.DB, h.ESLManager, tenantID, leg, to, domain, permsOf)
	switch {
	case errors.Is(err, esl.ErrBadTransferDest):
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Enter one extension or number"})
	case errors.Is(err, esl.ErrLegGone):
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	case err != nil:
		h.logWarn("LIVE", "TransferCall: "+err.Error(), h.reqFields(c, map[string]interface{}{"uuid": leg}))
		return c.Status(http.StatusBadGateway).JSON(fiber.Map{"error": "The call couldn't be transferred"})
	}
	h.logInfo("LIVE", "TransferCall: transferred", h.reqFields(c, map[string]interface{}{"uuid": leg, "to": to}))
	return c.JSON(fiber.Map{"message": "Call transferred", "to": to})
}

// ParkCall puts someone on a call in the first free parking slot.
// POST /api/live/calls/:uuid/park
func (h *Handler) ParkCall(c *fiber.Ctx) error {
	leg, domain, tenantID, status, err := h.callLeg(c)
	if err != nil {
		return c.Status(status).JSON(fiber.Map{"error": err.Error()})
	}
	by := ""
	if cl := middleware.GetClaims(c); cl != nil {
		by = cl.Username
	}
	slot, err := esl.ParkLeg(h.DB, h.ESLManager, tenantID, domain, leg, by)
	switch {
	case errors.Is(err, esl.ErrLegGone):
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	case errors.Is(err, esl.ErrNotParkable), errors.Is(err, esl.ErrAlreadyParked):
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": err.Error()})
	case errors.Is(err, models.ErrNoFreeSlot):
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "Every parking slot is taken"})
	case err != nil:
		h.logWarn("LIVE", "ParkCall: "+err.Error(), h.reqFields(c, map[string]interface{}{"uuid": leg}))
		return c.Status(http.StatusBadGateway).JSON(fiber.Map{"error": "The call couldn't be parked"})
	}
	return c.JSON(fiber.Map{"slot": slot.SlotNumber, "pickup_code": h.pickupCode(tenantID, slot)})
}

// ListListeners returns the extensions that may listen in on calls, and
// the signed-in user's own when it's one of them.
// GET /api/live/listeners
func (h *Handler) ListListeners(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	exts, err := models.MonitorExtensions(h.DB, tenantID)
	if err != nil {
		h.logError("LIVE", "ListListeners: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to load extensions"})
	}
	own := ""
	if cl := middleware.GetClaims(c); cl != nil && cl.TenantID != nil && *cl.TenantID == tenantID {
		own = h.callerExtension(c, tenantID)
	}
	mine := ""
	list := []fiber.Map{}
	for _, e := range exts {
		list = append(list, fiber.Map{"extension": e.Extension, "name": e.EffectiveCallerIDName})
		if e.Extension == own {
			mine = own
		}
	}
	return c.JSON(fiber.Map{"extensions": list, "mine": mine})
}

// listenAnswerWait is how long ListenToCall waits for a phone that can't be
// rung to say so.
const listenAnswerWait = 1500 * time.Millisecond

// ListenToCall rings an extension that may monitor calls and, when it
// answers, connects it to the call of the colleague whose leg :uuid is:
// listen, whisper (only the colleague hears it) or barge. Who listened goes
// in the call's journey, as with the feature codes.
// POST /api/live/calls/:uuid/listen {mode, from}
func (h *Handler) ListenToCall(c *fiber.Ctx) error {
	var req struct {
		Mode string `json:"mode"`
		From string `json:"from"`
	}
	if c.BodyParser(&req) != nil || req.From == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Choose the extension to listen on"})
	}
	did := map[string]string{esl.ListenOnly: "listening", esl.ListenWhisper: "whispering", esl.ListenBarge: "barged in"}[req.Mode]
	if did == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "mode must be listen, whisper or barge"})
	}
	leg, domain, tenantID, status, err := h.callLeg(c)
	if err != nil {
		return c.Status(status).JSON(fiber.Map{"error": err.Error()})
	}
	var me models.Extension
	if h.DB.Where("tenant_id = ? AND extension = ? AND enabled = ?", tenantID, req.From, true).First(&me).Error != nil ||
		!models.EffectivePermissionsOf(h.DB, &me).Monitor {
		return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "That extension may not listen to calls. Turn on Monitor calls for it, or in its profile."})
	}
	info := esl.GetLegInfo(h.ESLManager, leg)
	target := info.Extension()
	who := models.ExtensionDisplayName(h.DB, tenantID, target)
	if target == "" || who == "" {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "Only calls of your own extensions can be listened to"})
	}
	if info["Answer-State"] != "answered" {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "The call hasn't been answered yet"})
	}
	if target == me.Extension || esl.GetLegInfo(h.ESLManager, info.Peer()).Extension() == me.Extension {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "Extension " + me.Extension + " is already on this call"})
	}

	id, call := uuid.NewString(), esl.CallID(h.ESLManager, leg)
	cmd := esl.ListenCommand(id, req.Mode, leg, me.Extension, target, "Listen in: "+who, domain)
	monitor := models.ExtensionDisplayName(h.DB, tenantID, me.Extension)
	if cl := middleware.GetClaims(c); cl != nil && cl.Username != "" {
		did += ", from the operator panel by " + cl.Username
	}
	db, m := h.DB, h.ESLManager
	failed := make(chan string, 1)
	go func() {
		out, err := m.DialAPI(cmd, (esl.ListenTimeout+10)*time.Second)
		if err != nil {
			out = err.Error()
		}
		if out = strings.TrimSpace(out); !strings.HasPrefix(out, "+OK") {
			failed <- out
			return
		}
		models.LogCallStep(db, tenantID, id, models.StepMonitor, "Monitoring "+who+"'s call", did)
		models.LogCallStep(db, tenantID, call, models.StepMonitor, "Monitored by "+monitor, did)
	}()
	select {
	case why := <-failed:
		h.logWarn("LIVE", "ListenToCall: "+why, h.reqFields(c, map[string]interface{}{"uuid": leg, "from": me.Extension}))
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "Extension " + me.Extension + " couldn't be rung. Is its phone signed in?"})
	case <-time.After(listenAnswerWait):
	}
	h.logInfo("LIVE", "ListenToCall: ringing", h.reqFields(c, map[string]interface{}{"uuid": leg, "from": me.Extension, "target": target, "mode": req.Mode}))
	return c.Status(http.StatusAccepted).JSON(fiber.Map{"message": "Ringing " + me.Extension, "from": me.Extension})
}
