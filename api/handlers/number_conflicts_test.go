package handlers

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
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

type numberFixture struct {
	db  *gorm.DB
	app *fiber.App
}

func newNumberFixture(t *testing.T) *numberFixture {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.TenantProfile{}, &models.Tenant{}, &models.VoicemailBox{},
		&models.Device{}, &models.DeviceLine{}); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(models.NumberModels()...); err != nil {
		t.Fatal(err)
	}
	for _, tn := range []models.Tenant{{ID: 1, Name: "One", Domain: "one.test"}, {ID: 2, Name: "Two", Domain: "two.test"}} {
		if err := db.Create(&tn).Error; err != nil {
			t.Fatal(err)
		}
	}

	h := &Handler{DB: db}
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		tid, _ := strconv.Atoi(c.Get("X-Test-Tenant"))
		c.Locals("claims", &middleware.Claims{UserID: 1})
		c.Locals("role", models.RoleTenantAdmin)
		c.Locals("tenant_id", uint(tid))
		return c.Next()
	})
	app.Post("/feature-codes", h.CreateFeatureCode)
	app.Put("/feature-codes/:id", h.UpdateFeatureCode)
	app.Post("/extensions", h.CreateExtension)
	app.Put("/extensions/:ext", h.UpdateExtension)
	app.Post("/ring-groups", h.CreateRingGroup)
	app.Post("/page-groups", h.CreatePageGroup)
	app.Post("/speed-dials", h.CreateSpeedDialGroup)
	app.Get("/dial-codes/check", h.CheckNumber)
	return &numberFixture{db: db, app: app}
}

func (f *numberFixture) do(t *testing.T, tenant uint, method, path, body string) (int, []byte) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-Tenant", strconv.Itoa(int(tenant)))
	resp, err := f.app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

type conflictBody struct {
	Error     string                  `json:"error"`
	Code      string                  `json:"code"`
	Conflicts []models.NumberConflict `json:"conflicts"`
}

func want409(t *testing.T, status int, body []byte, kind, number string) conflictBody {
	t.Helper()
	if status != http.StatusConflict {
		t.Fatalf("status %d, want 409: %s", status, body)
	}
	var cb conflictBody
	if err := json.Unmarshal(body, &cb); err != nil {
		t.Fatal(err)
	}
	if cb.Code != "number_conflict" || len(cb.Conflicts) == 0 || cb.Error != cb.Conflicts[0].Reason {
		t.Fatalf("bad 409 body: %s", body)
	}
	if c := cb.Conflicts[0]; c.Kind != kind || c.Number != number || c.ID == 0 || c.Name == "" {
		t.Fatalf("conflict %+v, want kind %s number %s", c, kind, number)
	}
	return cb
}

func createdID(t *testing.T, status int, body []byte, path string) uint {
	t.Helper()
	if status != http.StatusCreated {
		t.Fatalf("%s: status %d: %s", path, status, body)
	}
	var out struct {
		ID   uint `json:"id"`
		Data struct {
			ID uint `json:"id"`
		} `json:"data"`
	}
	json.Unmarshal(body, &out)
	if out.ID != 0 {
		return out.ID
	}
	return out.Data.ID
}

func TestFeatureCodeNumberConflict409(t *testing.T) {
	f := newNumberFixture(t)
	f.create(t, 1, "/extensions", `{"extension":"1001"}`)
	sd := f.create(t, 1, "/feature-codes", `{"code":"*0","code_regex":"^\\*0(\\d)$","name":"Speed Dial","action":"speed_dial"}`)

	// Literal code shadowed by the speed dial pattern.
	st, b := f.do(t, 1, "POST", "/feature-codes", `{"code":"*05","name":"Five","action":"dnd"}`)
	cb := want409(t, st, b, models.NumberKindFeatureCode, "*05")
	if cb.Conflicts[0].ID != sd || cb.Conflicts[0].Pattern == "" {
		t.Fatalf("conflict should name the speed dial code: %+v", cb.Conflicts[0])
	}
	// A pattern that swallows an extension.
	st, b = f.do(t, 1, "POST", "/feature-codes", `{"code":"*1","code_regex":"^1(\\d{3})$","name":"Thousands","action":"dnd"}`)
	want409(t, st, b, models.NumberKindExtension, "1001")

	// Other tenants are unaffected.
	f.create(t, 2, "/feature-codes", `{"code":"*05","name":"Five","action":"dnd"}`)

	// Updating a code without changing its number doesn't check (and so
	// never trips over itself); moving it onto a taken number does.
	ok := f.create(t, 1, "/feature-codes", `{"code":"*72","name":"CF","action":"call_forward"}`)
	if st, b := f.do(t, 1, "PUT", fmt.Sprintf("/feature-codes/%d", ok), `{"name":"Call Forward"}`); st != http.StatusOK {
		t.Fatalf("rename: %d %s", st, b)
	}
	if st, b := f.do(t, 1, "PUT", fmt.Sprintf("/feature-codes/%d", ok), `{"code":"*72","name":"Call Forward"}`); st != http.StatusOK {
		t.Fatalf("same code: %d %s", st, b)
	}
	st, b = f.do(t, 1, "PUT", fmt.Sprintf("/feature-codes/%d", ok), `{"code":"*07"}`)
	want409(t, st, b, models.NumberKindFeatureCode, "*07")
}

