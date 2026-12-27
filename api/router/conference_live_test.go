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
// but the request must get as far as trying.
func TestLiveConferencesReachTheirHandler(t *testing.T) {
	db := seedPortal(t)
	if err := db.AutoMigrate(&models.SettingValue{}); err != nil {
		t.Fatal(err)
	}
	if conn, err := db.DB(); err == nil {
		conn.SetMaxOpenConns(1)
	}
	r := NewRouter(db, &config.Config{JWTSecret: "test-secret-test-secret-test-secret", JWTExpiration: 1})
	r.MsgManager.Stop()
	r.ConferenceHandler = handlers.NewConferenceHandler(db, conference.New(db))
	r.Init()
	for _, role := range []models.UserRole{models.RoleTenantAdmin, models.RoleUser} {
		tok, err := r.Auth.GenerateToken(&models.User{ID: 5, TenantID: ptr(uint(1)), Role: role})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("GET", "/api/conferences/live", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("X-Tenant-ID", "1")
		resp, err := r.App.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != 500 {
			t.Errorf("%s: %d, want 500 (no switch)", role, resp.StatusCode)
		}
	}
}
