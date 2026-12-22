package handlers

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// ListCDR/ExportCDR filter and sort on start_time (the model's column), scope
// to the caller's tenant, and treat a date-only end_date as inclusive.
func TestListAndExportCDRUseStartTime(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.CallRecord{}); err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 12, 20, 0, 0, 0, 0, time.Local)
	db.Create(&models.CallRecord{TenantID: 7, CallerIDNumber: "1001", StartTime: day.Add(-2 * time.Hour), BillableSec: 1})
	db.Create(&models.CallRecord{TenantID: 7, CallerIDNumber: "1001", StartTime: day.Add(15 * time.Hour), BillableSec: 2})
	db.Create(&models.CallRecord{TenantID: 7, CallerIDNumber: "1001", StartTime: day.Add(30 * time.Hour), BillableSec: 3})
	db.Create(&models.CallRecord{TenantID: 8, CallerIDNumber: "1001", StartTime: day.Add(15 * time.Hour), BillableSec: 4})

	h := &Handler{DB: db}
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error { c.Locals("tenant_id", uint(7)); return c.Next() })
	app.Get("/cdr", h.ListCDR)
	app.Get("/cdr/export", h.ExportCDR)

	resp, err := app.Test(httptest.NewRequest("GET", "/cdr?start_date=2026-12-20&end_date=2026-12-20", nil))
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Data  []models.CallRecord `json:"data"`
		Total int64               `json:"total"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.Total != 1 || len(out.Data) != 1 || out.Data[0].BillableSec != 2 {
		t.Fatalf("got total=%d data=%+v, want only the tenant-7 call on 2026-12-20", out.Total, out.Data)
	}

	resp, err = app.Test(httptest.NewRequest("GET", "/cdr/export", nil))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	lines := strings.Split(strings.TrimSpace(string(body)), "\n")
	if len(lines) != 4 { // header + 3 tenant-7 calls
		t.Fatalf("export lines = %d:\n%s", len(lines), body)
	}
	if !strings.HasPrefix(lines[1], day.Add(30*time.Hour).Format("2006-01-02 15:04:05")) {
		t.Errorf("export not newest first: %q", lines[1])
	}
}

// The dashboard asks for severity=warning,critical; a comma list used to
// match no case and so filtered nothing. Each name maps to the same rule
// the audit log page uses to label rows.
func TestListAuditLogsSeverityList(t *testing.T) {
	db := newTestDB(t, &models.AuditLog{})
	for _, l := range []models.AuditLog{
		{TenantID: 1, Action: models.AuditActionUpdate, Resource: "extension", Success: true},
		{TenantID: 1, Action: models.AuditActionDelete, Resource: "extension", Success: true},
		{TenantID: 1, Action: models.AuditActionLogin, Resource: "user", Success: false},
		{TenantID: 2, Action: models.AuditActionDelete, Resource: "extension", Success: true},
	} {
		l := l
		failed := !l.Success
		if err := db.Create(&l).Error; err != nil {
			t.Fatal(err)
		}
		if failed {
			if err := db.Exec("UPDATE audit_logs SET success = ? WHERE id = ?", false, l.ID).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	h := &Handler{DB: db}
	app := tenantApp(1)
	app.Get("/audit", h.ListAuditLogs)

	for q, want := range map[string]int64{
		"":                          3,
		"severity=critical":         1,
		"severity=warning":          1,
		"severity=info":             1,
		"severity=warning,critical": 2,
		"severity=bogus":            3,
	} {
		st, raw := doJSON(t, app, "GET", "/audit?"+q, "")
		if st != 200 {
			t.Fatalf("%s: %d %s", q, st, raw)
		}
		var out struct {
			Total int64 `json:"total"`
		}
		json.Unmarshal(raw, &out)
		if out.Total != want {
			t.Errorf("%q: total %d, want %d", q, out.Total, want)
		}
	}
}