func TestExtensionNumberConflict409(t *testing.T) {
	f := newNumberFixture(t)
	f.create(t, 1, "/feature-codes", `{"code":"*9","code_regex":"^9(\\d{3})$","name":"Outside","action":"dnd"}`)
	f.create(t, 1, "/ring-groups", `{"name":"Sales","extension":"2000"}`)

	st, b := f.do(t, 1, "POST", "/extensions", `{"extension":"9001"}`)
	cb := want409(t, st, b, models.NumberKindFeatureCode, "9001")
	if !strings.Contains(cb.Error, "Outside") {
		t.Fatalf("reason should name the code: %q", cb.Error)
	}
	st, b = f.do(t, 1, "POST", "/extensions", `{"extension":"2000"}`)
	want409(t, st, b, models.NumberKindRingGroup, "2000")

	id := f.create(t, 1, "/extensions", `{"extension":"1001"}`)
	// Same number again on update: excluded as self.
	if st, b := f.do(t, 1, "PUT", fmt.Sprintf("/extensions/%d", id), `{"extension":"1001"}`); st != http.StatusOK {
		t.Fatalf("self update: %d %s", st, b)
	}
	st, b = f.do(t, 1, "PUT", fmt.Sprintf("/extensions/%d", id), `{"extension":"2000"}`)
	want409(t, st, b, models.NumberKindRingGroup, "2000")

	// Other dialable kinds are checked too.
	st, b = f.do(t, 1, "POST", "/page-groups", `{"name":"All","extension":"1001"}`)
	want409(t, st, b, models.NumberKindExtension, "1001")
	f.create(t, 1, "/feature-codes", `{"code":"#9","code_regex":"^#9(\\d{3})$","name":"Hash","action":"dnd"}`)
	st, b = f.do(t, 1, "POST", "/speed-dials", `{"name":"Exec","prefix":"#9","entries":[{"slot":123,"label":"x","destination":"1001"}]}`)
	want409(t, st, b, models.NumberKindFeatureCode, "#9123")
}

func TestCheckNumber(t *testing.T) {
	f := newNumberFixture(t)
	id := f.create(t, 1, "/extensions", `{"extension":"1001"}`)

	get := func(q url.Values) (bool, []models.NumberConflict) {
		t.Helper()
		st, b := f.do(t, 1, "GET", "/dial-codes/check?"+q.Encode(), "")
		if st != http.StatusOK {
			t.Fatalf("status %d: %s", st, b)
		}
		var out struct {
			Available bool                    `json:"available"`
			Conflicts []models.NumberConflict `json:"conflicts"`
		}
		json.Unmarshal(b, &out)
		return out.Available, out.Conflicts
	}
	if ok, c := get(url.Values{"number": {"1001"}}); ok || len(c) != 1 || c[0].Kind != models.NumberKindExtension {
		t.Fatalf("taken number: %v %+v", ok, c)
	}
	if ok, _ := get(url.Values{"number": {"1001"}, "exclude_kind": {"extension"}, "exclude_id": {strconv.Itoa(int(id))}}); !ok {
		t.Fatal("excluded self still reported")
	}
	if ok, c := get(url.Values{"number": {"*1"}, "regex": {`^1(\d{3})$`}}); ok || len(c) != 1 {
		t.Fatalf("pattern: %v %+v", ok, c)
	}
	if ok, _ := get(url.Values{"number": {"1002"}}); !ok {
		t.Fatal("free number reported taken")
	}
	if st, _ := f.do(t, 1, "GET", "/dial-codes/check?number=*1&regex=(", ""); st != http.StatusBadRequest {
		t.Fatalf("bad regex: %d", st)
	}
}

func (f *numberFixture) create(t *testing.T, tenant uint, path, body string) uint {
	t.Helper()
	st, b := f.do(t, tenant, "POST", path, body)
	return createdID(t, st, b, path)
}
