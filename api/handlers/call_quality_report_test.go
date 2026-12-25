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
	"github.com/google/uuid"
)

func TestCallQualityReport(t *testing.T) {
	db := newTestDB(t, &models.CallRecord{})
	h := &Handler{DB: db}
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		c.Locals("tenant_id", uint(jsonNumber(c.Get("X-Test-Tenant"))))
		return c.Next()
	})
	app.Get("/reports/call-quality", h.GetCallQualityReport)
	app.Get("/reports/export", h.ExportReport)

	day1 := time.Now().AddDate(0, 0, -2).UTC()
	day2 := time.Now().AddDate(0, 0, -1).UTC()
	add := func(tenant uint, at time.Time, ext, gw string, dir models.CallDirection, mos float64, in, lost, pdd int) {
		r := models.CallRecord{UUID: uuid.New(), TenantID: tenant, StartTime: at, Extension: ext, GatewayName: gw,
			Direction: dir, MOS: mos, PacketsIn: in, PacketsLost: lost, PDDMs: pdd, Codec: "PCMU", RemoteMediaIP: "203.0.113.5"}
		if err := db.Create(&r).Error; err != nil {
			t.Fatal(err)
		}
	}
	add(1, day1, "1001", "carrier, inc", models.CallDirectionOutbound, 4.4, 1000, 0, 800)
	add(1, day1, "1001", "carrier, inc", models.CallDirectionOutbound, 3.0, 900, 100, 1200)
	add(1, day2, "1002", "", models.CallDirectionInbound, 3.8, 0, 0, 0)    // no packet counts
	add(1, day2, "1002", "", models.CallDirectionInbound, 0, 0, 0, 0)      // not measured: left out
	add(2, day2, "1001", "", models.CallDirectionOutbound, 1.5, 10, 90, 0) // another tenant

	get := func(q string) map[string]interface{} {
		req := httptest.NewRequest("GET", "/reports/call-quality?"+q, nil)
		req.Header.Set("X-Test-Tenant", "1")
		res, _ := app.Test(req, -1)
		var out map[string]interface{}
		json.NewDecoder(res.Body).Decode(&out)
		if res.StatusCode != 200 {
			t.Fatalf("%s: %d %v", q, res.StatusCode, out)
		}
		return out["data"].(map[string]interface{})
	}

	d := get("by=extension")
	sum := d["summary"].(map[string]interface{})
	// 3 measured calls; average (4.4+3.0+3.8)/3; one poor; loss 100 of 2000.
	if sum["calls"] != float64(3) || sum["avg_mos"] != 3.73 || sum["min_mos"] != 3.0 || sum["poor"] != float64(1) ||
		sum["loss_pct"] != float64(5) || sum["avg_pdd_ms"] != float64(1000) {
		t.Fatalf("summary: %v", sum)
	}
	if dist := d["distribution"].(map[string]interface{}); dist["good"] != float64(1) || dist["fair"] != float64(1) || dist["poor"] != float64(1) {
		t.Fatalf("distribution: %v", dist)
	}
	rows := d["rows"].([]interface{})
	first := rows[0].(map[string]interface{})
	// Worst first: 1001 averages 3.7, 1002 3.8.
	if len(rows) != 2 || first["key"] != "1001" || first["poor_pct"] != float64(50) || first["loss_pct"] != float64(5) {
		t.Fatalf("by extension: %v", rows)
	}
	worst := d["worst"].([]interface{})
	if len(worst) != 1 || worst[0].(map[string]interface{})["mos"] != 3.0 || worst[0].(map[string]interface{})["loss_pct"] != float64(10) {
		t.Fatalf("worst: %v", worst)
	}

	// By day, in order; by carrier, with "(none)" for calls with none.
	days := get("by=day")["rows"].([]interface{})
	if len(days) != 2 || days[0].(map[string]interface{})["key"].(string) > days[1].(map[string]interface{})["key"].(string) {
		t.Fatalf("by day: %v", days)
	}
	gws := get("by=gateway")["rows"].([]interface{})
	if len(gws) != 2 || gws[1].(map[string]interface{})["key"] != "(none)" {
		t.Fatalf("by carrier: %v", gws)
	}
	// One direction.
	if s := get("by=codec&direction=inbound")["summary"].(map[string]interface{}); s["calls"] != float64(1) {
		t.Fatalf("inbound: %v", s)
	}
	// A bad grouping.
	req := httptest.NewRequest("GET", "/reports/call-quality?by=password", nil)
	req.Header.Set("X-Test-Tenant", "1")
	if res, _ := app.Test(req, -1); res.StatusCode != 400 {
		t.Fatalf("bad grouping: %d", res.StatusCode)
	}

	// The CSV quotes a carrier name with a comma.
	req = httptest.NewRequest("GET", "/reports/export?type=call-quality&by=gateway", nil)
	req.Header.Set("X-Test-Tenant", "1")
	res, _ := app.Test(req, -1)
	b, _ := io.ReadAll(res.Body)
	if !strings.HasPrefix(string(b), "Carrier,Calls,Average MOS") || !strings.Contains(string(b), `"carrier, inc",2,3.70,3.00,1,50.0,5.00,1000`) {
		t.Fatalf("csv:\n%s", b)
	}
}
