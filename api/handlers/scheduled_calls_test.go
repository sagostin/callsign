package handlers

import (
	"encoding/json"
	"strings"
	"testing"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// Scheduled calls from the portal get the defaults (confirm, snooze 9,
// two more tries 5 minutes apart); from the API they need the schedules
// scopes and one of the tenant's extensions; both raise events.
func TestScheduledCalls(t *testing.T) {
	db := newTestDB(t, &models.TenantProfile{}, &models.Tenant{}, &models.ModuleState{}, &models.Extension{}, &models.WakeupCall{},
		&models.APIKey{}, &models.APIIdempotency{}, &models.Connector{}, &models.EventSubscription{}, &models.EventOutbox{}, &models.EventDelivery{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	db.Create(&models.Tenant{ID: 2, Name: "U", Domain: "u.test", Enabled: true})
	db.Create(&models.Extension{TenantID: 1, Extension: "101", Enabled: true})
	db.Create(&models.Extension{TenantID: 2, Extension: "201", Enabled: true})
	conn := models.Connector{TenantID: 1, Name: "PMS", URL: "https://pms.example.com", Enabled: true}
	db.Create(&conn)
	db.Create(&models.EventSubscription{TenantID: 1, ConnectorID: conn.ID, Events: []string{"schedule.*"}, Enabled: true})

	h := &Handler{DB: db}
	admin := tenantApp(1)
	admin.Post("/wakeup-calls", h.CreateWakeupCall)
	admin.Put("/wakeup-calls/:id", h.UpdateWakeupCall)
	admin.Post("/wakeup-calls/:id/cancel", h.CancelWakeupCall)
	admin.Post("/keys", h.CreateAPIKey)

	st, raw := doJSON(t, admin, "POST", "/wakeup-calls", `{"extension":"101","time":"06:30"}`)
	var w models.WakeupCall
	json.Unmarshal(raw, &struct{ Data *models.WakeupCall }{&w})
	if st != 201 || !w.Confirm || w.SnoozeMin != 9 || w.Retries != 2 || w.RetryMin != 5 || w.Source != models.SourcePortal ||
		w.Purpose != models.PurposeWakeup || w.NextRunAt == nil {
		t.Fatalf("create: %d %s", st, raw)
	}
	// Turning confirm off and retries to 0 sticks (they're not reset to defaults).
	if st, raw := doJSON(t, admin, "PUT", "/wakeup-calls/"+itoa(w.ID), `{"extension":"101","time":"06:45","confirm":false,"retries":0,"purpose":"reminder"}`); st != 200 ||
		!strings.Contains(string(raw), `"confirm":false`) || !strings.Contains(string(raw), `"retries":0`) || !strings.Contains(string(raw), `"purpose":"reminder"`) {
		t.Errorf("update: %d %s", st, raw)
	}
	for body, want := range map[string]string{
		`{"extension":"101","time":"06:30","retries":9}`:                 "retries",
		`{"extension":"101","time":"06:30","purpose":"alarm"}`:           "purpose",
		`{"extension":"101","time":"06:30","prompt":"../../etc/passwd"}`: "prompt",
	} {
		if st, raw := doJSON(t, admin, "POST", "/wakeup-calls", body); st != 400 || !strings.Contains(string(raw), want) {
			t.Errorf("%s: %d %s", body, st, raw)
		}
	}
	if st, _ := doJSON(t, admin, "POST", "/wakeup-calls/"+itoa(w.ID)+"/cancel", ""); st != 200 {
		t.Errorf("cancel: %d", st)
	}

	// The public API.
	mk := func(scopes string) string {
		st, raw := doJSON(t, admin, "POST", "/keys", `{"name":"PMS","scopes":[`+scopes+`]}`)
		var out struct{ Token string }
		json.Unmarshal(raw, &out)
		if st != 201 {
			t.Fatalf("key: %d %s", st, raw)
		}
		return out.Token
	}
	writeTok, readTok := mk(`"schedules:write"`), mk(`"schedules:read"`)
	v1 := fiber.New()
	v1.Use(middleware.RequireAPIKey(db, middleware.NewRateLimiter(1000, 1000)), middleware.Idempotent(db))
	g := v1.Group("/extensions/:ext/scheduled-calls", h.V1RequireModule(models.ModuleScheduledCalls))
	g.Get("/", middleware.RequireScope("schedules:read", "schedules:write"), h.V1ListScheduledCalls)
	g.Post("/", middleware.RequireScope("schedules:write"), h.V1CreateScheduledCall)
	g.Get("/:id", middleware.RequireScope("schedules:read", "schedules:write"), h.V1GetScheduledCall)
	g.Delete("/:id", middleware.RequireScope("schedules:write"), h.V1CancelScheduledCall)

	body := `{"time":"07:15","recurrence":"daily","external_ref":"res-42","retries":1,"retry_min":10}`
	if st, raw, _ := keyRequest(t, v1, "POST", "/extensions/101/scheduled-calls", readTok, body); st != 403 || problemCode(raw) != "insufficient_scope" {
		t.Errorf("read key creates: %d %s", st, raw)
	}
	if st, raw, _ := keyRequest(t, v1, "POST", "/extensions/201/scheduled-calls", writeTok, body); st != 404 {
		t.Errorf("another tenant's extension: %d %s", st, raw)
	}
	st, raw, _ = keyRequest(t, v1, "POST", "/extensions/101/scheduled-calls", writeTok, body)
	var got v1ScheduledCall
	json.Unmarshal(raw, &got)
	if st != 201 || got.Source != models.SourceAPI || got.ExternalRef != "res-42" || got.Retries != 1 || got.RetryMin != 10 || !got.Confirm || got.ID == "" {
		t.Fatalf("api create: %d %s", st, raw)
	}
	if st, raw, _ := keyRequest(t, v1, "GET", "/extensions/101/scheduled-calls?status=pending", readTok, ""); st != 200 || !strings.Contains(string(raw), got.ID) {
		t.Errorf("list: %d %s", st, raw)
	}
	if st, raw, _ := keyRequest(t, v1, "DELETE", "/extensions/101/scheduled-calls/"+got.ID, writeTok, ""); st != 200 || !strings.Contains(string(raw), `"status":"cancelled"`) {
		t.Errorf("cancel: %d %s", st, raw)
	}
	if st, _, _ := keyRequest(t, v1, "GET", "/extensions/101/scheduled-calls/"+w.UUID.String()+"x", readTok, ""); st != 404 {
		t.Errorf("bad id: %d", st)
	}

	var types []string
	db.Model(&models.EventOutbox{}).Order("id").Pluck("type", &types)
	if strings.Join(types, ",") != "schedule.created,schedule.cancelled,schedule.created,schedule.cancelled" {
		t.Errorf("events: %v", types)
	}

	// Off for the tenant: no new calls from the portal or the API.
	db.Create(&models.ModuleState{Scope: models.ModuleScopeTenant, ScopeID: 1, Module: models.ModuleScheduledCalls, Enabled: false})
	if st, _ := doJSON(t, admin, "POST", "/wakeup-calls", `{"extension":"101","time":"06:30"}`); st != 403 {
		t.Errorf("module off, portal: %d", st)
	}
	if st, _, _ := keyRequest(t, v1, "POST", "/extensions/101/scheduled-calls", writeTok, body); st != 403 {
		t.Errorf("module off, api: %d", st)
	}
}
