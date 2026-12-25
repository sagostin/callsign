package handlers

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"callsign/config"
	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

func TestPhoneRegistrations(t *testing.T) {
	d := &models.Device{MAC: "805ec0a1b2c3", RegistrationUser: "d_805ec0a1b2c3"}
	live := map[string][]liveRegistration{
		"d_805ec0a1b2c3": {{CallID: "own"}},
		"1001": {
			{CallID: "ua", Agent: "Yealink SIP-T54W 96.86.0.100 80:5e:c0:a1:b2:c3"},
			{CallID: "contact", Contact: "<sip:1001@10.0.0.9;mac=80-5E-C0-A1-B2-C3>"},
			{CallID: "other", Agent: "Softphone 1.0", NetworkIP: "203.0.113.5"},
		},
	}
	exact, shared := phoneRegistrations(d, []string{"1001"}, live)
	if ids(exact) != "own,ua,contact" || ids(shared) != "other" {
		t.Fatalf("exact %s, shared %s", ids(exact), ids(shared))
	}

	// No MAC anywhere: the address it fetched its config from picks it out,
	// but only when nothing else on the line signs in from there.
	plain := &models.Device{MAC: "001122334455", RegistrationIP: "198.51.100.7"}
	live = map[string][]liveRegistration{"1002": {
		{CallID: "a", Agent: "Polycom VVX", NetworkIP: "198.51.100.7"},
		{CallID: "b", Agent: "App", NetworkIP: "192.0.2.1"},
	}}
	exact, shared = phoneRegistrations(plain, []string{"1002"}, live)
	if ids(exact) != "a" || ids(shared) != "b" {
		t.Fatalf("by address: exact %s, shared %s", ids(exact), ids(shared))
	}
	live["1002"] = append(live["1002"], liveRegistration{CallID: "c", NetworkIP: "198.51.100.7"})
	if exact, shared = phoneRegistrations(plain, []string{"1002"}, live); len(exact) != 0 || len(shared) != 3 {
		t.Fatalf("behind one NAT: exact %s, shared %s", ids(exact), ids(shared))
	}
}

func ids(rs []liveRegistration) string {
	var out []string
	for _, r := range rs {
		out = append(out, r.CallID)
	}
	return strings.Join(out, ",")
}

// deviceApp mounts the device routes behind a stand-in for sign-in: the
// X-Test-* headers set the caller's tenant, role and extension.
func deviceApp(t *testing.T) (*fiber.App, *Handler) {
	t.Helper()
	db := newTestDB(t, &models.Tenant{}, &models.Extension{}, &models.Device{}, &models.DeviceLine{},
		&models.ExtensionPresence{}, &models.DeviceTemplate{}, &models.User{})
	h := &Handler{DB: db, Config: &config.Config{}}
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		c.Locals("tenant_id", uint(jsonNumber(c.Get("X-Test-Tenant"))))
		c.Locals("role", models.UserRole(c.Get("X-Test-Role")))
		if e := c.Get("X-Test-Ext"); e != "" {
			id := uint(jsonNumber(e))
			c.Locals("claims", &middleware.Claims{ExtensionID: &id})
		}
		return c.Next()
	})
	app.Get("/devices/status", h.ListDeviceStatus)
	app.Get("/devices/:id", h.GetDevice)
	app.Post("/devices/:id/reboot", h.RebootDevice)
	app.Post("/devices/:mac/hangup", h.DeviceHangup)
	app.Get("/devices/:mac/call-status", h.DeviceCallStatus)
	app.Get("/portal/devices", h.GetExtensionDevices)
	return app, h
}

func jsonNumber(s string) int {
	var n int
	json.Unmarshal([]byte(s), &n)
	return n
}

func deviceCall(t *testing.T, app *fiber.App, method, path, tenant, role, ext string) (int, map[string]interface{}) {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("X-Test-Tenant", tenant)
	req.Header.Set("X-Test-Role", role)
	if ext != "" {
		req.Header.Set("X-Test-Ext", ext)
	}
	res, err := app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	var out map[string]interface{}
	json.Unmarshal(b, &out)
	return res.StatusCode, out
}

