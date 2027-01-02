package handlers

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

func importFixture(t *testing.T) (*gorm.DB, *fiber.App, *Handler) {
	t.Helper()
	db, _ := newIVRFixture(t)
	if err := db.AutoMigrate(&models.ExtensionProfile{}, &models.Location{}, &models.Site{}, &models.Device{}, &models.DeviceLine{},
		&models.DeviceTemplate{}, &models.DeviceTemplateSource{}, &models.VoicemailMessage{}); err != nil {
		t.Fatal(err)
	}
	if err := models.SeedSystemDeviceTemplates(db); err != nil {
		t.Fatal(err)
	}
	for _, v := range []interface{}{
		&models.ExtensionProfile{TenantID: 1, Name: "Sales"},
		&models.ExtensionProfile{TenantID: 2, Name: "Theirs"},
		&models.Location{TenantID: 1, Name: "Head office"},
		&models.Location{TenantID: 1, Name: "Twice"}, &models.Location{TenantID: 1, Name: "twice"},
		&models.Device{TenantID: 2, MAC: "001565000099", Enabled: true},
	} {
		if err := db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	h := &Handler{DB: db}
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		c.Locals("claims", &middleware.Claims{UserID: 1})
		c.Locals("role", models.RoleTenantAdmin)
		c.Locals("tenant_id", uint(1))
		if c.Get("X-No-Phones") != "" {
			c.Locals("admin_access", &models.AdminAccess{})
		}
		return c.Next()
	})
	app.Post("/check", h.CheckExtensionImport)
	app.Post("/import", h.ImportExtensions)
	return db, app, h
}

func sendImport(t *testing.T, app *fiber.App, path, text string, want int) importPlan {
	t.Helper()
	st, resp := ivrRequest(t, app, "POST", path, map[string]string{"secret_text": text})
	if st != want {
		t.Fatalf("%s: %d %s, want %d", path, st, resp, want)
	}
	var out struct{ Data importPlan }
	if err := json.Unmarshal([]byte(resp), &out); err != nil {
		t.Fatal(err)
	}
	return out.Data
}

func countRows(db *gorm.DB) string {
	var e, d, l, b int64
	db.Model(&models.Extension{}).Where("tenant_id = 1").Count(&e)
	db.Model(&models.Device{}).Where("tenant_id = 1").Count(&d)
	db.Model(&models.DeviceLine{}).Count(&l)
	db.Model(&models.VoicemailBox{}).Where("tenant_id = 1").Count(&b)
	return fmt.Sprintf("%d extensions, %d phones, %d lines, %d boxes", e, d, l, b)
}

func TestImportExtensions(t *testing.T) {
	db, app, _ := importFixture(t)
	file := "\ufeffExt;First Name;Last Name;E-mail;Voicemail PIN;Voicemail;Profile;Location;Tags;Caller ID;MAC Address;Model;Password\r\n" +
		"2001;Ana;Lopez;ana@one.test;482913;;sales;HEAD OFFICE;front, desk;(415) 555-0100;00:15:65:AA:BB:01;t54w;hunter2\r\n" +
		"2002;\"Bo \"\"Ray\"\"\";Chan;;;no;;;;;;;\r\n" +
		"\r\n" +
		"2001;;;;;;;;;;00-15-65-aa-bb-02;Yealink T54W;\r\n" +
		"1001;;;;;;;;;;001565aabb03;;\r\n"

	before := countRows(db)
	p := sendImport(t, app, "/check", file, 200)
	if !p.ok() || p.Extensions != 2 || p.Phones != 3 || p.Done || len(p.Notes) != 1 || !strings.Contains(p.Notes[0], "Password") {
		t.Fatalf("check: %+v", p)
	}
	if p.Rows[2].Line != 5 {
		t.Errorf("the blank line isn't counted: line %d", p.Rows[2].Line)
	}
	if countRows(db) != before {
		t.Fatal("a check saved something")
	}

	if p = sendImport(t, app, "/import", file, 200); !p.Done {
		t.Fatalf("import: %+v", p)
	}
	if got := countRows(db); got != "3 extensions, 3 phones, 3 lines, 1 boxes" {
		t.Fatal(got)
	}
	var ana, bo models.Extension
	db.Where("extension = '2001'").First(&ana)
	db.Where("extension = '2002'").First(&bo)
	if ana.EffectiveCallerIDName != "Ana Lopez" || ana.DirectoryLastName != "Lopez" || ana.Domain != "one.test" || ana.ProfileID == nil ||
		ana.LocationID == nil || len(ana.Tags) != 2 || ana.OutboundCallerIDNumber != "4155550100" || !ana.VoicemailEnabled || !ana.Enabled {
		t.Errorf("Ana: %+v", ana)
	}
	if len(ana.Password) < 16 || ana.Password == bo.Password || strings.Contains(ana.Password, "hunter2") {
		t.Error("the SIP password isn't one of its own")
	}
	if bo.EffectiveCallerIDName != `Bo "Ray" Chan` || bo.VoicemailEnabled {
		t.Errorf("Bo: %+v", bo)
	}
	var box models.VoicemailBox
	db.Where("extension = '2001'").First(&box)
	if box.ExtensionID != ana.ID || box.Email != "ana@one.test" || box.Password != "482913" {
		t.Errorf("mailbox: %+v", box)
	}
	var phones []models.Device
	db.Preload("Lines").Where("tenant_id = 1").Order("mac").Find(&phones)
	for i, want := range []uint{ana.ID, ana.ID, 0} {
		l := phones[i].Lines
		if len(l) != 1 || l[0].ExtensionID == nil || want != 0 && *l[0].ExtensionID != want {
			t.Errorf("phone %s: %+v", phones[i].MAC, l)
		}
	}
	if phones[0].Manufacturer != "Yealink" || !strings.EqualFold(phones[0].Model, "T54W") || phones[2].Model != "" {
		t.Errorf("models: %+v", phones)
	}

	// The same file again changes nothing.
	before = countRows(db)
	p = sendImport(t, app, "/import", file, 200)
	if p.Extensions != 0 || p.Phones != 0 || p.Same != 4 || countRows(db) != before {
		t.Errorf("a second time: %+v, %s", p, countRows(db))
	}
}

