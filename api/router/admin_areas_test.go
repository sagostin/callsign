package router

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"callsign/config"
	"callsign/models"
)

// limitedApp is the app with admin 5 in a group with the given areas.
func limitedApp(t *testing.T, areas models.PermissionAreas) (call func(route, body string) (int, string), r *Router) {
	t.Helper()
	db := seedPortal(t)
	if err := db.Create(&models.PermissionGroup{ID: 1, TenantID: 1, Name: "Group", Areas: areas}).Error; err != nil {
		t.Fatal(err)
	}
	db.Model(&models.User{}).Where("id = 5").Update("permission_group_id", 1)
	r = NewRouter(db, &config.Config{JWTSecret: "test-secret-test-secret-test-secret", JWTExpiration: 1})
	r.MsgManager.Stop()
	r.Init()
	tok, err := r.Auth.GenerateToken(&models.User{ID: 5, TenantID: ptr(uint(1)), Role: models.RoleTenantAdmin})
	if err != nil {
		t.Fatal(err)
	}
	return func(route, body string) (int, string) {
		method, path, _ := strings.Cut(route, " ")
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		resp, err := r.App.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(raw)
	}, r
}

// notTenantRoutes start the paths of routes no permission group is about:
// the system's, one's own account and portal, API keys', and links that
// carry their own token.
var notTenantRoutes = regexp.MustCompile(`^/api/(system|auth|v1|internal|freeswitch|user|extension/portal|ws|health|webhooks|locale|provision|push|` +
	`tls|live-media|fax/documents|media/m|backups|tenant-exports|firmware)(/|$)`)

func tenantRoutes(r *Router) []string {
	seen, out := map[string]bool{}, []string{}
	for _, rt := range r.App.GetRoutes(true) {
		if rt.Method == "HEAD" || rt.Method == "OPTIONS" || !strings.HasPrefix(rt.Path, "/api/") || notTenantRoutes.MatchString(rt.Path) {
			continue
		}
		route := rt.Method + " " + strings.TrimRight(rt.Path, "/")
		if !seen[route] {
			seen[route] = true
			out = append(out, route)
		}
	}
	return out
}

var routeParam = regexp.MustCompile(`:\w+`)

// Every tenant route is placed, and an admin whose group doesn't cover it
// is refused: without this a new route would be open to nobody limited, or
// a new group of routes would skip the check.
func TestEveryAdminRouteHasAnArea(t *testing.T) {
	// A group with nothing it can use. (Saving one needs an area.)
	call, r := limitedApp(t, models.PermissionAreas{})
	routes := tenantRoutes(r)
	if len(routes) < 300 {
		t.Fatalf("only %d tenant routes found", len(routes))
	}
	for _, route := range routes {
		method, path, _ := strings.Cut(route, " ")
		rule, ok := ruleFor(method, path, "")
		if !ok {
			t.Errorf("%s has no area: add it to admin_areas.go", route)
			continue
		}
		if rule.Any {
			if method != "GET" && route != "POST /api/check-dial-code" && route != "PUT /api/bell/seen" { // what they have seen themselves
				t.Errorf("%s changes something and is open to every admin", route)
			}
			continue
		}
		if st, body := call(method+" "+routeParam.ReplaceAllString(path, "1"), "{}"); st != 403 || !strings.Contains(body, "no_access") {
			t.Errorf("%s: an admin without its area got %d: %.120s", route, st, body)
		}
	}
	// Each entry covers a route.
	all := strings.Join(routes, "\n") + "\n"
	for p := range routeAreas {
		if !strings.Contains(all, " "+p+"\n") && !strings.Contains(all, " "+p+"/") {
			t.Errorf("%s covers no route", p)
		}
	}
	for p := range fullAdminRoutes {
		if !strings.Contains(all, " "+p+"\n") && !strings.Contains(all, " "+p+"/") {
			t.Errorf("%s covers no route", p)
		}
	}
	for _, m := range []map[string]bool{anyAdminRoutes, viewActions} {
		for route := range m {
			if !strings.Contains("\n"+all, "\n"+route+"\n") {
				t.Errorf("%s isn't a route", route)
			}
		}
	}
}

// Every area, and still no way to give oneself or others more.
func TestNoGroupOpensFullAdminRoutes(t *testing.T) {
	areas := models.PermissionAreas{}
	for _, a := range models.AdminAreas {
		areas[a.Key] = models.AccessManage
	}
	call, r := limitedApp(t, areas)
	full := 0
	for _, route := range tenantRoutes(r) {
		method, path, _ := strings.Cut(route, " ")
		rule, _ := ruleFor(method, path, "")
		if !rule.FullOnly {
			continue
		}
		full++
		if st, body := call(method+" "+routeParam.ReplaceAllString(path, "5"), `{"permission_group_id":0,"role":"tenant_admin"}`); st != 403 || !strings.Contains(body, "full access") {
			t.Errorf("%s: %d %.120s", route, st, body)
		}
	}
	if full < 30 {
		t.Errorf("only %d routes are for full admins", full)
	}
	if st, body := call("PUT /api/tenant/settings/values/sign_in/require_two_step", `{"value":"off"}`); st != 403 {
		t.Errorf("sign-in settings: %d %s", st, body)
	}
}