func TestDeviceActionsFindThePhone(t *testing.T) {
	app, h := deviceApp(t)
	a := models.Tenant{Name: "A", Domain: "a.test", Enabled: true}
	b := models.Tenant{Name: "B", Domain: "b.test", Enabled: true}
	h.DB.Create(&a)
	h.DB.Create(&b)
	e1 := models.Extension{TenantID: a.ID, Extension: "1001", Enabled: true}
	e2 := models.Extension{TenantID: a.ID, Extension: "1002", Enabled: true}
	h.DB.Create(&e1)
	h.DB.Create(&e2)
	phone := models.Device{TenantID: a.ID, MAC: "805ec0a1b2c3", Name: "Front desk", Enabled: true}
	h.DB.Create(&phone)
	h.DB.Create(&models.DeviceLine{DeviceID: phone.ID, LineNumber: 1, LineType: "line", ExtensionID: &e1.ID, Enabled: true})
	h.DB.Create(&models.ExtensionPresence{TenantID: a.ID, ExtensionID: e1.ID, Extension: "1001", CurrentCallUUID: "c0ffee00-0000-4000-8000-000000000001"})
	id := uitoa(phone.ID)

	// By id and by MAC in any format (the old code took only ids, and its
	// MAC fallback never matched).
	for _, ref := range []string{id, "805ec0a1b2c3", "80:5E:C0:A1:B2:C3", "80-5e-c0-a1-b2-c3"} {
		if code, out := deviceCall(t, app, "GET", "/devices/"+ref, uitoa(a.ID), "tenant_admin", ""); code != 200 {
			t.Fatalf("get %s: %d %v", ref, code, out)
		}
	}
	// Not from another tenant.
	if code, _ := deviceCall(t, app, "GET", "/devices/"+id, uitoa(b.ID), "tenant_admin", ""); code != 404 {
		t.Fatalf("other tenant got the device: %d", code)
	}

	// Call status finds the call through the phone's line (it used to query
	// columns devices doesn't have).
	code, out := deviceCall(t, app, "GET", "/devices/"+id+"/call-status", uitoa(a.ID), "tenant_admin", "")
	if code != 200 || out["active"] != true || out["call_uuid"] != "c0ffee00-0000-4000-8000-000000000001" {
		t.Fatalf("call status: %d %v", code, out)
	}
	// A plain user only controls a phone on their own extension; hangup
	// used to skip that check.
	if code, _ := deviceCall(t, app, "GET", "/devices/"+id+"/call-status", uitoa(a.ID), "user", uitoa(e1.ID)); code != 200 {
		t.Fatalf("own phone: %d", code)
	}
	if code, _ := deviceCall(t, app, "POST", "/devices/"+id+"/hangup", uitoa(a.ID), "user", uitoa(e2.ID)); code != 404 {
		t.Fatalf("hangup on someone else's phone: %d", code)
	}

	// Reboot with no phone system connected says so (it used to panic on
	// unloaded lines when connected).
	if code, out := deviceCall(t, app, "POST", "/devices/"+id+"/reboot", uitoa(a.ID), "tenant_admin", ""); code != 503 {
		t.Fatalf("reboot without FreeSWITCH: %d %v", code, out)
	}
	// Status without the phone system: known to be unknown.
	if code, out := deviceCall(t, app, "GET", "/devices/status", uitoa(a.ID), "tenant_admin", ""); code != 200 || out["live"] != false {
		t.Fatalf("status: %d %v", code, out)
	}

	// The portal lists the desk phone on the extension, with its id.
	h.DB.AutoMigrate(&models.ClientRegistration{})
	code, out = deviceCall(t, app, "GET", "/portal/devices", uitoa(a.ID), "user", uitoa(e1.ID))
	list, _ := out["data"].([]interface{})
	if code != 200 || len(list) != 1 {
		t.Fatalf("portal devices: %d %v", code, out)
	}
	first := list[0].(map[string]interface{})
	if first["id"] != float64(phone.ID) || first["name"] != "Front desk" || first["device_type"] != "desk_phone" {
		t.Fatalf("portal device: %v", first)
	}
}
