package handlers

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

func TestSignedIn(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.Extension{}, &models.Device{}, &models.DeviceLine{},
		&models.ClientRegistration{}, &models.AuthSession{})
	h := &Handler{DB: db}
	must := func(v interface{}) {
		t.Helper()
		if err := db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	must(&models.Tenant{ID: 1, Name: "One", Domain: "one.test"})
	must(&models.Tenant{ID: 2, Name: "Two", Domain: "two.test"})
	must(&models.Extension{ID: 1, TenantID: 1, Extension: "1001", EffectiveCallerIDName: "Ann", Password: "old"})
	must(&models.Extension{ID: 2, TenantID: 1, Extension: "1002", Password: "old"})
	must(&models.Device{ID: 1, TenantID: 1, MAC: "805ec0a1b2c3", Name: "Front desk", Enabled: true})
	one, two := uint(1), uint(2)
	must(&models.DeviceLine{DeviceID: 1, LineNumber: 1, ExtensionID: &one, LineType: "line", Enabled: true})
	for i, u := range []string{"web_1", "app_2"} {
		ext, kind := &one, models.EndpointTypeWebClient
		if i == 1 {
			ext, kind = &two, models.EndpointTypeMobileApp
		}
		must(&models.ClientRegistration{TenantID: 1, ExtensionID: ext, EndpointType: kind, RegistrationUser: u, DeviceLabel: "Chrome", Enabled: true})
	}
	later := time.Now().UTC().Add(time.Hour)
	for i := range []int{0, 1} {
		id := uint(i + 1)
		must(&models.AuthSession{Key: fmt.Sprint("s", i), ExtensionID: &id, ExpiresAt: later, IdleUntil: later})
	}

	reg := func(id, user, agent, status string) string {
		contact := "x"
		if id == "web" {
			contact = "sip:a@10.0.0.5:5062;transport=ws;fs_nat=yes"
		}
		return "<registration><call-id>" + id + "</call-id><user>" + user + "</user><contact>" + contact + "</contact><agent>" + agent +
			"</agent><status>" + status + "</status><network-ip>10.0.0.5</network-ip><network-port>5062</network-port></registration>"
	}
	table := `<?xml version="1.0" encoding="ISO-8859-1"?><profile><registrations>` +
		reg("desk", "1001@one.test", "Phone 80:5e:c0:a1:b2:c3", "Registered(UDP)(unknown) exp(2026-12-30 10:06:57) expsecs(47)") +
		reg("hand", "1001@one.test", "Other", "Registered(TLS-NAT)(unknown) exp(2026-12-30 10:06:57) expsecs(-20)") +
		reg("hand2", "1001@one.test", "Other", "Registered(TCP)(unknown) exp(x) expsecs(9)") +
		reg("web", "web_1@one.test", "SIP.js", "Registered(AUTO-NAT)(unknown) exp(x) expsecs(200)") +
		reg("app", "app_2@one.test", "App", "Registered(TLS)(unknown) exp(x) expsecs(200)") +
		reg("old", "1002@one.test", "Gone", "Registered(UDP)(unknown) exp(x) expsecs(-647918)") +
		reg("theirs", "1001@two.test", "Other", "Registered(UDP)(unknown) exp(x) expsecs(47)") + `</registrations></profile>`
	withFakeFS(t)
	var cmds []string
	fsAPIFunc = func(_ *Handler, cmd string) (string, error) {
		if strings.HasPrefix(cmd, "sofia xmlstatus") {
			return table, nil
		}
		if strings.HasPrefix(cmd, "sofia profile internal") {
			cmds = append(cmds, strings.TrimPrefix(cmd, "sofia profile internal "))
		}
		return "+OK\n", nil
	}

	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error { c.Locals("tenant_id", uint(1)); return c.Next() })
	app.Get("/signed-in", h.ListSignedIn)
	app.Post("/signed-in/sign-out", h.SignOutPhone)
	var out struct {
		Live    bool
		Data    []signedIn
		Message string
	}
	res, _ := app.Test(httptest.NewRequest("GET", "/signed-in", nil), -1)
	json.NewDecoder(res.Body).Decode(&out)
	var got []string
	for _, s := range out.Data {
		got = append(got, fmt.Sprint(s.CallID, "|", s.Name, "|", s.Kind, "|", s.Label, "|", s.Transport, "|", s.Expires, "|", s.CanKeepOut))
	}
	want := []string{
		"desk|Ann (1001)|desk|Front desk|UDP|47|false",
		"hand|Ann (1001)|phone||TLS|-20|true",
		"hand2|Ann (1001)|phone||TCP|9|true",
		"web|Ann (1001)|softphone|Chrome|WS|200|true",
		"app|1002|mobile|Chrome|TLS|200|true",
	}
	if !out.Live || strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("signed in (live %v):\n%s", out.Live, strings.Join(got, "\n"))
	}

	signOut := func(id string, keep bool) int {
		t.Helper()
		cmds = nil
		req := httptest.NewRequest("POST", "/signed-in/sign-out", strings.NewReader(fmt.Sprintf(`{"call_id":%q,"keep_out":%v}`, id, keep)))
		req.Header.Set("Content-Type", "application/json")
		res, err := app.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		json.NewDecoder(res.Body).Decode(&out)
		return res.StatusCode
	}
	password := func() string {
		var e models.Extension
		db.First(&e, 1)
		return e.Password
	}
	count := func(m interface{}, where string, args ...interface{}) (n int64) {
		db.Model(m).Where(where, args...).Count(&n)
		return
	}

	for _, id := range []string{"theirs", "nope", "old"} {
		if code := signOut(id, false); code != 404 || len(cmds) > 0 {
			t.Errorf("%s: %d %v", id, code, cmds)
		}
	}
	if code := signOut("desk", true); code != 409 || len(cmds) > 0 || password() != "old" {
		t.Errorf("keeping our own phone out: %d %v", code, cmds)
	}
	if code := signOut("desk", false); code != 200 || password() != "old" {
		t.Errorf("desk phone: %d", code)
	}
	eq(t, cmds, []string{"flush_inbound_reg desk"})

	// The desk phone is told to fetch the new password first.
	if code := signOut("hand", true); code != 200 || password() == "old" || !strings.Contains(out.Message, "1 other phone") {
		t.Errorf("phone set up by hand: %d %q", code, out.Message)
	}
	eq(t, cmds, []string{"check_sync desk", "flush_inbound_reg hand"})

	if code := signOut("web", false); code != 200 || count(&models.ClientRegistration{}, "registration_user = 'web_1'") != 1 ||
		count(&models.AuthSession{}, "revoked_at IS NULL") != 2 {
		t.Errorf("web: %d", code)
	}
	if code := signOut("app", true); code != 200 || count(&models.ClientRegistration{}, "registration_user = 'app_2'") != 0 ||
		count(&models.AuthSession{}, "revoked_at IS NULL AND extension_id = 1") != 1 || count(&models.AuthSession{}, "revoked_at IS NULL") != 1 {
		t.Errorf("app: %d", code)
	}
	eq(t, cmds, []string{"flush_inbound_reg app_2@one.test"})

	fsConnected = func(*Handler) bool { return false }
	if code := signOut("desk", false); code != 503 {
		t.Errorf("not connected: %d", code)
	}
}
