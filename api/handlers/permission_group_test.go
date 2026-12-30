package handlers

import (
	"strings"
	"testing"

	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v5"
)

func TestPermissionGroups(t *testing.T) {
	app, h, idp := ssoAppWith(t, func(h *Handler, p fiber.Router) {
		p.Get("/permission-groups", h.ListPermissionGroups)
		p.Post("/permission-groups", h.CreatePermissionGroup)
		p.Put("/permission-groups/:id", h.UpdatePermissionGroup)
		p.Delete("/permission-groups/:id", h.DeletePermissionGroup)
		p.Post("/users", h.CreateUser)
	})
	admin := signIn(t, app, "/api/auth/admin/login", "admin")
	var me models.User
	h.DB.Where("username = ?", "admin").First(&me)

	for body, why := range map[string]string{
		`{"name":" ","areas":{"hours":"view"}}`:    "Name",
		`{"name":"Desk"}`:                          "at least one area",
		`{"name":"Desk","areas":{"hours":"none"}}`: "at least one area",
		`{"name":"Desk","areas":{"users":"view"}}`: "no area",
		`{"name":"Desk","areas":{"hours":"all"}}`:  "none, view or manage",
	} {
		if code, out := call(t, app, "POST", "/api/permission-groups", admin, body); code != 400 || !strings.Contains(out["error"].(string), why) {
			t.Errorf("%s: %d %v", body, code, out)
		}
	}
	code, out := call(t, app, "POST", "/api/permission-groups", admin, `{"name":"Front desk","areas":{"hours":"manage","live":"view","fax":"none"}}`)
	if code != 201 {
		t.Fatalf("create: %d %v", code, out)
	}
	d := out["data"].(map[string]interface{})
	desk := jsonNum(d["id"].(float64))
	if a := d["areas"].(map[string]interface{}); len(a) != 2 || a["hours"] != "manage" {
		t.Errorf("areas: %v", a)
	}
	if code, _ := call(t, app, "POST", "/api/permission-groups", admin, `{"name":"Front desk","areas":{"fax":"view"}}`); code != 409 {
		t.Errorf("same name: %d", code)
	}
	foreign := models.PermissionGroup{TenantID: 99, Name: "Theirs", Areas: models.PermissionAreas{models.AreaFax: models.AccessView}}
	h.DB.Create(&foreign)
	if code, _ := call(t, app, "PUT", "/api/permission-groups/"+uitoa(foreign.ID), admin, `{"name":"Mine"}`); code != 404 {
		t.Errorf("another tenant's group: %d", code)
	}

	// A user in it
	add := func(name, group string) (int, map[string]interface{}) {
		return call(t, app, "POST", "/api/users", admin, `{"username":"`+name+`","email":"`+name+`@acme.test","password":"correct horse","role":"tenant_admin","permission_group_id":`+group+`}`)
	}
	if code, _ := add("x", uitoa(foreign.ID)); code != 400 {
		t.Errorf("a user in another tenant's group: %d", code)
	}
	code, out = add("robin", desk)
	if code != 201 {
		t.Fatalf("user: %d %v", code, out)
	}
	robin := jsonNum(out["id"].(float64))
	robinTok := signIn(t, app, "/api/auth/admin/login", "robin")
	_, list := call(t, app, "GET", "/api/permission-groups", admin, "")
	if g := list["data"].([]interface{}); len(g) != 1 || g[0].(map[string]interface{})["users"] != float64(1) || len(list["areas"].([]interface{})) != len(models.AdminAreas) {
		t.Errorf("list: %v", list)
	}
	if code, _ := call(t, app, "DELETE", "/api/permission-groups/"+desk, admin, ""); code != 409 {
		t.Errorf("delete in use: %d", code)
	}

	// Nobody shuts themselves out, or lets themselves in.
	if code, out := call(t, app, "PUT", "/api/users/"+uitoa(me.ID), admin, `{"permission_group_id":`+desk+`}`); code != 400 {
		t.Errorf("own access: %d %v", code, out)
	}
	if code, _ := call(t, app, "PUT", "/api/users/"+uitoa(me.ID), admin, `{"permission_group_id":0,"first_name":"Sam"}`); code != 200 {
		t.Errorf("own name with unchanged access: %d", code)
	}

	// An admin who can't change the policy isn't the one to rely on.
	addProvider(t, app, admin, "/api/tenant/sso-providers", nil, idp)
	if code, out := call(t, app, "PUT", "/api/tenant/sign-in-policy", admin, `{"password_sign_in":"sso_only","break_glass_user_ids":[`+robin+`]}`); code != 400 {
		t.Errorf("only a limited emergency admin: %d %v", code, out)
	}

	// Full access again keeps them signed in, and frees the group.
	if code, _ := call(t, app, "PUT", "/api/users/"+robin, admin, `{"permission_group_id":0}`); code != 200 {
		t.Errorf("full access: %d", code)
	}
	if code, _ := call(t, app, "GET", "/api/auth/me", robinTok, ""); code != 200 {
		t.Errorf("signed out by it: %d", code)
	}
	if code, out := call(t, app, "DELETE", "/api/permission-groups/"+desk, admin, ""); code != 200 {
		t.Errorf("delete: %d %v", code, out)
	}
}

