package router

import (
	"net/http/httptest"
	"strings"
	"testing"

	"callsign/config"
	"callsign/models"
)

// A bridge can ring any address the server can reach, so tenant admins
// may see them but only system admins change them.
func TestOnlySystemAdminsChangeBridges(t *testing.T) {
	db := seedPortal(t)
	if err := db.AutoMigrate(append(models.NumberModels(), &models.SettingValue{})...); err != nil {
		t.Fatal(err)
	}
	// Audit entries are written in the background: take turns.
	if conn, err := db.DB(); err == nil {
		conn.SetMaxOpenConns(1)
	}
	r := NewRouter(db, &config.Config{JWTSecret: "test-secret-test-secret-test-secret", JWTExpiration: 1})
	r.MsgManager.Stop()
	r.Init()
	call := func(role models.UserRole, method, path string) int {
		t.Helper()
		u := &models.User{ID: 5, TenantID: ptr(uint(1)), Role: role}
		tok, err := r.Auth.GenerateToken(u)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(method, path, strings.NewReader(`{"name":"Door","extension":"650","address":"door@sip.example.com"}`))
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Tenant-ID", "1")
		resp, err := r.App.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode
	}
	for _, tc := range []struct {
		role         models.UserRole
		method, path string
		want         int
	}{
		{models.RoleTenantAdmin, "POST", "/api/bridges", 403},
		{models.RoleSystemAdmin, "POST", "/api/bridges", 201},
		{models.RoleTenantAdmin, "GET", "/api/bridges", 200},
		{models.RoleTenantAdmin, "PUT", "/api/bridges/1", 403},
		{models.RoleTenantAdmin, "DELETE", "/api/bridges/1", 403},
		{models.RoleUser, "GET", "/api/bridges", 403},
		{models.RoleSystemAdmin, "DELETE", "/api/bridges/1", 200},
	} {
		if got := call(tc.role, tc.method, tc.path); got != tc.want {
			t.Errorf("%s %s %s: %d, want %d", tc.role, tc.method, tc.path, got, tc.want)
		}
	}
}