func TestImportExtensionsProblems(t *testing.T) {
	db, app, _ := importFixture(t)
	before := countRows(db)
	for _, c := range []struct{ name, text, want string }{
		{"ring to a queue's number", "ext,name\n8000,A", "already uses 8000"},
		{"emergency", "ext,name\n911,A", "emergency number"},
		{"not digits", "ext,name\n20a1,A", "2 to 10 digits"},
		{"no number", "ext,name\n,A", "no extension number"},
		{"twice", "ext,name\n2001,A\n2001,B", "on line 2 too"},
		{"twice with another name", "ext,name,mac\n2001,A,\n2001,B,001565aabb01", "on line 2 too"},
		{"email", "ext,email\n2001,nope", "email address"},
		{"email without a full domain", "ext,email\n2001,ana@example", "email address"},
		{"voicemail", "ext,voicemail\n2001,maybe", "yes or no"},
		{"short pin", "ext,pin\n2001,1", "at least"},
		{"pin with letters", "ext,pin\n2001,abcdef", "12 digits"},
		{"tenant 2's profile", "ext,profile\n2001,Theirs", "no profile called"},
		{"two locations", "ext,location\n2001,Twice", "2 locations are called"},
		{"caller id", "ext,caller id\n2001,main", "caller ID"},
		{"mac", "ext,mac\n2001,1565123456", "MAC address"},
		{"mac twice", "ext,mac\n2001,001565aabb01\n2002,00:15:65:aa:bb:01", "on line 2 too"},
		{"tenant 2's phone", "ext,mac\n2001,001565000099", "already exists"},
		{"model", "ext,mac,model\n2001,001565aabb01,Nokia 3310", "no template"},
		{"empty", " \n", "empty"},
		{"no names", "2001,Ana\n2002,Bo", "name the columns"},
		{"only names", "ext,name\n", "no lines"},
		{"column twice", "ext,number,name\n2001,2001,A", "same thing"},
		{"too many", "ext\n" + strings.Repeat("2001\n", maxImportRows+1), "Split it"},
	} {
		// A good line doesn't go in on its own.
		text := c.text
		if p := sendImport(t, app, "/check", text, 200); p.ok() {
			t.Errorf("%s: the check finds nothing wrong", c.name)
		}
		p := sendImport(t, app, "/import", text, 409)
		all := strings.Join(p.Problems, "|")
		for _, r := range p.Rows {
			all += "|" + strings.Join(r.Problems, "|")
		}
		if !strings.Contains(all, c.want) || p.Done {
			t.Errorf("%s: %q, want %q", c.name, all, c.want)
		}
	}
	if sendImport(t, app, "/import", "ext,name\n2001,Good\n8000,Bad", 409); countRows(db) != before {
		t.Errorf("something was saved: %s, was %s", countRows(db), before)
	}
}

func TestImportExtensionsLimits(t *testing.T) {
	db, app, _ := importFixture(t)
	plan := models.TenantProfile{Name: "Small", MaxExtensions: 3, MaxDevices: 1, MaxVoicemailBoxes: 1}
	db.Create(&plan)
	db.Model(&models.Tenant{}).Where("id = 1").Update("profile_id", plan.ID)
	if p := sendImport(t, app, "/import", "ext\n2001\n2002\n2003", 409); len(p.Problems) != 1 || !strings.Contains(p.Problems[0], "plan allows 3 extensions") {
		t.Errorf("extensions: %+v", p.Problems)
	}
	if p := sendImport(t, app, "/import", "ext,mac\n2001,001565aabb01\n2002,001565aabb02", 409); len(p.Problems) != 1 || !strings.Contains(p.Problems[0], "1 phones") {
		t.Errorf("phones: %+v", p.Problems)
	}
	p := sendImport(t, app, "/import", "ext\n2001\n2002", 200)
	if len(p.Notes) != 1 || countRows(db) != "3 extensions, 0 phones, 0 lines, 1 boxes" {
		t.Errorf("boxes: %v, %s", p.Notes, countRows(db))
	}
}

// An admin whose group doesn't cover phones can't add them this way.
func TestImportExtensionsWithoutPhones(t *testing.T) {
	_, app, h := importFixture(t)
	p, err := planImport(h.DB, 1, "ext,mac\n2001,001565aabb01")
	if err != nil || !p.ok() {
		t.Fatal(err, p)
	}
	app.Get("/x", func(c *fiber.Ctx) error { p.phonesAllowed(c); return nil })
	req := httptest.NewRequest("GET", "/x", nil)
	req.Header.Set("X-No-Phones", "1")
	if _, err := app.Test(req, -1); err != nil {
		t.Fatal(err)
	}
	if p.ok() {
		t.Error("phones were allowed")
	}
}
