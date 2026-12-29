package handlers

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newTestDB(t *testing.T, models ...interface{}) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	// SQLite keeps times as text and compares them as text, so stamp
	// them in UTC: a local offset sorts wrong against UTC bounds
	// (Postgres compares instants and doesn't need this).
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Discard, NowFunc: func() time.Time { return time.Now().UTC() }})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(models...); err != nil {
		t.Fatal(err)
	}
	return db
}

func tenantApp(tenantID uint) *fiber.App {
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		c.Locals("claims", &middleware.Claims{UserID: 1})
		c.Locals("role", models.RoleTenantAdmin)
		c.Locals("tenant_id", tenantID)
		return c.Next()
	})
	return app
}

func doJSON(t *testing.T, app *fiber.App, method, path, body string) (int, []byte) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

// The voicemail routes are keyed by mailbox number (/boxes/:ext); the
// handlers used to read a numeric :id param that the route never set, so
// get/update/delete never found the box. The admin list also names each
// box's owner, and a PIN sent as "pin" is stored (Password is hidden from
// JSON, so plain body binding dropped it).
func TestVoicemailBoxesByExtension(t *testing.T) {
	db := newTestDB(t, &models.TenantProfile{}, &models.Tenant{}, &models.Extension{}, &models.VoicemailBox{}, &models.VoicemailMessage{}, &models.SettingValue{}, &models.OnCallList{}, &models.OnCallAlert{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test"})
	db.Create(&models.Tenant{ID: 2, Name: "U", Domain: "u.test"})
	db.Create(&models.Extension{TenantID: 1, Extension: "101", DirectoryFirstName: "Ada", DirectoryLastName: "Lovelace"})
	// Same number in another tenant must never be touched.
	db.Create(&models.VoicemailBox{TenantID: 2, Extension: "101", Email: "other@u.test"})

	h := &Handler{DB: db}
	app := tenantApp(1)
	app.Get("/boxes", h.ListVoicemailBoxes)
	app.Post("/boxes", h.CreateVoicemailBox)
	app.Get("/boxes/:ext", h.GetVoicemailBox)
	app.Put("/boxes/:ext", h.UpdateVoicemailBox)
	app.Delete("/boxes/:ext", h.DeleteVoicemailBox)

	if st, raw := doJSON(t, app, "POST", "/boxes", `{"extension":"101","email":"ada@t.test","pin":"1234","max_messages":20}`); st != 201 {
		t.Fatalf("create: %d %s", st, raw)
	}
	if st, _ := doJSON(t, app, "POST", "/boxes", `{"extension":"101"}`); st != 409 {
		t.Fatalf("duplicate create: %d, want 409", st)
	}
	if st, _ := doJSON(t, app, "POST", "/boxes", `{"extension":"102","pin":"12a4"}`); st != 400 {
		t.Fatalf("non-digit pin: %d, want 400", st)
	}
	if st, raw := doJSON(t, app, "POST", "/boxes", `{"extension":"103","enabled":false,"attach_file":false}`); st != 201 {
		t.Fatalf("create disabled: %d %s", st, raw)
	}
	var off models.VoicemailBox
	db.Where("tenant_id = 1 AND extension = ?", "103").First(&off)
	if off.Enabled || off.AttachFile == nil || *off.AttachFile {
		t.Fatalf("explicit false switches ignored: %+v", off)
	}
	db.Unscoped().Delete(&off)

	var box models.VoicemailBox
	db.Where("tenant_id = 1 AND extension = ?", "101").First(&box)
	if box.Password != "1234" || box.ExtensionID == 0 || box.MaxMessages == nil || *box.MaxMessages != 20 {
		t.Fatalf("created box = %+v", box)
	}

	st, raw := doJSON(t, app, "GET", "/boxes", "")
	if st != 200 {
		t.Fatalf("list: %d %s", st, raw)
	}
	var list struct {
		Data []map[string]interface{} `json:"data"`
	}
	json.Unmarshal(raw, &list)
	if len(list.Data) != 1 || list.Data[0]["owner_name"] != "Ada Lovelace" || list.Data[0]["has_pin"] != true {
		t.Fatalf("list = %s", raw)
	}
	if strings.Contains(string(raw), "1234") {
		t.Fatalf("PIN leaked in list: %s", raw)
	}

	if st, raw := doJSON(t, app, "GET", "/boxes/101", ""); st != 200 {
		t.Fatalf("get: %d %s", st, raw)
	}

	// Blank pin keeps the current one; the number is not renamed.
	if st, raw := doJSON(t, app, "PUT", "/boxes/101", `{"extension":"999","email":"new@t.test","pin":""}`); st != 200 {
		t.Fatalf("update: %d %s", st, raw)
	}
	db.First(&box, box.ID)
	if box.Email != "new@t.test" || box.Password != "1234" || box.Extension != "101" {
		t.Fatalf("updated box = %+v", box)
	}
	doJSON(t, app, "PUT", "/boxes/101", `{"pin":"9876"}`)
	db.First(&box, box.ID)
	if box.Password != "9876" {
		t.Fatalf("pin not changed: %q", box.Password)
	}

	if st, _ := doJSON(t, app, "DELETE", "/boxes/555", ""); st != 404 {
		t.Fatalf("delete missing: %d, want 404", st)
	}
	if st, raw := doJSON(t, app, "DELETE", "/boxes/101", ""); st != 200 {
		t.Fatalf("delete: %d %s", st, raw)
	}
	var n int64
	db.Model(&models.VoicemailBox{}).Where("tenant_id = 1").Count(&n)
	if n != 0 {
		t.Fatalf("tenant 1 boxes after delete = %d", n)
	}
	db.Model(&models.VoicemailBox{}).Where("tenant_id = 2").Count(&n)
	if n != 1 {
		t.Fatalf("other tenant's box touched: %d", n)
	}
}
