package handlers

import (
	"encoding/json"
	"fmt"
	"io"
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

type provFixture struct {
	db     *gorm.DB
	app    *fiber.App
	tenant models.Tenant
	secret string
}

func newProvFixture(t *testing.T) *provFixture {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.TenantProfile{}, &models.Tenant{}, &models.Extension{},
		&models.Device{}, &models.DeviceLine{}, &models.DeviceProfile{},
		&models.DeviceTemplate{}, &models.DeviceTemplateSource{}); err != nil {
		t.Fatal(err)
	}
	if err := models.SeedSystemDeviceTemplates(db); err != nil {
		t.Fatal(err)
	}

	secret := "test-provisioning-secret"
	tenant := models.Tenant{Name: "Acme", Domain: "acme.example.test", ProvisioningSecret: secret, ProvisioningEnabled: true}
	if err := db.Create(&tenant).Error; err != nil {
		t.Fatal(err)
	}

	h := &Handler{DB: db}
	app := fiber.New()
	app.Get("/provision/:tenant/:secret/:mac", h.GetDeviceConfigSecure)
	api := app.Group("/t", func(c *fiber.Ctx) error {
		tid, _ := strconv.Atoi(c.Get("X-Test-Tenant"))
		c.Locals("claims", &middleware.Claims{UserID: 1})
		c.Locals("role", models.RoleTenantAdmin)
		c.Locals("tenant_id", uint(tid))
		return c.Next()
	})
	api.Get("/device-templates", h.ListDeviceTemplates)
	api.Post("/device-templates", h.CreateDeviceTemplate)
	api.Get("/device-templates/:id", h.GetDeviceTemplate)
	api.Put("/device-templates/:id", h.UpdateDeviceTemplate)
	api.Get("/device-templates/:id/diff", h.DiffDeviceTemplate)
	return &provFixture{db: db, app: app, tenant: tenant, secret: secret}
}

func (f *provFixture) do(t *testing.T, method, path, body string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-Tenant", strconv.Itoa(int(f.tenant.ID)))
	resp, err := f.app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

func (f *provFixture) systemTemplate(t *testing.T, key string) models.DeviceTemplate {
	t.Helper()
	var tm models.DeviceTemplate
	if err := f.db.Where("source_key = ? AND tenant_id IS NULL", key).First(&tm).Error; err != nil {
		t.Fatalf("seeded template %s: %v", key, err)
	}
	return tm
}

func (f *provFixture) addDevice(t *testing.T, mac, manufacturer string, templateID uint) {
	t.Helper()
	ext := models.Extension{TenantID: f.tenant.ID, Extension: "1001", Password: "ext-pass-1001", EffectiveCallerIDName: "Alice"}
	if err := f.db.Create(&ext).Error; err != nil {
		t.Fatal(err)
	}
	dev := models.Device{TenantID: f.tenant.ID, MAC: mac, Manufacturer: manufacturer, TemplateID: &templateID, Enabled: true}
	if err := f.db.Create(&dev).Error; err != nil {
		t.Fatal(err)
	}
	line := models.DeviceLine{DeviceID: dev.ID, LineNumber: 1, ExtensionID: &ext.ID, LineType: "line", Enabled: true}
	if err := f.db.Create(&line).Error; err != nil {
		t.Fatal(err)
	}
}

// A phone fetching its config by MAC gets the seeded template rendered with
// its SIP credentials and the tenant domain as server.
func TestProvisionSeededTemplate(t *testing.T) {
	f := newProvFixture(t)
	yealink := f.systemTemplate(t, "fusionpbx/yealink/t54w")
	f.addDevice(t, "001565aabbcc", "Yealink", yealink.ID)

	code, body := f.do(t, "GET", "/provision/"+f.tenant.UUID.String()+"/"+f.secret+"/001565aabbcc.cfg", "")
	if code != 200 {
		t.Fatalf("status %d: %.200s", code, body)
	}
	for _, want := range []string{
		"#!version:1.0.0.1",
		"account.1.enable = 1",
		"account.1.auth_name = 1001",
		"account.1.password = ext-pass-1001",
		"account.1.user_name = 1001@acme.example.test",
		"account.1.sip_server.1.address = acme.example.test",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("config lacks %q", want)
		}
	}
}

// Grandstream asks for cfg<MAC>.xml; the MAC is found inside the name.
func TestProvisionGrandstreamFileName(t *testing.T) {
	f := newProvFixture(t)
	gs := f.systemTemplate(t, "fusionpbx/grandstream/gxp21xx")
	f.addDevice(t, "000b82112233", "Grandstream", gs.ID)

	code, body := f.do(t, "GET", "/provision/"+f.tenant.UUID.String()+"/"+f.secret+"/cfg000b82112233.xml", "")
	if code != 200 {
		t.Fatalf("status %d: %.200s", code, body)
	}
	for _, want := range []string{"<P35>1001</P35>", "<P34>ext-pass-1001</P34>", "<P47>acme.example.test</P47>"} {
		if !strings.Contains(body, want) {
			t.Errorf("config lacks %q", want)
		}
	}
	if code, _ := f.do(t, "GET", "/provision/"+f.tenant.UUID.String()+"/wrong/cfg000b82112233.xml", ""); code != 403 {
		t.Errorf("wrong secret: status %d", code)
	}
}

type diffResp struct {
	Data struct {
		Against string `json:"against"`
		Diff    struct {
			Added     int    `json:"added"`
			Removed   int    `json:"removed"`
			Identical bool   `json:"identical"`
			Unified   string `json:"unified"`
		} `json:"diff"`
		Source struct {
			Key            string   `json:"key"`
			UpstreamCommit string   `json:"upstream_commit"`
			UpstreamPaths  []string `json:"upstream_paths"`
			License        string   `json:"license"`
		} `json:"source"`
	} `json:"data"`
}

