package handlers

import (
	"encoding/json"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/callrequest"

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
