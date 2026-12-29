package handlers

import (
	"testing"
	"time"

	"callsign/models"
)

// A deleted access list doesn't keep its name.
func TestACLNameAfterDelete(t *testing.T) {
	fs := withFakeFS(t)
	reloads := func() (n int) {
		fs.mu.Lock()
		defer fs.mu.Unlock()
		for _, c := range fs.cmds {
			if c == "reloadacl" {
				n++
			}
		}
		return n
	}
	h := &Handler{DB: newTestDB(t, &models.ACL{}, &models.ACLNode{})}
	app := tenantApp(0)
	app.Post("/acls", h.CreateACL)
	app.Put("/acls/:id", h.UpdateACL)
	app.Delete("/acls/:id", h.DeleteACL)
	app.Post("/acls/:id/nodes", h.CreateACLNode)
	for _, s := range []struct {
		method, path, body string
		want               int
	}{
		{"POST", "/acls", `{"name":"providers","enabled":true}`, 201},
		{"POST", "/acls", `{"name":"providers","enabled":true}`, 409},
		{"DELETE", "/acls/1", "", 200},
		{"POST", "/acls", `{"name":"providers","enabled":true}`, 201},
		{"POST", "/acls", `{"name":"other","enabled":true}`, 201},
		{"PUT", "/acls/3", `{"name":"providers","enabled":true}`, 409},
		{"PUT", "/acls/3", `{"nodes":[{"type":"allow","cidr":"192.0.2.1","enabled":true}],"description":"d"}`, 200},
		{"PUT", "/acls/3", `{"enabled":false}`, 200},
	} {
		if st, raw := doJSON(t, app, s.method, s.path, s.body); st != s.want {
			t.Errorf("%s %s: %d %s, want %d", s.method, s.path, st, raw, s.want)
		}
	}
	// Turning one off leaves the rest of it alone.
	var a models.ACL
	h.DB.Preload("Nodes").First(&a, 3)
	if a.Enabled || a.Name != "other" || a.Default != "deny" || a.Description != "d" || len(a.Nodes) != 1 {
		t.Errorf("after turning it off: %+v", a)
	}

	// The switch reads the list again after a change to one entry.
	before := reloads()
	if st, raw := doJSON(t, app, "POST", "/acls/3/nodes", `{"type":"deny","cidr":"192.0.2.9","enabled":true}`); st != 201 {
		t.Fatalf("entry: %d %s", st, raw)
	}
	for i := 0; i < 100 && reloads() == before; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if reloads() == before {
		t.Error("the switch wasn't told of a new entry")
	}
}
