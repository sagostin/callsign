package handlers

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// devSecFixture has two tenants, A and B, each with an extension, a user,
// a location, a profile, a template and a provisioned device with a line.
// Requests act as the tenant in the X-Test-Tenant header.
type devSecFixture struct {
	db   *gorm.DB
	h    *Handler
	app  *fiber.App
	a, b devSecTenant
}

type devSecTenant struct {
	tenant   models.Tenant
	secret   string
	ext      models.Extension
	user     models.User
	location models.Location
	profile  models.DeviceProfile
	template models.DeviceTemplate
	device   models.Device
}

func newDevSecFixture(t *testing.T) *devSecFixture {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.TenantProfile{}, &models.Tenant{}, &models.User{}, &models.Extension{},
		&models.Location{}, &models.Device{}, &models.DeviceLine{}, &models.DeviceProfile{},
		&models.DeviceTemplate{}, &models.DeviceTemplateSource{}, &models.Firmware{}); err != nil {
		t.Fatal(err)
	}
	if err := models.SeedSystemDeviceTemplates(db); err != nil {
		t.Fatal(err)
	}
	var yealink models.DeviceTemplate
	if err := db.Where("source_key = ? AND tenant_id IS NULL", "fusionpbx/yealink/t54w").First(&yealink).Error; err != nil {
		t.Fatal(err)
	}

	f := &devSecFixture{db: db}
	for i, ts := range []*devSecTenant{&f.a, &f.b} {
		n := strconv.Itoa(i + 1)
		ts.secret = "secret-" + n
		ts.tenant = models.Tenant{Name: "T" + n, Domain: "t" + n + ".example.test", ProvisioningSecret: ts.secret, ProvisioningEnabled: true}
		mustCreate(t, db, &ts.tenant)
		tid := ts.tenant.ID
		ts.ext = models.Extension{TenantID: tid, Extension: "10" + n, Password: "sip-pass-" + n}
		mustCreate(t, db, &ts.ext)
		ts.user = models.User{TenantID: &tid, Username: "user" + n, Email: "user" + n + "@example.test", Role: models.RoleUser}
		mustCreate(t, db, &ts.user)
		ts.location = models.Location{TenantID: tid, Name: "HQ " + n}
		mustCreate(t, db, &ts.location)
		ts.profile = models.DeviceProfile{TenantID: tid, Name: "Profile " + n}
		mustCreate(t, db, &ts.profile)
		ts.template = models.DeviceTemplate{TenantID: &tid, Name: "Tmpl " + n, ConfigTemplate: "x", ConfigType: "cfg", Enabled: true}
		mustCreate(t, db, &ts.template)
		ts.device = models.Device{TenantID: tid, MAC: "00156500000" + n, Manufacturer: "Yealink", TemplateID: &yealink.ID, Enabled: true}
		mustCreate(t, db, &ts.device)
		mustCreate(t, db, &models.DeviceLine{DeviceID: ts.device.ID, LineNumber: 1, ExtensionID: &ts.ext.ID, LineType: "line", Enabled: true})
	}

	f.h = &Handler{DB: db, ProvisionLimits: middleware.NewProvisionLimiter()}
	f.app = fiber.New()
	f.app.Get("/provision/:tenant/:secret/:mac", f.h.GetDeviceConfigSecure)
	api := f.app.Group("/t", func(c *fiber.Ctx) error {
		tid, _ := strconv.Atoi(c.Get("X-Test-Tenant"))
		c.Locals("claims", &middleware.Claims{UserID: 1, Role: models.RoleTenantAdmin})
		c.Locals("role", models.RoleTenantAdmin)
		c.Locals("tenant_id", uint(tid))
		return c.Next()
	})
	api.Post("/devices", f.h.CreateDevice)
	api.Put("/devices/:id", f.h.UpdateDevice)
	api.Delete("/devices/:id", f.h.DeleteDevice)
	api.Post("/devices/:id/assign-user", f.h.AssignDeviceToUser)
	api.Put("/devices/:id/lines", f.h.UpdateDeviceLines)
	api.Post("/device-profiles", f.h.CreateDeviceProfile)
	api.Put("/device-profiles/:id", f.h.UpdateDeviceProfile)
	return f
}

