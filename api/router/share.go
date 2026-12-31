package router

import (
	"callsign/middleware"
	"callsign/models"
	"callsign/services/passon"

	"github.com/gofiber/fiber/v2"
)

// Which server a request is for, when several share the load. On a server that
// works alone each of these does nothing.

// Share makes this one of several servers: requests for the others go through
// pass, and changed tells them of changes. Call it before Init.
func (r *Router) Share(pass *passon.Sender, changed func()) {
	pass.Problem = middleware.Problem
	r.Handler.Pass, r.WebhookHandler.Pass, r.Changed = pass, pass, changed
}

func next(c *fiber.Ctx, sent bool, err error) error {
	if sent {
		return err
	}
	return c.Next()
}

// home is the server the request's tenant lives on.
func (r *Router) home(c *fiber.Ctx) error {
	sent, err := r.Handler.Pass.Home(c, middleware.GetTenantID(c))
	return next(c, sent, err)
}

// chosen is the server a system admin asked for (?server=name).
func (r *Router) chosen(c *fiber.Ctx) error {
	sent, err := r.Handler.Pass.To(c, c.Query("server"))
	return next(c, sent, err)
}

// leader is the server that keeps the files every server has.
func (r *Router) leader(c *fiber.Ctx) error {
	sent, err := r.Handler.Pass.Leader(c)
	return next(c, sent, err)
}

// has is the server the row in :id is on.
func (r *Router) has(model any) fiber.Handler {
	return func(c *fiber.Ctx) error {
		id, err := c.ParamsInt("id")
		if err != nil {
			return c.Next() // the handler says what's wrong
		}
		sent, err := r.Handler.Pass.Row(c, model, id)
		return next(c, sent, err)
	}
}

// roomiest is where a new tenant goes when no server was chosen: the one with
// the fewest extensions.
func (r *Router) roomiest(c *fiber.Ctx) error {
	if r.Handler.Pass == nil || c.Query("server") != "" || passon.Received(c) {
		return c.Next()
	}
	sent, err := r.Handler.Pass.To(c, r.Handler.Pass.Servers.Roomiest())
	return next(c, sent, err)
}

// signsIn is the server that signs in to the trunk in :id.
func (r *Router) signsIn(c *fiber.Ctx) error {
	if r.Handler.Pass == nil {
		return c.Next()
	}
	var g models.Gateway
	id, _ := c.ParamsInt("id")
	if r.DB.Limit(1).Find(&g, id).RowsAffected == 0 {
		return c.Next()
	}
	if g.ByTenant && g.TenantID != nil {
		sent, err := r.Handler.Pass.Home(c, *g.TenantID)
		return next(c, sent, err)
	}
	if !g.Register {
		return c.Next()
	}
	sent, err := r.Handler.Pass.To(c, g.Server)
	return next(c, sent, err)
}

// phone is the server the phone in :device is on.
func (r *Router) phone(c *fiber.Ctx) error {
	if r.Handler.Pass == nil {
		return c.Next()
	}
	var tenant []uint
	id, _ := c.ParamsInt("device")
	r.DB.Model(&models.Device{}).Where("id = ?", id).Pluck("tenant_id", &tenant)
	if len(tenant) == 0 {
		return c.Next()
	}
	sent, err := r.Handler.Pass.Home(c, tenant[0])
	return next(c, sent, err)
}
