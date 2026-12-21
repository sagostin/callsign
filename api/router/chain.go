package router

import "github.com/gofiber/fiber/v2"

// group is a route group whose middleware runs only for the routes registered
// through it.
//
// Fiber's own Group("").Use(mw) mounts mw on the parent prefix (here /api), so
// it also runs for every later route under that prefix, including groups that
// were meant to be public or to have different rules. That is how the
// tenant-admin check used to block the user portal, and how JWT auth used to
// reject the Telnyx webhooks. Here, middleware is attached to each route's own
// handler chain instead.
type group struct {
	r  fiber.Router
	mw []fiber.Handler
}

func newGroup(r fiber.Router, mw ...fiber.Handler) *group {
	return &group{r: r, mw: append([]fiber.Handler(nil), mw...)}
}

// Use adds middleware to the routes registered through this group from now
// on, and to groups created from it afterwards.
func (g *group) Use(mw ...fiber.Handler) {
	g.mw = append(append([]fiber.Handler(nil), g.mw...), mw...)
}

// Group returns a sub-group under prefix that inherits this group's middleware.
func (g *group) Group(prefix string, mw ...fiber.Handler) *group {
	chain := append(append([]fiber.Handler(nil), g.mw...), mw...)
	return &group{r: g.r.Group(prefix), mw: chain}
}

func (g *group) with(h []fiber.Handler) []fiber.Handler {
	return append(append([]fiber.Handler(nil), g.mw...), h...)
}

func (g *group) Get(path string, h ...fiber.Handler)    { g.r.Get(path, g.with(h)...) }
func (g *group) Post(path string, h ...fiber.Handler)   { g.r.Post(path, g.with(h)...) }
func (g *group) Put(path string, h ...fiber.Handler)    { g.r.Put(path, g.with(h)...) }
func (g *group) Patch(path string, h ...fiber.Handler)  { g.r.Patch(path, g.with(h)...) }
func (g *group) Delete(path string, h ...fiber.Handler) { g.r.Delete(path, g.with(h)...) }
