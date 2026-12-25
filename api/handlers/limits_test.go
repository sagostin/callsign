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
	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Tenants in the limits fixture.
const (
	tenantCapped    uint = 1 // profile with every limit at 1
	tenantUnlimited uint = 2 // profile with every limit at -1
	tenantNoProfile uint = 3 // no profile
)

type limitsFixture struct {
	db  *gorm.DB
	app *fiber.App
}

// newLimitsFixture builds a handler on an in-memory DB. Requests act as
// the tenant in the X-Test-Tenant header.
func newLimitsFixture(t *testing.T) *limitsFixture {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.TenantProfile{}, &models.Tenant{}, &models.User{},
		&models.Extension{}, &models.VoicemailBox{}, &models.Device{}, &models.DeviceLine{},
		&models.Queue{}, &models.QueueAgent{}, &models.RingGroup{}, &models.RingGroupDestination{},
		&models.Conference{}, &models.IVRMenu{}, &models.FaxBox{}); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(models.NumberModels()...); err != nil {
		t.Fatal(err)
	}

	capped := models.TenantProfile{Name: "Capped", MaxExtensions: 1, MaxDevices: 1, MaxQueues: 1,
		MaxConferences: 1, MaxRingGroups: 1, MaxIVRMenus: 1, MaxVoicemailBoxes: 1, MaxFaxServers: 1, MaxUsers: 1}
	unlimited := models.TenantProfile{Name: "Unlimited"} // zero values take the -1 column default
	for _, p := range []*models.TenantProfile{&capped, &unlimited} {
		if err := db.Create(p).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, tn := range []models.Tenant{
		{ID: tenantCapped, Name: "Capped", Domain: "capped.test", ProfileID: &capped.ID},
		{ID: tenantUnlimited, Name: "Unlimited", Domain: "unlimited.test", ProfileID: &unlimited.ID},
		{ID: tenantNoProfile, Name: "None", Domain: "none.test"},
	} {
		if err := db.Create(&tn).Error; err != nil {
			t.Fatal(err)
		}
	}

	h := &Handler{DB: db}
	fh := &FaxHandler{Handler: h}
	ch := &ConferenceHandler{DB: db}
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		tid, _ := strconv.Atoi(c.Get("X-Test-Tenant"))
		c.Locals("claims", &middleware.Claims{UserID: 1, Role: models.RoleTenantAdmin})
		c.Locals("role", models.RoleTenantAdmin)
		c.Locals("tenant_id", uint(tid))
		return c.Next()
	})
	app.Post("/extensions", h.CreateExtension)
	app.Post("/voicemail", h.CreateVoicemailBox)
	app.Post("/devices", h.CreateDevice)
	app.Post("/queues", h.CreateQueue)
	app.Post("/ring-groups", h.CreateRingGroup)
	app.Post("/ivr", h.CreateIVRMenu)
	app.Post("/conferences", h.CreateConference)
	app.Post("/conference-rooms", ch.CreateConference)
	app.Post("/fax", fh.CreateFaxBox)
	app.Post("/users", h.CreateUser)
	app.Get("/usage", h.GetTenantUsage)
	return &limitsFixture{db: db, app: app}
}

func (f *limitsFixture) do(t *testing.T, tenant uint, method, path, body string) (int, []byte) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-Tenant", strconv.Itoa(int(tenant)))
	resp, err := f.app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

