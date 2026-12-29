package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

func dialPlanApp(t *testing.T, role models.UserRole) (func(method, path, body string) (int, map[string]any), *Handler) {
	t.Helper()
	db := newTestDB(t, &models.Tenant{}, &models.Dialplan{}, &models.DialplanDetail{})
	tenant := models.Tenant{Name: "Acme", Domain: "acme.test", Enabled: true}
	if err := db.Create(&tenant).Error; err != nil {
		t.Fatal(err)
	}
	h := &Handler{DB: db}
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		c.Locals("scoped_tenant_id", tenant.ID)
		c.Locals("role", role)
		return c.Next()
	})
	app.Post("/dial-plans", h.CreateDialPlan)
	app.Get("/dial-plans/:id", h.GetDialPlan)
	app.Put("/dial-plans/:id", h.UpdateDialPlan)
	return func(method, path, body string) (int, map[string]any) {
		t.Helper()
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		res, err := app.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]any{}
		json.NewDecoder(res.Body).Decode(&out)
		return res.StatusCode, out
	}, h
}

const planRows = `"details":[{"detail_type":"condition","condition_field":"destination_number","condition_expression":"^7850$","detail_order":10},
	{"detail_type":"action","action_application":"answer","detail_order":20},
	{"detail_type":"action","action_application":"transfer","action_data":"1002","detail_order":30}]`

func TestDialPlanSaves(t *testing.T) {
	call, _ := dialPlanApp(t, models.RoleTenantAdmin)
	code, p := call("POST", "/dial-plans", `{"dialplan_name":" Door ","enabled":false,`+planRows+`}`)
	if code != 201 || p["dialplan_name"] != "Door" || p["dialplan_context"] != "acme.test" || p["enabled"] != false {
		t.Fatalf("create: %d %v", code, p)
	}
	path := fmt.Sprintf("/dial-plans/%v", p["id"])
	if _, p = call("GET", path, ""); p["enabled"] != false || len(p["details"].([]any)) != 3 {
		t.Fatalf("stored: %v", p)
	}
	// Switching it on leaves the rest alone.
	if code, p = call("PUT", path, `{"enabled":true}`); code != 200 || p["enabled"] != true || p["dialplan_name"] != "Door" || len(p["details"].([]any)) != 3 {
		t.Fatalf("switch on: %d %v", code, p)
	}
	// A refused save changes nothing.
	if code, _ = call("PUT", path, `{"dialplan_name":"X","details":[{"detail_type":"action","action_application":"answer"}]}`); code != 400 {
		t.Fatalf("rows without a condition: %d", code)
	}
	if code, _ = call("PUT", path, `{"dialplan_name":" "}`); code != 400 {
		t.Fatalf("blank name: %d", code)
	}
	if _, p = call("GET", path, ""); p["dialplan_name"] != "Door" || len(p["details"].([]any)) != 3 {
		t.Fatalf("after refused saves: %v", p)
	}
	// On unless told otherwise.
	if _, p = call("POST", "/dial-plans", `{"dialplan_name":"On",`+planRows+`}`); p["enabled"] != true {
		t.Fatalf("default: %v", p)
	}
	for name, body := range map[string]string{
		"what the old form sent": `{"name":"Door","condition":"^7850$","actions":[{"application":"answer"}]}`,
		"no rows":                `{"dialplan_name":"Door"}`,
		"no action":              `{"dialplan_name":"Door","details":[{"detail_type":"condition","condition_field":"destination_number","condition_expression":"^1$"}]}`,
		"no pattern":             `{"dialplan_name":"Door","details":[{"detail_type":"condition","condition_field":"destination_number"},{"detail_type":"action","action_application":"answer","detail_order":20}]}`,
		"unknown row":            `{"dialplan_name":"Door","details":[{"detail_type":"condition","condition_field":"destination_number","condition_expression":"^1$"},{"detail_type":"x","detail_order":20}]}`,
		"XML from a tenant":      `{"dialplan_name":"Door","dialplan_xml":"<extension name=\"a\"/>"}`,
	} {
		if code, p := call("POST", "/dial-plans", body); code != 400 || p["error"] == "" {
			t.Errorf("%s: %d %v", name, code, p)
		}
	}
}

