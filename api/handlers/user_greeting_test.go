package handlers

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"callsign/config"
	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// People who sign in with their extension have user 0: their greetings are
// theirs alone, and can be put to use.
func TestUserGreetingsBelongToOneExtension(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.User{}, &models.Extension{}, &models.VoicemailBox{}, &models.GreetingScript{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	dir, one := t.TempDir(), uint(1)
	h := &Handler{DB: db, Config: &config.Config{MediaBasePath: dir}}

	made := map[string]models.GreetingScript{}
	apps := map[string]*fiber.App{}
	for i, number := range []string{"1001", "1002", "1003"} {
		ext := models.Extension{TenantID: 1, Extension: number, Enabled: true}
		if err := db.Create(&ext).Error; err != nil {
			t.Fatal(err)
		}
		if i < 2 {
			db.Create(&models.VoicemailBox{TenantID: 1, Extension: number})
		}
		id, zero := ext.ID, uint(0)
		path := filepath.Join(dir, number+".wav")
		os.WriteFile(path, []byte("RIFF"), 0o644)
		g := models.GreetingScript{TenantID: &one, UserID: &zero, ExtensionID: &id, Name: number, ScriptText: "Hi", FilePath: path, Status: models.GreetingStatusReady}
		if err := db.Create(&g).Error; err != nil {
			t.Fatal(err)
		}
		made[number] = g
		app := fiber.New()
		app.Use(func(c *fiber.Ctx) error {
			c.Locals("claims", &middleware.Claims{TenantID: &one, ExtensionID: &id, Role: models.RoleUser})
			return c.Next()
		})
		app.Get("/greetings", h.ListUserGreetings)
		app.Put("/greetings/:id", h.UpdateUserGreeting)
		app.Delete("/greetings/:id", h.DeleteUserGreeting)
		app.Post("/greetings/:id/activate", h.ActivateUserGreeting)
		app.Get("/greetings/:id/stream", h.StreamUserGreeting)
		apps[number] = app
	}
	// Made before greetings had an extension: nobody can say whose it was.
	zero := uint(0)
	db.Create(&models.GreetingScript{TenantID: &one, UserID: &zero, Name: "old", ScriptText: "Hi"})

	type row struct {
		Name   string
		Active bool
	}
	list := func(number string) []row {
		st, raw := doJSON(t, apps[number], "GET", "/greetings", "")
		var out struct{ Data []row }
		if json.Unmarshal(raw, &out); st != 200 {
			t.Fatalf("list: %d %s", st, raw)
		}
		return out.Data
	}
	box := func(number string) (b models.VoicemailBox) {
		db.Where("extension = ?", number).First(&b)
		return b
	}

	if got := list("1001"); len(got) != 1 || got[0].Name != "1001" || got[0].Active {
		t.Fatalf("1001 sees %+v", got)
	}
	theirs := fmt.Sprintf("/greetings/%d", made["1002"].ID)
	for _, r := range [][2]string{{"PUT", ""}, {"DELETE", ""}, {"POST", "/activate"}, {"GET", "/stream"}} {
		if st, raw := doJSON(t, apps["1001"], r[0], theirs+r[1], `{"name":"mine now"}`); st != 404 {
			t.Errorf("%s%s of another extension's greeting: %d %s", r[0], r[1], st, raw)
		}
	}

	mine := fmt.Sprintf("/greetings/%d", made["1001"].ID)
	if st, raw := doJSON(t, apps["1001"], "POST", mine+"/activate", ""); st != 200 {
		t.Fatalf("activate: %d %s", st, raw)
	}
	if b := box("1001"); b.GreetingPath != made["1001"].FilePath || box("1002").GreetingPath != "" || !list("1001")[0].Active {
		t.Errorf("in use: %q", b.GreetingPath)
	}
	if st, _ := doJSON(t, apps["1001"], "DELETE", mine, ""); st != 200 {
		t.Errorf("delete: %d", st)
	}
	if b := box("1001"); b.GreetingPath != "" {
		t.Errorf("the mailbox still plays the deleted %q", b.GreetingPath)
	}
	if st, _ := doJSON(t, apps["1003"], "POST", fmt.Sprintf("/greetings/%d/activate", made["1003"].ID), ""); st != 404 {
		t.Errorf("activate without a mailbox: %d", st)
	}
}
