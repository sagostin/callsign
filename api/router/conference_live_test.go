package router

import (
	"net/http/httptest"
	"testing"

	"callsign/config"
	"callsign/handlers"
	"callsign/models"
	"callsign/services/esl/modules/conference"
)

// "/conferences/live" was taken by "/conferences/:id", which answered that
// there is no conference "live". Without a switch the list can't be read,
// but the request must get as far as trying. "/queues/wallboard" has the same
// neighbour, and is for administrators.
func TestLiveListsReachTheirHandlers(t *testing.T) {
	db := seedPortal(t)
	if err := db.AutoMigrate(&models.SettingValue{}, &models.QueueSkill{}, &models.QueueSkillAgent{}, &models.QueueCallback{}, &models.QueueVisit{}, &models.CallRecord{}); err != nil {
		t.Fatal(err)
	}
	if conn, err := db.DB(); err == nil {
		conn.SetMaxOpenConns(1)
	}
	r := NewRouter(db, &config.Config{JWTSecret: "test-secret-test-secret-test-secret", JWTExpiration: 1})
	r.MsgManager.Stop()
	r.ConferenceHandler = handlers.NewConferenceHandler(db, conference.New(db))
	r.Init()
	if err := db.Create(&models.ModuleState{Scope: models.ModuleScopeTenant, ScopeID: 1, Module: models.ModuleCallCenter, Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		role         models.UserRole
		method, path string
		code         int
	}{
		{models.RoleTenantAdmin, "GET", "/api/conferences/live", 500},
		{models.RoleUser, "GET", "/api/conferences/live", 500},
		{models.RoleTenantAdmin, "GET", "/api/queues/wallboard", 200},
		{models.RoleUser, "GET", "/api/queues/wallboard", 403},
		{models.RoleTenantAdmin, "POST", "/api/queues/1/callbacks/9/cancel", 404},
		{models.RoleUser, "POST", "/api/queues/1/callbacks/9/cancel", 403},
	} {
		tok, err := r.Auth.GenerateToken(&models.User{ID: 5, TenantID: ptr(uint(1)), Role: c.role})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(c.method, c.path, nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("X-Tenant-ID", "1")
		resp, err := r.App.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != c.code {
			t.Errorf("%s %s as %s: %d, want %d", c.method, c.path, c.role, resp.StatusCode, c.code)
		}
	}
}