func TestDialPlanMovesToTheTenantsContext(t *testing.T) {
	call, h := dialPlanApp(t, models.RoleSystemAdmin)
	one := uint(1)
	dp := models.Dialplan{TenantID: &one, DialplanName: "Old", DialplanContext: "default", Enabled: true}
	if err := h.DB.Create(&dp).Error; err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/dial-plans/%d", dp.ID)
	if _, p := call("PUT", path, `{"enabled":false}`); p["dialplan_context"] != "default" {
		t.Fatalf("a switch moved it: %v", p)
	}
	if _, p := call("PUT", path, `{"dialplan_context":"",`+planRows+`}`); p["dialplan_context"] != "acme.test" {
		t.Fatalf("not moved: %v", p)
	}
	if code, p := call("POST", "/dial-plans", `{"dialplan_name":"X","dialplan_xml":"<extension name=\"a\">"}`); code != 400 {
		t.Fatalf("broken XML: %d %v", code, p)
	}
}

// Inbound routes are changed on the same page, but not made there.
func TestDialPlanInboundRoutes(t *testing.T) {
	call, h := dialPlanApp(t, models.RoleTenantAdmin)
	one := uint(1)
	in := models.Dialplan{TenantID: &one, DialplanName: "In", DialplanContext: "public", Enabled: true}
	own := models.Dialplan{TenantID: &one, DialplanName: "Own", DialplanContext: "acme.test", Enabled: true}
	h.DB.Create(&in)
	h.DB.Create(&own)
	if code, p := call("PUT", fmt.Sprintf("/dial-plans/%d", in.ID), `{"enabled":false,`+planRows+`}`); code != 200 || p["dialplan_context"] != "public" || p["enabled"] != false {
		t.Errorf("change a route: %d %v", code, p)
	}
	if code, _ := call("PUT", fmt.Sprintf("/dial-plans/%d", own.ID), `{"dialplan_context":"public"}`); code != 400 {
		t.Errorf("a plan became a route: %d", code)
	}
	if code, _ := call("POST", "/dial-plans", `{"dialplan_name":"X","dialplan_context":"public",`+planRows+`}`); code != 400 {
		t.Errorf("route made here: %d", code)
	}
}

func TestCheckDialplanXML(t *testing.T) {
	good := `<!-- note --><extension name="a"><condition field="${user_exists id 1 $${domain}}" expression="^(\d+)$"><action application="log" data="a &amp; b"/></condition></extension>
<extension name="b"/>`
	if err := checkDialplanXML(good); err != nil {
		t.Error(err)
	}
	for _, bad := range []string{`<extension>`, `</extension>`, `<context name="x"/>`, `<extension/>text`, `<extension/></context>`, `<!DOCTYPE x><extension/>`, `<!-- x -->`} {
		if checkDialplanXML(bad) == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

// The examples the form shows are ones a tenant admin may save.
func TestDialPlanFormExamples(t *testing.T) {
	for _, e := range []string{"transfer 1002", "bridge user/1002@${domain_name}", "playback ivr/ivr-welcome_to_freeswitch.wav", "sleep 1000",
		"set call_timeout=20", "export call_timeout=20", "conference ${domain_name}-3000@default", "callcenter support@${domain_name}", "valet_park ${domain_name} 5901",
		"record_session ${recordings_dir}/${domain_name}/${uuid}.wav", "respond 404 Not Found", "hangup NORMAL_CLEARING", "answer "} {
		app, data, _ := strings.Cut(e, " ")
		if err := checkDialplanAction(app, data, "acme.test", 1); err != nil {
			t.Errorf("%s: %v", e, err)
		}
	}
}
