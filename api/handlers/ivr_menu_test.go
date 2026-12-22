package handlers

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newIVRFixture(t *testing.T) (*gorm.DB, *fiber.App) {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.TenantProfile{}, &models.Tenant{}, &models.Extension{}, &models.VoicemailBox{},
		&models.Queue{}, &models.RingGroup{}, &models.IVRMenu{}, &models.IVRMenuOption{}, &models.Recording{},
		&models.TimeCondition{}, &models.Destination{}, &models.ModuleState{}); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(models.NumberModels()...); err != nil {
		t.Fatal(err)
	}
	for _, v := range []interface{}{
		&models.Tenant{ID: 1, Name: "One", Domain: "one.test"},
		&models.Tenant{ID: 2, Name: "Two", Domain: "two.test"},
		&models.Extension{TenantID: 1, Extension: "1001", Enabled: true},
		&models.Queue{TenantID: 1, Name: "Support", Extension: "8000", Enabled: true},
		&models.Queue{TenantID: 2, Name: "Theirs", Extension: "8001", Enabled: true},
		&models.Recording{TenantID: 1, Name: "Welcome", FilePath: "/x/welcome.wav", Enabled: true},
	} {
		if err := db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	h := &Handler{DB: db}
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		c.Locals("claims", &middleware.Claims{UserID: 1})
		c.Locals("tenant_id", uint(1))
		return c.Next()
	})
	app.Post("/ivr/menus", h.CreateIVRMenu)
	app.Put("/ivr/menus/:id", h.UpdateIVRMenu)
	app.Post("/ivr/menus/:id/test", h.TestIVRMenu)
	return db, app
}

func ivrRequest(t *testing.T, app *fiber.App, method, path string, body interface{}) (int, string) {
	t.Helper()
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(method, path, strings.NewReader(string(b)))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(out)
}

func ivrMenuBody(ext string, nodes []map[string]interface{}, conns []map[string]interface{}) map[string]interface{} {
	if conns == nil {
		conns = []map[string]interface{}{}
	}
	return map[string]interface{}{
		"name": "Main", "extension": ext, "enabled": true, "ringback": "us-ring",
		"flow_data": map[string]interface{}{"nodes": nodes, "connections": conns},
	}
}

func TestIVRMenuSaveValidatesFlow(t *testing.T) {
	_, app := newIVRFixture(t)
	start := map[string]interface{}{"id": "start", "type": "ivr_start", "label": "Start", "config": map[string]interface{}{}}
	menu := func(opts ...map[string]interface{}) map[string]interface{} {
		return map[string]interface{}{"id": "m", "type": "gather", "label": "Main menu", "config": map[string]interface{}{
			"promptType": "audio", "audioFile": "recording:1", "options": opts}}
	}
	next := []map[string]interface{}{{"id": "c1", "sourceId": "start", "targetId": "m", "sourceOutput": "next"}}

	code, body := ivrRequest(t, app, "POST", "/ivr/menus", ivrMenuBody("5000",
		[]map[string]interface{}{start, menu(map[string]interface{}{"digits": "1", "destType": "queue", "destTarget": "8000"})}, next))
	if code != 201 {
		t.Fatalf("valid menu: %d %s", code, body)
	}

	bad := []struct {
		name  string
		nodes []map[string]interface{}
		want  string
	}{
		{"other tenant's queue", []map[string]interface{}{start, menu(map[string]interface{}{"digits": "1", "destType": "queue", "destTarget": "8001"})}, "key 1"},
		{"platform database", []map[string]interface{}{start, {"id": "db", "type": "database", "label": "DB",
			"config": map[string]interface{}{"connection": "default", "query": "SELECT * FROM users"}}}, "only REST"},
		{"metadata url", []map[string]interface{}{start, {"id": "w", "type": "web_request", "label": "API",
			"config": map[string]interface{}{"url": "http://169.254.169.254/"}}}, "private"},
		{"file outside sounds", []map[string]interface{}{start, {"id": "p", "type": "play_audio", "label": "Play",
			"config": map[string]interface{}{"audioFile": "/etc/freeswitch/vars.xml"}}}, "outside the sound directory"},
	}
	for i, c := range bad {
		code, body := ivrRequest(t, app, "POST", "/ivr/menus", ivrMenuBody(fmt.Sprintf("51%02d", i), c.nodes, nil))
		if code != 400 || !strings.Contains(body, c.want) {
			t.Errorf("%s: %d %s, want 400 %q", c.name, code, body, c.want)
		}
	}

	// Update runs the same checks.
	code, body = ivrRequest(t, app, "PUT", "/ivr/menus/1", ivrMenuBody("5000",
		[]map[string]interface{}{start, menu(map[string]interface{}{"digits": "1"}, map[string]interface{}{"digits": "1"})}, next))
	if code != 400 || !strings.Contains(body, "used twice") {
		t.Errorf("update with duplicate key: %d %s", code, body)
	}
}

func TestIVRMenuTestNeedsAnExtension(t *testing.T) {
	db, app := newIVRFixture(t)
	if err := db.Create(&models.IVRMenu{TenantID: 1, Name: "x' &hangup", Extension: "5000", Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	for _, ext := range []string{"", "9999", "2001"} {
		code, body := ivrRequest(t, app, "POST", "/ivr/menus/1/test", map[string]string{"extension": ext})
		if code != 400 || !strings.Contains(body, "extension to ring") {
			t.Errorf("extension %q: %d %s", ext, code, body)
		}
	}
	// A real extension gets past validation; with no ESL connection the
	// call system is reported unavailable.
	if code, body := ivrRequest(t, app, "POST", "/ivr/menus/1/test", map[string]string{"extension": "1001"}); code != 503 {
		t.Errorf("real extension: %d %s", code, body)
	}
}
