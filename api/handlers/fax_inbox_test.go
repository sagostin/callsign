package handlers

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// A plain user sees only faxes of fax boxes on their own extension; an
// admin sees the tenant's. Opening a received fax marks it read, the read
// route toggles it, and delete removes the job and its legs.
func TestFaxInboxScopeReadDelete(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.Extension{}, &models.User{}, &models.FaxBox{}, &models.FaxJob{}, &models.FaxAttempt{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test"})
	db.Create(&models.Extension{ID: 7, TenantID: 1, Extension: "1001"})
	mine := models.FaxBox{TenantID: 1, Name: "Mine", DID: "5550001", Extension: "1001", Enabled: true}
	other := models.FaxBox{TenantID: 1, Name: "Other", DID: "5550002", Extension: "1002", Enabled: true}
	db.Create(&mine)
	db.Create(&other)
	j1 := models.FaxJob{TenantID: 1, FaxBoxID: &mine.ID, Direction: "inbound", CallerNumber: "5551234", Status: "complete"}
	j2 := models.FaxJob{TenantID: 1, FaxBoxID: &other.ID, Direction: "inbound", CallerNumber: "5559999", Status: "complete"}
	db.Create(&j1)
	db.Create(&j2)
	db.Create(&models.FaxAttempt{FaxJobID: j1.ID, TenantID: 1, Kind: models.FaxLegReception, Outcome: "success"})

	fh := &FaxHandler{Handler: &Handler{DB: db}}
	app := func(role models.UserRole) *fiber.App {
		a := fiber.New()
		ext := uint(7)
		a.Use(func(c *fiber.Ctx) error {
			c.Locals("claims", &middleware.Claims{UserID: 1, ExtensionID: &ext})
			c.Locals("role", role)
			c.Locals("tenant_id", uint(1))
			return c.Next()
		})
		a.Get("/jobs", fh.ListFaxJobs)
		a.Get("/jobs/:jobId", fh.GetFaxJob)
		a.Post("/jobs/:jobId/read", fh.MarkFaxRead)
		a.Delete("/jobs/:jobId", fh.DeleteFaxJob)
		return a
	}
	count := func(a *fiber.App, q string) int {
		_, raw := doJSON(t, a, "GET", "/jobs"+q, "")
		var out []models.FaxJob
		json.Unmarshal(raw, &out)
		return len(out)
	}

	user, admin := app(models.RoleUser), app(models.RoleTenantAdmin)
	if n := count(user, ""); n != 1 {
		t.Fatalf("user sees %d jobs", n)
	}
	if n := count(admin, ""); n != 2 {
		t.Fatalf("admin sees %d jobs", n)
	}
	if st, _ := doJSON(t, user, "GET", "/jobs/"+strconv.Itoa(int(j2.ID)), ""); st != 404 {
		t.Fatalf("user opened another box's fax: %d", st)
	}
	if n := count(user, "?unread=true"); n != 1 {
		t.Fatalf("unread before open: %d", n)
	}

	st, raw := doJSON(t, user, "GET", "/jobs/"+strconv.Itoa(int(j1.ID)), "")
	if st != 200 || !strings.Contains(string(raw), `"kind":"reception"`) || !strings.Contains(string(raw), `"read_at"`) {
		t.Fatalf("get: %d %s", st, raw)
	}
	if n := count(user, "?unread=true"); n != 0 {
		t.Fatal("opening didn't mark it read")
	}
	doJSON(t, user, "POST", "/jobs/"+strconv.Itoa(int(j1.ID))+"/read", `{"read":false}`)
	if n := count(user, "?unread=true"); n != 1 {
		t.Fatal("mark unread didn't work")
	}
	if n := count(admin, "?q=9999"); n != 1 {
		t.Fatalf("search: %d", n)
	}

	if st, _ := doJSON(t, user, "DELETE", "/jobs/"+strconv.Itoa(int(j1.ID)), ""); st != 200 {
		t.Fatalf("delete: %d", st)
	}
	var legs, jobs int64
	db.Model(&models.FaxAttempt{}).Count(&legs)
	db.Unscoped().Model(&models.FaxJob{}).Count(&jobs)
	if legs != 0 || jobs != 1 {
		t.Fatalf("after delete: %d legs, %d jobs", legs, jobs)
	}
}