// Admins a provider creates start in its group.
func TestSSOAdminsStartInAGroup(t *testing.T) {
	app, h, idp := ssoAppWith(t, func(h *Handler, p fiber.Router) {
		p.Post("/permission-groups", h.CreatePermissionGroup)
		p.Delete("/permission-groups/:id", h.DeletePermissionGroup)
	})
	admin := signIn(t, app, "/api/auth/admin/login", "admin")
	_, out := call(t, app, "POST", "/api/permission-groups", admin, `{"name":"Desk","areas":{"hours":"manage"}}`)
	group := out["data"].(map[string]interface{})["id"].(float64)
	id := addProvider(t, app, admin, "/api/tenant/sso-providers", map[string]interface{}{"new_users": "create", "groups_claim": "groups",
		"admin_groups": "pbx", "permission_group_id": group}, idp)
	if r := ssoSignIn(t, app, idp, id, jwt.MapClaims{"sub": "n1", "email": "new@acme.test", "groups": []string{"pbx"}}); r.code == "" {
		t.Fatalf("sign in: %+v", r)
	}
	var u models.User
	h.DB.Where("email = ?", "new@acme.test").First(&u)
	if u.PermissionGroupID == nil || float64(*u.PermissionGroupID) != group {
		t.Errorf("group: %v", u.PermissionGroupID)
	}
	h.DB.Unscoped().Delete(&u)
	if code, _ := call(t, app, "DELETE", "/api/permission-groups/"+jsonNum(group), admin, ""); code != 409 {
		t.Errorf("deleted while the provider uses it: %d", code)
	}
}

// Live updates follow the group too.
func TestLiveUpdatesFollowTheGroup(t *testing.T) {
	mk := func(areas models.PermissionAreas) *NotificationClient {
		return &NotificationClient{authenticated: true, role: string(models.RoleTenantAdmin), tenantID: 1, access: &models.AdminAccess{Areas: areas}}
	}
	texts, calls := mk(models.PermissionAreas{models.AreaMessages: models.AccessView}), mk(models.PermissionAreas{models.AreaLive: models.AccessManage})
	if !inboxAudience(texts, 1, nil) || inboxAudience(calls, 1, nil) {
		t.Error("texts go to those who may see texts")
	}
	if callAudience(texts, 1, nil) || !callAudience(calls, 1, nil) {
		t.Error("live captions go to those who may see live calls")
	}
	full := &NotificationClient{authenticated: true, role: string(models.RoleTenantAdmin), tenantID: 1, access: &models.AdminAccess{Full: true}}
	if !inboxAudience(full, 1, nil) || !callAudience(full, 1, nil) {
		t.Error("full access sees both")
	}
}
