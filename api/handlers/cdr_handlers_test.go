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
