package handlers

import (
	"encoding/json"
	"fmt"
	"testing"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// An agent's name, dial string and status reach FreeSWITCH, so they come
// from the extension, never from the request.
func TestQueueAgentIdentityIsServerSet(t *testing.T) {
	f := newRGQFixture(t)
	sw := &fakeCallcenter{queues: map[string]bool{}, tiers: map[string]string{}, agents: map[string]string{"1002@one.test": "Available"}}
	h := &Handler{DB: f.db, ESLManager: sw.connect(t)}
	as := func(claims *middleware.Claims) *fiber.App {
		app := fiber.New()
		app.Use(func(c *fiber.Ctx) error {
			c.Locals("claims", claims)
			c.Locals("role", claims.Role)
			c.Locals("tenant_id", uint(1))
			return c.Next()
		})
		app.Post("/queues/:id/agents", h.AddQueueAgent)
		app.Post("/queues/:id/agents/:agentId/pause", h.PauseQueueAgent)
		app.Post("/queues/:id/agents/:agentId/unpause", h.UnpauseQueueAgent)
		return app
	}
	admin := as(&middleware.Claims{UserID: 1, Role: models.RoleTenantAdmin})

	var q models.Queue
	f.do(t, "POST", "/queues", fmt.Sprintf(`{"name":"Support","extension":"600","agents":[{"extension_id":%d}]}`, f.ext["1001"]), 201, &q)
	path := fmt.Sprintf("/queues/%d/agents", q.ID)

	st, raw := doJSON(t, admin, "POST", path, fmt.Sprintf(
		`{"extension_id":%d,"agent_name":"2001@two.test","contact":"sofia/gateway/x/900","status":"Available","tenant_id":2}`, f.ext["1002"]))
	if st != 201 {
		t.Fatalf("add: %d %s", st, raw)
	}
	var out struct{ Data models.QueueAgent }
	json.Unmarshal(raw, &out)
	a := out.Data
	if a.AgentName != "1002@one.test" || a.Contact != "user/1002@one.test" || a.Status != models.AgentStatusLoggedOut || a.TenantID != 1 || a.TierPosition != 2 {
		t.Errorf("request chose the agent's identity: %+v", a)
	}
	var n int64
	f.db.Model(&models.QueueAgent{}).Where("queue_id = ?", q.ID).Count(&n)
	if n != 2 {
		t.Errorf("%d agents, want the first one kept too", n)
	}
	for _, body := range []string{`{}`, `{"agent_name":"1003@one.test","contact":"user/1003@one.test"}`,
		fmt.Sprintf(`{"extension_id":%d}`, f.ext["other:2001"])} {
		if st, raw := doJSON(t, admin, "POST", path, body); st != 400 {
			t.Errorf("%s: %d %s", body, st, raw)
		}
	}

	// Pausing: your own row only.
	id1002 := f.ext["1002"]
	user := as(&middleware.Claims{Role: models.RoleUser, ExtensionID: &id1002})
	var other models.QueueAgent
	f.db.Where("extension_id = ?", f.ext["1001"]).First(&other)
	f.db.Model(&models.QueueAgent{}).Where("queue_id = ?", q.ID).Update("status", models.AgentStatusAvailable)
	for _, verb := range []string{"pause", "unpause"} {
		if st, _ := doJSON(t, user, "POST", fmt.Sprintf("%s/%d/%s", path, other.ID, verb), ""); st != 404 {
			t.Errorf("%s someone else: %d", verb, st)
		}
		if st, _ := doJSON(t, user, "POST", fmt.Sprintf("%s/%d/%s", path, a.ID, verb), ""); st != 200 {
			t.Errorf("%s own: %d", verb, st)
		}
	}

	// Saving the queue repairs a row that was stored with other values.
	f.db.Model(&models.QueueAgent{}).Where("id = ?", a.ID).Updates(map[string]interface{}{"agent_name": "2001@two.test", "contact": "sofia/x"})
	f.do(t, "PUT", fmt.Sprintf("/queues/%d", q.ID), fmt.Sprintf(`{"agents":[{"extension_id":%d}]}`, f.ext["1002"]), 200, nil)
	var fixed models.QueueAgent
	f.db.First(&fixed, a.ID)
	if fixed.AgentName != "1002@one.test" || fixed.Contact != "user/1002@one.test" {
		t.Errorf("not repaired: %+v", fixed)
	}

	for _, name := range []string{"x@two.test y", "a'b", "a\\nb"} {
		f.do(t, "POST", "/queues", fmt.Sprintf(`{"name":"%s","extension":"601"}`, name), 400, nil)
	}
}
