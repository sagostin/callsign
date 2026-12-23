package handlers

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// A plain user (or extension login) reaches only its own mailbox through
// the portal routes; someone else's answers "not found", as if it didn't
// exist. Admins reach every mailbox of their tenant.
func TestVoicemailMailboxAccess(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.TenantProfile{}, &models.ModuleState{}, &models.SettingValue{},
		&models.SpeechProfile{}, &models.VoicemailBox{}, &models.VoicemailMessage{}, &models.Extension{}, &models.User{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	db.Create(&models.Tenant{ID: 2, Name: "U", Domain: "u.test", Enabled: true})
	// User 7 has extension 1001 linked; user 8 only has the number on its account.
	db.Create(&models.User{ID: 7, TenantID: ptrUint(1), Username: "u7", Email: "u7@t.test", Role: models.RoleUser})
	db.Create(&models.User{ID: 8, TenantID: ptrUint(1), Username: "u8", Email: "u8@t.test", Extension: "1002", Role: models.RoleUser})
	db.Create(&models.Extension{ID: 11, TenantID: 1, Extension: "1001", UserID: ptrUint(7)})
	db.Create(&models.Extension{ID: 12, TenantID: 1, Extension: "1002"})
	db.Create(&models.Extension{ID: 21, TenantID: 2, Extension: "1001"})
	boxA := models.VoicemailBox{TenantID: 1, Extension: "1001", ExtensionID: 11}
	boxB := models.VoicemailBox{TenantID: 1, Extension: "1002"} // no extension id saved
	db.Create(&boxA)
	db.Create(&boxB)
	wav := filepath.Join(t.TempDir(), "m.wav")
	os.WriteFile(wav, []byte("RIFF....WAVE"), 0o600)
	newMsg := func(box models.VoicemailBox) models.VoicemailMessage {
		m := models.VoicemailMessage{TenantID: 1, BoxID: box.ID, FilePath: wav, Duration: 4, IsNew: true}
		db.Create(&m)
		return m
	}

	h := &Handler{DB: db}
	as := func(claims *middleware.Claims) *fiber.App {
		app := fiber.New()
		app.Use(func(c *fiber.Ctx) error {
			c.Locals("claims", claims)
			c.Locals("role", claims.Role)
			c.Locals("tenant_id", uint(1))
			return c.Next()
		})
		app.Get("/boxes/:ext/messages", h.ListVoicemailMessages)
		app.Get("/messages/:id", h.GetVoicemailMessage)
		app.Get("/messages/:id/stream", h.StreamVoicemailMessage)
		app.Post("/messages/:id/read", h.MarkVoicemailRead)
		app.Delete("/messages/:id", h.DeleteVoicemailMessage)
		return app
	}
	who := map[string]*fiber.App{
		"user 7 (linked to 1001)":  as(&middleware.Claims{UserID: 7, Role: models.RoleUser}),
		"user 8 (number 1002)":     as(&middleware.Claims{UserID: 8, Role: models.RoleUser}),
		"extension login 1002":     as(&middleware.Claims{Role: models.RoleUser, ExtensionID: ptrUint(12)}),
		"other tenant's extension": as(&middleware.Claims{Role: models.RoleUser, ExtensionID: ptrUint(21)}),
		"tenant admin":             as(&middleware.Claims{UserID: 1, Role: models.RoleTenantAdmin}),
	}
	owns := map[string]map[string]bool{
		"user 7 (linked to 1001)":  {"1001": true},
		"user 8 (number 1002)":     {"1002": true},
		"extension login 1002":     {"1002": true},
		"other tenant's extension": {},
		"tenant admin":             {"1001": true, "1002": true},
	}

	for name, app := range who {
		for _, box := range []models.VoicemailBox{boxA, boxB} {
			allowed := owns[name][box.Extension]
			m := newMsg(box)
			id := idText(m.ID)
			check := func(what string, st, want int) {
				t.Helper()
				if st != want {
					t.Errorf("%s, mailbox %s, %s: %d, want %d", name, box.Extension, what, st, want)
				}
			}
			ok := func(code int) int {
				if allowed {
					return code
				}
				return 404
			}
			st, raw := doJSON(t, app, "GET", "/boxes/"+box.Extension+"/messages", "")
			check("list", st, ok(200))
			if !allowed && strings.Contains(string(raw), `"file_path"`) {
				t.Errorf("%s, mailbox %s: list leaked messages", name, box.Extension)
			}
			st, _ = doJSON(t, app, "GET", "/messages/"+id, "")
			check("get", st, ok(200))
			st, _ = doJSON(t, app, "GET", "/messages/"+id+"/stream", "")
			check("stream", st, ok(200))
			st, _ = doJSON(t, app, "POST", "/messages/"+id+"/read", "")
			check("mark read", st, ok(200))
			st, _ = doJSON(t, app, "DELETE", "/messages/"+id, "")
			check("delete", st, ok(200))

			var after models.VoicemailMessage
			gone := db.First(&after, m.ID).Error != nil
			if gone != allowed || (!allowed && !after.IsNew) {
				t.Errorf("%s, mailbox %s: deleted=%v new=%v", name, box.Extension, gone, after.IsNew)
			}
		}
	}
}
