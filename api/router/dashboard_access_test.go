package router

import (
	"net/http/httptest"
	"testing"

	"callsign/config"
	"callsign/models"
)

// Tenant admins get their own dashboard; the system's figures, trunks and
// SIP profiles stay with system admins.
func TestDashboardAccess(t *testing.T) {
	db := seedPortal(t)
	if err := db.AutoMigrate(&models.CallRecord{}, &models.Device{}, &models.DeviceLine{}, &models.ClientRegistration{}); err != nil {
		t.Fatal(err)
	}
	if conn, err := db.DB(); err == nil {
		conn.SetMaxOpenConns(1)
	}
	r := NewRouter(db, &config.Config{JWTSecret: "test-secret-test-secret-test-secret", JWTExpiration: 1})
	r.MsgManager.Stop()
	r.Init()
	for _, tc := range []struct {
		role models.UserRole
		path string
		want int
	}{
		{models.RoleTenantAdmin, "/api/dashboard", 200},
		{models.RoleSystemAdmin, "/api/dashboard", 200},
		{models.RoleUser, "/api/dashboard", 403},
		{models.RoleTenantAdmin, "/api/system/stats", 403},
		{models.RoleTenantAdmin, "/api/system/gateways", 403},
		{models.RoleTenantAdmin, "/api/system/sip-profiles", 403},
	} {
		tok, err := r.Auth.GenerateToken(&models.User{ID: 5, TenantID: ptr(uint(1)), Role: tc.role})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("GET", tc.path, nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("X-Tenant-ID", "1")
		resp, err := r.App.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != tc.want {
			t.Errorf("%s %s: %d, want %d", tc.role, tc.path, resp.StatusCode, tc.want)
		}
	}
}
