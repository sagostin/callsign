package handlers

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"callsign/models"
	"callsign/services/backup"
	"callsign/services/moving"

	"github.com/gofiber/fiber/v2"
)

func TestATenantMovesAway(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.TenantMove{}, &models.TenantCopy{}, &models.TenantExport{}, &models.Server{}, &models.Gateway{}, &models.Extension{},
		&models.Device{}, &models.ClientRegistration{}, &models.Queue{}, &models.QueueAgent{}, &models.RoutingGrant{}, &models.TenantProfile{})
	t.Cleanup(func() { models.ShareLoad("") })
	models.ShareLoad("a")
	db.Create(&models.Tenant{ID: 1, Name: "One", Domain: "one.test"})
	db.Create(&models.Extension{TenantID: 1, Extension: "1001"})
	fs := withFakeFS(t)
	h := &Handler{DB: db, Backups: &backup.Service{DB: db, Roots: []backup.Root{{Name: "fax", Path: t.TempDir()}, {Name: "recordings", Path: t.TempDir()}}}}
	app := fiber.New()
	app.Put("/tenants/:id", h.UpdateTenant)
	app.Delete("/tenants/:id", h.DeleteTenant)
	app.Get("/tenants/:id/move", h.GetTenantMove)
	app.Post("/tenants/:id/move", h.MoveTenant)
	app.Delete("/tenants/:id/move", h.CancelTenantMove)
	home := func() string {
		var at []string
		db.Model(&models.Tenant{}).Where("id = 1").Pluck("server", &at)
		return at[0]
	}

	// Its server isn't a setting.
	if st, body := doJSON(t, app, "PUT", "/tenants/1", `{"name":"One","domain":"one.test","enabled":true,"server":"b"}`); st != 200 || home() != "a" {
		t.Fatalf("%d %s %s", st, body, home())
	}
	if st, _ := doJSON(t, app, "GET", "/tenants/1/move", ""); st != 200 {
		t.Fatal(st)
	}
	if st, body := doJSON(t, app, "POST", "/tenants/1/move?server=a", `{}`); st != 409 || !strings.Contains(string(body), "Only one server") {
		t.Fatalf("%d %s", st, body)
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	h.Moves = &moving.Mover{DB: db, Me: "a", Reach: func(string, uint) (moving.Old, bool) { return nil, false }}
	h.Moves.Run(ctx)
	for path, want := range map[string]string{"/tenants/1/move?server=c": "Choose the server", "/tenants/1/move": "Choose the server",
		"/tenants/1/move?server=a": "on that server already", "/tenants/9/move?server=a": "not found"} {
		if st, body := doJSON(t, app, "POST", path, `{"when_idle":true}`); st < 400 || !strings.Contains(string(body), want) {
			t.Fatalf("%s: %d %s", path, st, body)
		}
	}

	// While it's on the way it can't be deleted; the move can be called off.
	db.Create(&models.TenantMove{TenantID: 1, From: "a", To: "b", Status: models.MoveCopying})
	if st, body := doJSON(t, app, "DELETE", "/tenants/1", ""); st != 409 || !strings.Contains(string(body), "being moved") {
		t.Fatalf("%d %s", st, body)
	}
	if st, body := doJSON(t, app, "DELETE", "/tenants/1/move", ""); st != 200 || !strings.Contains(string(body), `"cancelled"`) {
		t.Fatalf("%d %s", st, body)
	}
	if st, _ := doJSON(t, app, "DELETE", "/tenants/1/move", ""); st != 409 {
		t.Fatal(st)
	}

	here := h.TenantsHere()
	folders, err := here.Folders(1)
	if err != nil || len(folders) != 2 || folders[0].Under[0] != "1" || folders[1].Under[0] != "one.test" {
		t.Fatal(folders, err)
	}
	if here.Elsewhere(1) {
		t.Fatal("it lives here")
	}
	db.Model(&models.Tenant{}).Where("id = 1").Update("server", "b")
	if !here.Elsewhere(1) {
		t.Fatal("it lives on b")
	}
	fs.mu.Lock()
	fs.cmds = nil
	fs.mu.Unlock()
	if err := here.LetGo(1); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(fs.wait(t, 2), "|")
	if !strings.Contains(got, "hupall NORMAL_CLEARING domain_name one.test") || !strings.Contains(got, "flush_inbound_reg 1001@one.test") {
		t.Fatal(got)
	}
}

func TestATenantsFoldersHoldNobodyElses(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.CallRecording{})
	root := t.TempDir()
	s := &backup.Service{DB: db, Roots: []backup.Root{{Name: "recordings", Path: root}, {Name: "shared-audio", Path: t.TempDir()}}}
	db.Create(&models.Tenant{ID: 1, Domain: "new.test"})
	db.Create(&models.Tenant{ID: 2, Domain: "two.test"})
	for i, p := range []string{"old.test/a.wav", "two.test/b.wav", "new.test/c.wav"} {
		if err := db.Exec("INSERT INTO call_recordings (id, uuid, tenant_id, file_path) VALUES (?, ?, 1, ?)", i+1, p, filepath.Join(root, p)).Error; err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.TenantFolders(models.Tenant{ID: 1, Domain: "new.test"})
	if err != nil || len(got) != 1 || strings.Join(got[0].Under, " ") != "new.test old.test/a.wav" {
		t.Fatal(got, err)
	}
	for _, bad := range []models.Tenant{{ID: 1, Domain: "../x"}, {ID: 1}, {Domain: "new.test"}} {
		if _, err := s.TenantFolders(bad); err == nil {
			t.Fatalf("%q", bad.Domain)
		}
	}
}