func TestDeviceTemplateCopyAndDiff(t *testing.T) {
	f := newProvFixture(t)
	sys := f.systemTemplate(t, "fusionpbx/polycom/vvx450")

	// System templates are read-only for tenants.
	if code, _ := f.do(t, "PUT", fmt.Sprintf("/t/device-templates/%d", sys.ID), `{"name":"x"}`); code != 403 {
		t.Errorf("editing a system template: status %d", code)
	}

	// Copy, then edit the copy.
	code, body := f.do(t, "POST", "/t/device-templates", fmt.Sprintf(`{"clone_from_id": %d, "name": "Sales VVX"}`, sys.ID))
	if code != 201 {
		t.Fatalf("copy: status %d %s", code, body)
	}
	var created struct {
		Data models.DeviceTemplate `json:"data"`
	}
	json.Unmarshal([]byte(body), &created)
	if created.Data.SourceKey != sys.SourceKey || created.Data.ParentID == nil {
		t.Fatalf("copy lost its origin: %+v", created.Data)
	}
	id := created.Data.ID

	var r diffResp
	_, body = f.do(t, "GET", fmt.Sprintf("/t/device-templates/%d/diff", id), "")
	json.Unmarshal([]byte(body), &r)
	if !r.Data.Diff.Identical {
		t.Errorf("fresh copy should equal the original")
	}

	edited := strings.Replace(sys.ConfigTemplate, "<PHONE>", "<PHONE>\n<!-- sales -->", 1)
	payload, _ := json.Marshal(map[string]string{"config_template": edited})
	if code, body := f.do(t, "PUT", fmt.Sprintf("/t/device-templates/%d", id), string(payload)); code != 200 {
		t.Fatalf("update: %d %s", code, body)
	}
	// A template that does not parse is rejected.
	if code, _ := f.do(t, "PUT", fmt.Sprintf("/t/device-templates/%d", id), `{"config_template":"{{if}}"}`); code != 400 {
		t.Errorf("broken template accepted: %d", code)
	}

	r = diffResp{}
	_, body = f.do(t, "GET", fmt.Sprintf("/t/device-templates/%d/diff?against=original", id), "")
	json.Unmarshal([]byte(body), &r)
	if r.Data.Diff.Added != 1 || r.Data.Diff.Removed != 0 || !strings.Contains(r.Data.Diff.Unified, "+<!-- sales -->") {
		t.Errorf("original diff = %+v", r.Data.Diff)
	}
	if r.Data.Source.UpstreamCommit == "" || r.Data.Source.License != "MPL-1.1" {
		t.Errorf("source metadata missing: %+v", r.Data.Source)
	}

	r = diffResp{}
	_, body = f.do(t, "GET", fmt.Sprintf("/t/device-templates/%d/diff?against=upstream", id), "")
	json.Unmarshal([]byte(body), &r)
	if r.Data.Diff.Identical || !strings.Contains(r.Data.Diff.Unified, "-\t{foreach $lines as $row}") {
		t.Errorf("upstream diff should show the Smarty source being replaced; got %.300s", r.Data.Diff.Unified)
	}

	r = diffResp{}
	_, body = f.do(t, "GET", fmt.Sprintf("/t/device-templates/%d/diff?against=parent", id), "")
	json.Unmarshal([]byte(body), &r)
	if r.Data.Diff.Added != 1 {
		t.Errorf("parent diff = %+v", r.Data.Diff)
	}

	// The list marks the copy as modified.
	_, body = f.do(t, "GET", "/t/device-templates", "")
	var list struct {
		Data []models.DeviceTemplate `json:"data"`
	}
	json.Unmarshal([]byte(body), &list)
	found := false
	for _, tm := range list.Data {
		if tm.ID == id {
			found = true
			if !tm.Modified {
				t.Errorf("edited copy not marked modified")
			}
		}
	}
	if !found {
		t.Errorf("copy missing from list")
	}
}

// With no template set, a device gets the seeded template for its
// manufacturer/model (case-insensitive) and never another tenant's.
func TestProvisionFallbackByModel(t *testing.T) {
	f := newProvFixture(t)
	other := uint(999)
	foreign := models.DeviceTemplate{TenantID: &other, Name: "Other tenant", Manufacturer: "Yealink", Model: "T54W",
		ConfigTemplate: "FOREIGN {{$.MAC}}", ConfigType: "cfg", Enabled: true}
	if err := f.db.Create(&foreign).Error; err != nil {
		t.Fatal(err)
	}
	ext := models.Extension{TenantID: f.tenant.ID, Extension: "1001", Password: "ext-pass-1001"}
	f.db.Create(&ext)
	dev := models.Device{TenantID: f.tenant.ID, MAC: "001565ddeeff", Manufacturer: "yealink", Model: "t54w", Enabled: true}
	f.db.Create(&dev)
	f.db.Create(&models.DeviceLine{DeviceID: dev.ID, LineNumber: 1, ExtensionID: &ext.ID, LineType: "line", Enabled: true})

	code, body := f.do(t, "GET", "/provision/"+f.tenant.UUID.String()+"/"+f.secret+"/001565ddeeff.cfg", "")
	if code != 200 {
		t.Fatalf("status %d: %.200s", code, body)
	}
	if strings.Contains(body, "FOREIGN") || !strings.Contains(body, "account.1.auth_name = 1001") {
		t.Errorf("wrong template used: %.200s", body)
	}
}