// The receptionist who edits hours but not trunks.
func TestPermissionGroupLevels(t *testing.T) {
	call, r := limitedApp(t, models.PermissionAreas{models.AreaHours: models.AccessManage, models.AreaFax: models.AccessView})
	for _, m := range []interface{}{&models.TimeCondition{}, &models.HolidayList{}, &models.CallFlow{}, &models.Gateway{}, &models.IVRMenu{}} {
		if err := r.DB.AutoMigrate(m); err != nil {
			t.Fatal(err)
		}
	}
	for route, want := range map[string]int{
		"GET /api/time-conditions":              200,
		"GET /api/holidays":                     200,
		"GET /api/call-flows":                   200,
		"DELETE /api/time-conditions/99":        404, // reaches the handler
		"GET /api/trunks":                       403,
		"POST /api/trunks":                      403,
		"GET /api/cdr":                          403,
		"GET /api/recordings?kind=call":         403,
		"GET /api/recordings":                   200, // audio to pick from
		"DELETE /api/recordings/1":              403,
		"GET /api/recordings/1/stream":          403, // tries a recorded call first
		"PUT /api/recordings/1/notes?kind=call": 403,
		// Saying it's audio doesn't open a recorded call.
		"PUT /api/recordings/1/notes?kind=library":         403,
		"GET /api/recordings/1/transcription?kind=library": 403,
		"POST /api/recordings/1/transcribe?kind=library":   403,
		"GET /api/recordings/1/stream?kind=library":        404,
		"GET /api/fax/jobs":                                200,
		"DELETE /api/fax/jobs/1":                           403,
		"GET /api/users":                                   403,
		"GET /api/numbers":                                 200,
	} {
		if st, body := call(route, "{}"); st != want {
			t.Errorf("%s: got %d, want %d: %.160s", route, st, want, body)
		}
	}
	if _, body := call("DELETE /api/fax/jobs/1", ""); !strings.Contains(body, "can see Fax but not change") {
		t.Errorf("view only: %s", body)
	}

	// Lists other pages pick from say less.
	r.DB.Model(&models.Extension{}).Where("id = 11").Updates(map[string]interface{}{"forward_all_destination": "SECRET"})
	r.DB.Model(&models.Tenant{}).Where("id = 1").Updates(map[string]interface{}{"provisioning_secret": "SECRET", "settings": `{"timezone":"America/Toronto","smtp_host":"SECRET"}`})
	if _, body := call("GET /api/extensions", ""); strings.Contains(body, "SECRET") || !strings.Contains(body, `"1001"`) {
		t.Errorf("extensions: %s", body)
	}
	if _, body := call("GET /api/tenant/settings", ""); strings.Contains(body, "SECRET") || !strings.Contains(body, "America/Toronto") {
		t.Errorf("settings: %s", body)
	}

	// A change to the group counts from the next request.
	r.DB.Model(&models.PermissionGroup{ID: 1}).Updates(models.PermissionGroup{Areas: models.PermissionAreas{models.AreaOutbound: models.AccessView}})
	if st, _ := call("GET /api/call-flows", ""); st != 403 {
		t.Errorf("hours taken away: %d", st)
	}
	// A group that isn't there gives nothing, not everything.
	r.DB.Exec("DELETE FROM permission_groups")
	if st, _ := call("GET /api/speed-dials", ""); st != 403 {
		t.Errorf("group gone: %d", st)
	}
	r.DB.Model(&models.User{}).Where("id = 5").Update("permission_group_id", nil)
	if st, body := call("GET /api/speed-dials", ""); st != 200 {
		t.Errorf("no group is full access: %d %s", st, body)
	}
}

// An admin with an extension keeps their own phone portal, as themselves.
func TestLimitedAdminsOwnPortal(t *testing.T) {
	call, r := limitedApp(t, models.PermissionAreas{models.AreaHours: models.AccessManage})
	if st, _ := call("GET /api/voicemail/messages/1", ""); st != 403 {
		t.Errorf("no extension: %d", st)
	}
	r.DB.Model(&models.User{}).Where("id = 5").Update("extension", "1002")
	if st, body := call("GET /api/voicemail/messages/1", ""); st != 403 && st != 404 || strings.Contains(body, "SECRET") {
		t.Errorf("a colleague's message: %d %s", st, body)
	}
	if st, body := call("GET /api/recordings?kind=call", ""); strings.Contains(body, "SECRET") {
		t.Errorf("a colleague's recording: %d %s", st, body)
	}
	r.DB.Model(&models.User{}).Where("id = 5").Update("extension", "1001")
	if st, body := call("GET /api/voicemail/messages/1", ""); st != 200 {
		t.Errorf("their own message: %d %s", st, body)
	}
	// Not a way into the admin routes.
	if st, _ := call("GET /api/voicemail/boxes", ""); st != 403 {
		t.Errorf("every mailbox: %d", st)
	}
}

func TestSignedInAdminLearnsTheirAccess(t *testing.T) {
	call, _ := limitedApp(t, models.PermissionAreas{models.AreaHours: models.AccessManage})
	_, body := call("GET /api/auth/me", "")
	var me struct {
		Access models.AdminAccess `json:"access"`
	}
	if json.Unmarshal([]byte(body), &me); me.Access.Full || me.Access.Group != "Group" || me.Access.Areas[models.AreaHours] != models.AccessManage {
		t.Errorf("%s", body)
	}
}