func (f *limitsFixture) count(t *testing.T, model interface{}, tenant uint) int64 {
	t.Helper()
	var n int64
	if err := f.db.Model(model).Where("tenant_id = ?", tenant).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

// seed gives tenant one existing row of every limited resource.
func (f *limitsFixture) seed(t *testing.T, tenant uint) {
	t.Helper()
	tag := strconv.Itoa(int(tenant))
	rows := []interface{}{
		&models.Extension{TenantID: tenant, Extension: "9" + tag},
		&models.VoicemailBox{TenantID: tenant, Extension: "9" + tag},
		&models.Device{TenantID: tenant, UUID: uuid.New(), MAC: "seed" + tag},
		&models.Queue{TenantID: tenant, Name: "seed"},
		&models.RingGroup{TenantID: tenant, Name: "seed"},
		&models.IVRMenu{TenantID: tenant, Name: "seed"},
		&models.Conference{TenantID: tenant, Name: "seed"},
		&models.FaxBox{TenantID: tenant, Name: "seed", DID: "555" + tag},
		&models.User{TenantID: &tenant, Username: "seed" + tag, Email: "seed" + tag + "@x.test", Password: "x"},
	}
	for _, r := range rows {
		if err := f.db.Create(r).Error; err != nil {
			t.Fatalf("seed %T: %v", r, err)
		}
	}
}

type limitCase struct {
	resource models.LimitResource
	path     string
	body     string
	model    interface{}
}

var limitCases = []limitCase{
	{models.LimitExtensions, "/extensions", `{"extension":"1001"}`, &models.Extension{}},
	{models.LimitVoicemailBoxes, "/voicemail", `{"extension":"1001"}`, &models.VoicemailBox{}},
	{models.LimitDevices, "/devices", `{"mac":"00:11:22:33:44:55"}`, &models.Device{}},
	{models.LimitQueues, "/queues", `{"name":"Support"}`, &models.Queue{}},
	{models.LimitRingGroups, "/ring-groups", `{"name":"Sales"}`, &models.RingGroup{}},
	{models.LimitIVRMenus, "/ivr", `{"name":"Main"}`, &models.IVRMenu{}},
	{models.LimitConferences, "/conferences", `{"name":"Room"}`, &models.Conference{}},
	{models.LimitConferences, "/conference-rooms", `{"name":"Room"}`, &models.Conference{}},
	{models.LimitFaxServers, "/fax", `{"name":"Fax","did":"5550001"}`, &models.FaxBox{}},
	{models.LimitUsers, "/users", `{"username":"bob","email":"bob@x.test","password":"password123","role":"user"}`, &models.User{}},
}

func TestPlanLimitBlocksCreate(t *testing.T) {
	f := newLimitsFixture(t)
	f.seed(t, tenantCapped)

	for _, tc := range limitCases {
		t.Run(tc.path, func(t *testing.T) {
			before := f.count(t, tc.model, tenantCapped)
			status, raw := f.do(t, tenantCapped, "POST", tc.path, tc.body)
			if status != 403 {
				t.Fatalf("status %d, want 403: %s", status, raw)
			}
			var got struct {
				Error    string `json:"error"`
				Code     string `json:"code"`
				Resource string `json:"resource"`
				Limit    int    `json:"limit"`
			}
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			if got.Code != "limit_reached" || got.Resource != string(tc.resource) || got.Limit != 1 || !strings.HasPrefix(got.Error, "Your plan allows 1 ") {
				t.Fatalf("body = %+v", got)
			}
			if after := f.count(t, tc.model, tenantCapped); after != before {
				t.Fatalf("rows %d -> %d; nothing should be created", before, after)
			}
		})
	}
}

func TestPlanLimitUnlimitedAndNoProfile(t *testing.T) {
	f := newLimitsFixture(t)
	// Fax creation reloads the fax manager, which this fixture lacks; it is
	// covered at the model level below.
	for _, tenant := range []uint{tenantUnlimited, tenantNoProfile} {
		f.seed(t, tenant)
		for i, tc := range limitCases {
			if tc.resource == models.LimitFaxServers {
				continue
			}
			body := tc.body
			switch tc.resource { // keep globally unique fields unique
			case models.LimitDevices:
				body = fmt.Sprintf(`{"mac":"00:11:22:33:44:%02d"}`, tenant)
			case models.LimitUsers:
				body = fmt.Sprintf(`{"username":"bob%d","email":"bob%d@x.test","password":"password123","role":"user"}`, tenant, tenant)
			case models.LimitExtensions, models.LimitVoicemailBoxes:
				body = fmt.Sprintf(`{"extension":"1%03d"}`, i)
			}
			status, raw := f.do(t, tenant, "POST", tc.path, body)
			if status >= 300 {
				t.Fatalf("tenant %d %s: status %d: %s", tenant, tc.path, status, raw)
			}
		}
		for _, r := range []models.LimitResource{models.LimitExtensions, models.LimitFaxServers} {
			if err := models.CheckTenantLimit(f.db, tenant, r, 1000); err != nil {
				t.Fatalf("tenant %d %s: %v", tenant, r, err)
			}
		}
	}
}

func TestExtensionCreatedWithoutMailboxAtBoxLimit(t *testing.T) {
	f := newLimitsFixture(t)
	if err := f.db.Model(&models.TenantProfile{}).Where("name = ?", "Capped").
		Update("max_extensions", 5).Error; err != nil {
		t.Fatal(err)
	}
	f.db.Create(&models.VoicemailBox{TenantID: tenantCapped, Extension: "100"})

	status, raw := f.do(t, tenantCapped, "POST", "/extensions", `{"extension":"1001"}`)
	if status != 201 {
		t.Fatalf("status %d: %s", status, raw)
	}
	if n := f.count(t, &models.Extension{}, tenantCapped); n != 1 {
		t.Fatalf("extensions = %d, want 1", n)
	}
	if n := f.count(t, &models.VoicemailBox{}, tenantCapped); n != 1 {
		t.Fatalf("voicemail boxes = %d, want 1 (none auto-created)", n)
	}
}

func TestPlanLimitCountsPerTenantIgnoringDeleted(t *testing.T) {
	f := newLimitsFixture(t)
	if err := f.db.Model(&models.TenantProfile{}).Where("name = ?", "Capped").
		Update("max_extensions", 2).Error; err != nil {
		t.Fatal(err)
	}
	// Another tenant's extensions don't count.
	for i := 0; i < 5; i++ {
		f.db.Create(&models.Extension{TenantID: tenantUnlimited, Extension: fmt.Sprintf("20%d", i)})
	}
	// Soft-deleted extensions don't count.
	for i := 0; i < 3; i++ {
		ext := models.Extension{TenantID: tenantCapped, Extension: fmt.Sprintf("30%d", i)}
		f.db.Create(&ext)
		f.db.Delete(&ext)
	}
	f.db.Create(&models.Extension{TenantID: tenantCapped, Extension: "100"})

	if err := models.CheckTenantLimit(f.db, tenantCapped, models.LimitExtensions, 1); err != nil {
		t.Fatalf("one more extension should fit: %v", err)
	}
	err := models.CheckTenantLimit(f.db, tenantCapped, models.LimitExtensions, 2)
	le, ok := models.AsLimitError(err)
	if !ok || le.Used != 1 || le.Limit != 2 || le.Error() != "Your plan allows 2 extensions" {
		t.Fatalf("adding 2: err = %v", err)
	}

	status, raw := f.do(t, tenantCapped, "POST", "/extensions", `{"extension":"101"}`)
	if status != 201 {
		t.Fatalf("second extension: status %d: %s", status, raw)
	}
	status, raw = f.do(t, tenantCapped, "POST", "/extensions", `{"extension":"102"}`)
	if status != 403 {
		t.Fatalf("third extension: status %d, want 403: %s", status, raw)
	}

	status, raw = f.do(t, tenantCapped, "GET", "/usage", "")
	if status != 200 {
		t.Fatalf("usage: status %d: %s", status, raw)
	}
	var usage struct {
		Data []models.LimitUsage `json:"data"`
	}
	if err := json.Unmarshal(raw, &usage); err != nil {
		t.Fatal(err)
	}
	if len(usage.Data) != 9 {
		t.Fatalf("usage has %d resources, want 9", len(usage.Data))
	}
	for _, u := range usage.Data {
		if u.Resource == models.LimitExtensions && (u.Used != 2 || u.Limit != 2) {
			t.Fatalf("extensions usage = %+v, want used 2 limit 2", u)
		}
	}

	none, err := models.TenantUsage(f.db, tenantNoProfile)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range none {
		if u.Limit != -1 {
			t.Fatalf("no-profile tenant %s limit = %d, want -1", u.Resource, u.Limit)
		}
	}
}