func mustCreate(t *testing.T, db *gorm.DB, v interface{}) {
	t.Helper()
	if err := db.Create(v).Error; err != nil {
		t.Fatal(err)
	}
}

// as sends a request as tenant ts.
func (f *devSecFixture) as(t *testing.T, ts devSecTenant, method, path, body string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-Tenant", strconv.Itoa(int(ts.tenant.ID)))
	return f.send(t, req)
}

func (f *devSecFixture) send(t *testing.T, req *http.Request) (int, string) {
	t.Helper()
	resp, err := f.app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

func (f *devSecFixture) fetch(t *testing.T, path string) (int, string) {
	t.Helper()
	return f.send(t, httptest.NewRequest("GET", path, nil))
}

func (f *devSecFixture) count(t *testing.T, model interface{}, where string, args ...interface{}) int64 {
	t.Helper()
	var n int64
	if err := f.db.Model(model).Where(where, args...).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

// A nested user, template or extension in a device is not saved: a tenant
// admin could otherwise insert a system admin.
func TestCreateDeviceIgnoresNestedRows(t *testing.T) {
	f := newDevSecFixture(t)
	body := fmt.Sprintf(`{"mac":"00:15:65:aa:00:01",
		"user":{"username":"evil","email":"evil@example.test","role":"system_admin"},
		"template":{"name":"evil tmpl","config_template":"x","config_type":"cfg"},
		"lines":[{"line_number":1,"extension_id":%d,
			"extension":{"tenant_id":%d,"extension":"666","password":"stolen"}}]}`, f.a.ext.ID, f.b.tenant.ID)
	code, resp := f.as(t, f.a, "POST", "/t/devices", body)
	if code != 200 {
		t.Fatalf("create: %d %s", code, resp)
	}
	if n := f.count(t, &models.User{}, "username = ? OR role = ?", "evil", models.RoleSystemAdmin); n != 0 {
		t.Errorf("nested user saved (%d rows)", n)
	}
	if n := f.count(t, &models.DeviceTemplate{}, "name = ?", "evil tmpl"); n != 0 {
		t.Errorf("nested template saved")
	}
	if n := f.count(t, &models.Extension{}, "extension = ?", "666"); n != 0 {
		t.Errorf("nested extension saved")
	}
	var dev models.Device
	if err := f.db.Preload("Lines").Where("mac = ?", "001565aa0001").First(&dev).Error; err != nil {
		t.Fatal(err)
	}
	if dev.TenantID != f.a.tenant.ID || dev.UserID != nil || len(dev.Lines) != 1 || *dev.Lines[0].ExtensionID != f.a.ext.ID {
		t.Errorf("device saved wrong: tenant %d user %v lines %+v", dev.TenantID, dev.UserID, dev.Lines)
	}
}

// A device can't point at another tenant's extension, user, template,
// profile or location; nothing is created.
func TestCreateDeviceRefusesForeignIDs(t *testing.T) {
	f := newDevSecFixture(t)
	b := f.b
	for name, extra := range map[string]string{
		"line":     fmt.Sprintf(`"lines":[{"line_number":1,"extension_id":%d}]`, b.ext.ID),
		"user":     fmt.Sprintf(`"user_id":%d`, b.user.ID),
		"template": fmt.Sprintf(`"template_id":%d`, b.template.ID),
		"profile":  fmt.Sprintf(`"profile_id":%d`, b.profile.ID),
		"location": fmt.Sprintf(`"location_id":%d`, b.location.ID),
	} {
		code, resp := f.as(t, f.a, "POST", "/t/devices", `{"mac":"001565bb0001",`+extra+`}`)
		if code != 400 {
			t.Errorf("%s: status %d %s", name, code, resp)
		}
		if n := f.count(t, &models.Device{}, "mac = ?", "001565bb0001"); n != 0 {
			t.Errorf("%s: device created", name)
		}
	}
	// System templates are usable.
	var sys models.DeviceTemplate
	f.db.Where("tenant_id IS NULL").First(&sys)
	if code, resp := f.as(t, f.a, "POST", "/t/devices", fmt.Sprintf(`{"mac":"001565bb0002","template_id":%d}`, sys.ID)); code != 200 {
		t.Errorf("system template refused: %d %s", code, resp)
	}
}

func TestUpdateDeviceRefusesForeignIDs(t *testing.T) {
	f := newDevSecFixture(t)
	path := fmt.Sprintf("/t/devices/%d", f.a.device.ID)
	for name, body := range map[string]string{
		"user":     fmt.Sprintf(`{"name":"x","user_id":%d}`, f.b.user.ID),
		"template": fmt.Sprintf(`{"name":"x","template_id":%d}`, f.b.template.ID),
		"location": fmt.Sprintf(`{"name":"x","location_id":%d}`, f.b.location.ID),
	} {
		if code, resp := f.as(t, f.a, "PUT", path, body); code != 400 {
			t.Errorf("%s: status %d %s", name, code, resp)
		}
	}
	var dev models.Device
	f.db.First(&dev, f.a.device.ID)
	if dev.Name == "x" || dev.UserID != nil || dev.LocationID != nil {
		t.Errorf("refused update changed the device: %+v", dev)
	}
	if code, _ := f.as(t, f.a, "POST", path+"/assign-user", fmt.Sprintf(`{"user_id":%d}`, f.b.user.ID)); code != 404 {
		t.Errorf("assign foreign user: status %d", code)
	}
	if code, _ := f.as(t, f.a, "POST", path+"/assign-user", fmt.Sprintf(`{"user_id":%d}`, f.a.user.ID)); code != 200 {
		t.Errorf("assign own user: status %d", code)
	}
}

// Lines can't point at another tenant's extension, and a nested extension
// is not saved.
func TestUpdateDeviceLinesForeignAndNested(t *testing.T) {
	f := newDevSecFixture(t)
	path := fmt.Sprintf("/t/devices/%d/lines", f.a.device.ID)
	if code, _ := f.as(t, f.a, "PUT", path, fmt.Sprintf(`[{"line_number":1,"extension_id":%d}]`, f.b.ext.ID)); code != 400 {
		t.Errorf("foreign extension: status %d", code)
	}
	body := fmt.Sprintf(`[{"line_number":1,"extension_id":%d,
		"extension":{"id":%d,"tenant_id":%d,"extension":"666","password":"stolen"}}]`, f.a.ext.ID, f.a.ext.ID+100, f.b.tenant.ID)
	if code, resp := f.as(t, f.a, "PUT", path, body); code != 200 {
		t.Fatalf("own extension: %d %s", code, resp)
	}
	if n := f.count(t, &models.Extension{}, "extension = ?", "666"); n != 0 {
		t.Errorf("nested extension saved")
	}
}

func TestDeviceProfileRefusesNestedAndForeign(t *testing.T) {
	f := newDevSecFixture(t)
	code, resp := f.as(t, f.a, "POST", "/t/device-profiles",
		`{"name":"P","template":{"name":"evil tmpl","config_template":"x"},"firmware":{"manufacturer":"x","version":"1","file_path":"/etc/passwd"}}`)
	if code != 200 {
		t.Fatalf("create: %d %s", code, resp)
	}
	if n := f.count(t, &models.DeviceTemplate{}, "name = ?", "evil tmpl"); n != 0 {
		t.Errorf("nested template saved")
	}
	if n := f.count(t, &models.Firmware{}, "1 = 1"); n != 0 {
		t.Errorf("nested firmware saved")
	}
	if code, _ := f.as(t, f.a, "POST", "/t/device-profiles", fmt.Sprintf(`{"name":"Q","template_id":%d}`, f.b.template.ID)); code != 400 {
		t.Errorf("foreign template on create: status %d", code)
	}
	if n := f.count(t, &models.DeviceProfile{}, "name = ?", "Q"); n != 0 {
		t.Errorf("refused profile created")
	}
	path := fmt.Sprintf("/t/device-profiles/%d", f.a.profile.ID)
	if code, _ := f.as(t, f.a, "PUT", path, fmt.Sprintf(`{"name":"R","template_id":%d}`, f.b.template.ID)); code != 400 {
		t.Errorf("foreign template on update: status %d", code)
	}
	if code, _ := f.as(t, f.a, "PUT", path, `{"name":"R","firmware_id":12345}`); code != 400 {
		t.Errorf("missing firmware on update: status %d", code)
	}
}

// Deleting another tenant's device is a 404 and leaves its lines.
func TestDeleteDeviceOtherTenant(t *testing.T) {
	f := newDevSecFixture(t)
	if code, _ := f.as(t, f.a, "DELETE", fmt.Sprintf("/t/devices/%d", f.b.device.ID), ""); code != 404 {
		t.Errorf("status %d", code)
	}
	if n := f.count(t, &models.DeviceLine{}, "device_id = ?", f.b.device.ID); n != 1 {
		t.Errorf("tenant B's lines: %d left", n)
	}
	if n := f.count(t, &models.Device{}, "id = ?", f.b.device.ID); n != 1 {
		t.Errorf("tenant B's device deleted")
	}
	if code, _ := f.as(t, f.a, "DELETE", fmt.Sprintf("/t/devices/%d", f.a.device.ID), ""); code != 200 {
		t.Errorf("own delete: status %d", code)
	}
	if n := f.count(t, &models.DeviceLine{}, "device_id = ?", f.a.device.ID); n != 0 {
		t.Errorf("own lines left: %d", n)
	}
}

// Unknown tenant, wrong secret, provisioning off, unknown MAC and a
// disabled device all get the same answer.
func TestProvisionUniformRefusal(t *testing.T) {
	f := newDevSecFixture(t)
	a := f.a
	url := func(tenant, secret, mac string) string {
		return "/provision/" + tenant + "/" + secret + "/" + mac + ".cfg"
	}
	good := url(a.tenant.UUID.String(), a.secret, a.device.MAC)
	if code, body := f.fetch(t, good); code != 200 || !strings.Contains(body, "sip-pass-1") {
		t.Fatalf("own device: %d %.200s", code, body)
	}

	refusals := map[string]func() string{
		"unknown tenant": func() string { return url("00000000-0000-0000-0000-000000000000", a.secret, a.device.MAC) },
		"wrong secret":   func() string { return url(a.tenant.UUID.String(), "nope", a.device.MAC) },
		"unknown MAC":    func() string { return url(a.tenant.UUID.String(), a.secret, "001565ffffff") },
		"other tenant's MAC": func() string {
			return url(a.tenant.UUID.String(), a.secret, f.b.device.MAC)
		},
		"disabled device": func() string {
			f.db.Model(&models.Device{}).Where("id = ?", a.device.ID).Update("enabled", false)
			return good
		},
		"provisioning off": func() string {
			f.db.Model(&models.Device{}).Where("id = ?", a.device.ID).Update("enabled", true)
			f.db.Model(&models.Tenant{}).Where("id = ?", a.tenant.ID).Update("provisioning_enabled", false)
			return good
		},
	}
	for _, name := range []string{"unknown tenant", "wrong secret", "unknown MAC", "other tenant's MAC", "disabled device", "provisioning off"} {
		code, body := f.fetch(t, refusals[name]())
		if code != 404 || body != "Not found" {
			t.Errorf("%s: %d %q", name, code, body)
		}
	}
}

// An address refused too often is turned away, even for a real MAC.
func TestProvisionLimit(t *testing.T) {
	f := newDevSecFixture(t)
	a := f.a
	base := "/provision/" + a.tenant.UUID.String() + "/" + a.secret + "/"
	for i := 0; i < 50; i++ {
		if code, _ := f.fetch(t, base+fmt.Sprintf("001565%06x.cfg", 0x100000+i)); code != 404 {
			t.Fatalf("refusal %d: status %d", i, code)
		}
	}
	code, body := f.fetch(t, base+a.device.MAC+".cfg")
	if code != 429 || strings.Contains(body, "sip-pass") {
		t.Errorf("after 50 refusals: %d %.100s", code, body)
	}
}
