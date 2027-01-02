package handlers

import (
	"strings"
	"testing"

	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// Turning live transcription on does nothing while the plan allows no calls
// at once, so it says so.
func TestLiveModeNeedsThePlan(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.TenantProfile{}, &models.ModuleState{}, &models.SettingValue{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	on := true
	if err := models.SetTenantModule(db, 1, models.ModuleTranscription, &on); err != nil {
		t.Fatal(err)
	}
	h := &Handler{DB: db}
	app := fiber.New()
	app.Put("/s/:module/:key", func(c *fiber.Ctx) error {
		if ok, err := h.writeSetting(c, models.SettingScopeTenant, 1); !ok {
			return err
		}
		return c.SendStatus(204)
	})
	const path = "/s/transcription/live_mode"
	if st, raw := doJSON(t, app, "PUT", path, `{"value":"automatic"}`); st < 400 || !strings.Contains(string(raw), "calls at once") {
		t.Fatalf("no limit: %d %s", st, raw)
	}
	if st, raw := doJSON(t, app, "PUT", path, `{"value":"off"}`); st != 204 {
		t.Fatalf("off: %d %s", st, raw)
	}
	if err := models.SetSettingValue(db, models.SettingScopeSystem, 0, models.ModuleTranscription, models.SetTRLiveMaxStreams, models.SettingSet{Value: []byte("2")}); err != nil {
		t.Fatal(err)
	}
	if st, raw := doJSON(t, app, "PUT", path, `{"value":"automatic"}`); st != 204 {
		t.Fatalf("with a limit: %d %s", st, raw)
	}
	if m := h.liveMode(1); m != models.TranscribeAutomatic {
		t.Fatalf("mode %s", m)
	}
}
