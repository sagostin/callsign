package handlers

import (
	"encoding/json"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/callrequest"
	"callsign/services/esl"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

// The public API's call requests: POST /api/v1/calls, GET /api/v1/calls/{id}.

type v1CallBody struct {
	From     callrequest.Endpoint  `json:"from"`
	To       *callrequest.Endpoint `json:"to"`
	CallerID struct {
		Name string `json:"name"`
	} `json:"caller_id"`
	AutoAnswer bool `json:"auto_answer"`
	TimeoutS   int  `json:"timeout_s"`
	OnAnswer   *struct {
		Play string `json:"play"`
		Say  string `json:"say"`
	} `json:"on_answer"`
}

// keyOriginateLimits is the request's key's call limits.
func keyOriginateLimits(c *fiber.Ctx) callrequest.Limits {
	var cons models.APIKeyConstraints
	if k := middleware.GetAPIKey(c); k != nil && len(k.Constraints) > 0 && json.Unmarshal(k.Constraints, &cons) != nil {
		return callrequest.Limits{MaxConcurrent: 1} // unreadable limits: the least
	}
	l := cons.OriginateLimitsOf()
	return callrequest.Limits{AllowExternal: l.AllowExternal, MaxConcurrent: l.MaxConcurrent, ExtensionTags: keyExtensionTags(c)}
}

func (h *Handler) callDialer() callrequest.Dialer {
	if h.ESLManager == nil {
		return nil
	}
	return h.ESLManager
}

// V1PlaceCall rings "from", then connects it to "to" or plays it a
// message. 202: the call is ringing; poll GET /v1/calls/{id}.
func (h *Handler) V1PlaceCall(c *fiber.Ctx) error {
	var b v1CallBody
	if err := c.BodyParser(&b); err != nil {
		return middleware.Problem(c, 400, "invalid_body", "The body isn't valid JSON")
	}
	r := callrequest.Request{TenantID: middleware.GetTenantID(c), Source: models.CallSourceAPI, From: b.From, To: b.To,
		CallerIDName: b.CallerID.Name, AutoAnswer: b.AutoAnswer, TimeoutS: b.TimeoutS}
	if k := middleware.GetAPIKey(c); k != nil {
		r.APIKeyID = k.ID
	}
	if b.OnAnswer != nil {
		r.Play, r.Say = b.OnAnswer.Play, b.OnAnswer.Say
	}
	cr, err := callrequest.Place(h.DB, h.callDialer(), r, keyOriginateLimits(c))
	if err != nil {
		if e, ok := err.(*callrequest.Error); ok {
			return middleware.Problem(c, e.Status, e.Code, e.Msg)
		}
		return middleware.Problem(c, 500, "internal", err.Error())
	}
	return c.Status(202).JSON(cr)
}

// V1GetCall is a call request and how it went. A key sees only its own.
func (h *Handler) V1GetCall(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return middleware.Problem(c, 404, "not_found", "No such call")
	}
	q := h.DB.Where("tenant_id = ? AND uuid = ?", middleware.GetTenantID(c), id)
	if k := middleware.GetAPIKey(c); k != nil {
		q = q.Where("api_key_id = ?", k.ID)
	}
	var cr models.CallRequest
	if q.First(&cr).Error != nil {
		return middleware.Problem(c, 404, "not_found", "No such call")
	}
	return c.JSON(cr)
}

// v1LiveCall checks that the request's key may act on the live call id (the
// call_id of call events): it must be the tenant's, and with a key limited by
// extension tags, one of its two sides an extension the key may act on.
func (h *Handler) v1LiveCall(c *fiber.Ctx) (leg, domain string, err error) {
	leg = c.Params("id")
	tenantID := middleware.GetTenantID(c)
	domain = h.tenantDomain(tenantID)
	if h.ESLManager == nil || !h.ESLManager.IsConnected() {
		return "", "", problem(c, 503, "phone_system_unavailable", "The phone system isn't reachable right now")
	}
	if h.checkChannel(liveScope{tenantID: tenantID, domain: domain}, leg) != nil {
		return "", "", problem(c, 404, "not_found", "No such call is going on")
	}
	if keyExtensionTags(c) == nil {
		return leg, domain, nil
	}
	info := esl.GetLegInfo(h.ESLManager, leg)
	for _, i := range []esl.LegInfo{info, esl.GetLegInfo(h.ESLManager, info.Peer())} {
		var ext models.Extension
		if n := i.Extension(); n != "" && h.DB.Where("tenant_id = ? AND extension = ?", tenantID, n).First(&ext).Error == nil && keyAllowsExtension(c, &ext) {
			return leg, domain, nil
		}
	}
	return "", "", problem(c, 403, "out_of_scope", "This key may not act on this call's extensions")
}

// V1StartRecording: POST /v1/calls/:id/record.
func (h *Handler) V1StartRecording(c *fiber.Ctx) error {
	leg, domain, err := h.v1LiveCall(c)
	if err != nil {
		return done(err)
	}
	rec, _, err := h.startRecording(middleware.GetTenantID(c), domain, leg)
	if err != nil {
		status, code := recordingFailed(err)
		if code == "recording_failed" {
			return middleware.Problem(c, status, code, "The recording couldn't be started")
		}
		return middleware.Problem(c, status, code, err.Error())
	}
	return c.JSON(fiber.Map{"call_id": leg, "recording": true, "recording_id": rec.UUID})
}

// V1StopRecording: DELETE /v1/calls/:id/record. A recording belongs to one
// side of the call, for the API the side that placed it: this stops what the
// API or that side started, not an automatic recording or the called side's.
func (h *Handler) V1StopRecording(c *fiber.Ctx) error {
	leg, _, err := h.v1LiveCall(c)
	if err != nil {
		return done(err)
	}
	tenantID := middleware.GetTenantID(c)
	n, err := esl.StopRecording(h.DB, h.ESLManager, tenantID, leg)
	if err != nil {
		return middleware.Problem(c, 502, "recording_failed", "The recording couldn't be stopped")
	}
	if n == 0 {
		return middleware.Problem(c, 409, "not_recording", "There's no recording to stop: automatic recordings, and ones the called person started, carry on")
	}
	esl.AnnounceRecording(h.DB, h.ESLManager, tenantID, leg, false)
	return c.JSON(fiber.Map{"call_id": leg, "recording": false})
}
