package handlers

import (
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

func TestAdminSavesRooms(t *testing.T) {
	f := newRGQFixture(t)
	if err := f.db.AutoMigrate(&models.ConferenceSession{}, &models.ConferenceParticipant{}); err != nil {
		t.Fatal(err)
	}
	h, ch := &Handler{DB: f.db}, NewConferenceHandler(f.db, nil)
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		c.Locals("claims", &middleware.Claims{UserID: 1, Role: models.RoleTenantAdmin})
		c.Locals("role", models.RoleTenantAdmin)
		c.Locals("tenant_id", uint(1))
		return c.Next()
	})
	app.Post("/conferences", h.CreateConference)
	app.Put("/conferences/:id", h.UpdateConference)
	app.Get("/conferences/:id/sessions", ch.GetConferenceSessions)
	do := func(method, path, body string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		out, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != want {
			t.Fatalf("%s %s %s: %d %s, want %d", method, path, body, resp.StatusCode, out, want)
		}
		return string(out)
	}
	// Nothing but the settings is taken from the body, and false stays false.
	do("POST", "/conferences", `{"id":77,"tenant_id":2,"owner_extension_id":5,"name":"All hands","extension":"3000","pin":"1111","moderator_pin":"9999",
		"wait_for_moderator":true,"record_conference":true,"join_tones":true,"enabled":false,"announce_count":false}`, 201)
	var conf models.Conference
	f.db.First(&conf)
	if conf.ID == 77 || conf.TenantID != 1 || conf.OwnerExtensionID != nil || conf.Enabled || conf.AnnounceCount ||
		!conf.WaitForModerator || !conf.RecordConference || !conf.JoinTones || conf.ModeratorPIN != "9999" {
		t.Fatalf("saved %+v", conf)
	}
	path := fmt.Sprintf("/conferences/%d", conf.ID)
	do("PUT", path, `{"enabled":true,"name":"Weekly"}`, 200)
	f.db.First(&conf, conf.ID)
	if !conf.Enabled || conf.Name != "Weekly" || conf.PIN != "1111" || !conf.WaitForModerator {
		t.Fatalf("a partial update saved %+v", conf)
	}
	for _, bad := range []string{`{"moderator_pin":""}`, `{"pin":"9999"}`, `{"pin":"12ab"}`, `{"name":" "}`, `{"extension":"x"}`} {
		do("PUT", path, bad, 400)
	}

	f.db.Create(&models.ConferenceSession{TenantID: 1, ConferenceID: conf.ID, TotalJoins: 3, MaxMembers: 2, RecordingPath: "/secret"})
	f.db.Create(&models.ConferenceSession{TenantID: 1, ConferenceID: conf.ID + 1, TotalJoins: 1})
	f.db.Create(&models.ConferenceSession{TenantID: 1, ConferenceID: conf.ID}) // from before people were stored
	f.db.Create(&models.ConferenceSession{TenantID: 2, ConferenceID: conf.ID, TotalJoins: 1})
	one, all := do("GET", path+"/sessions", "", 200), do("GET", "/conferences/all/sessions", "", 200)
	if strings.Count(one, `"title"`) != 1 || !strings.Contains(one, `"title":"Weekly"`) || strings.Contains(one, "secret") {
		t.Errorf("room history = %s", one)
	}
	if strings.Count(all, `"title"`) != 2 {
		t.Errorf("history of every room = %s", all)
	}
	do("GET", "/conferences/x/sessions", "", 404)
}

// "one.test-" also starts the names of a tenant called one.test-west.example.
func TestLiveRoomsAreTheTenantsOwn(t *testing.T) {
	f := newRGQFixture(t)
	f.db.Create(&models.Conference{TenantID: 1, Name: "Mine", Extension: "3000"})
	ch := NewConferenceHandler(f.db, nil)
	app := fiber.New()
	app.Get("/", func(c *fiber.Ctx) error {
		c.Locals("tenant_id", uint(1))
		c.Locals("role", models.RoleTenantAdmin)
		rooms := ch.liveRooms(c)
		for name, want := range map[string]bool{"one.test-3000": true, "one.test-3000@default": true, "one.test-3001": false,
			"one.test-west.example-3000": false, "two.test-3000": false, "page-1": false} {
			if _, ok := rooms.find(name); ok != want {
				t.Errorf("%s: %v, want %v", name, ok, want)
			}
		}
		return nil
	})
	if _, err := app.Test(httptest.NewRequest("GET", "/", nil), -1); err != nil {
		t.Fatal(err)
	}
}
