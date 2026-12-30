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

func TestReportRangeIsTheTenantsDays(t *testing.T) {
	db := newTestDB(t, &models.Tenant{})
	db.Create(&models.Tenant{Name: "West", Domain: "west.test", Settings: `{"timezone":"America/Los_Angeles"}`})
	h := &Handler{DB: db}
	var r reportRange
	app := fiber.New()
	app.Get("/", func(c *fiber.Ctx) error { c.Locals("tenant_id", uint(1)); r = h.reportRange(c); return nil })
	ask := func(q string) {
		if _, err := app.Test(httptest.NewRequest("GET", "/?"+q, nil), -1); err != nil {
			t.Fatal(err)
		}
	}

	ask("start=2026-12-01&end=2026-12-02")
	if want := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC); !r.from.Equal(want) || !r.to.Equal(want.AddDate(0, 0, 2)) {
		t.Errorf("range = %v to %v", r.from, r.to)
	}
	if h := r.all("by_hour"); len(h) != 48 && r.to.Before(time.Now()) || h[0] != "2026-12-01T00:00" {
		t.Errorf("hours = %d from %s", len(h), h[0])
	}
	// The clocks go back on 1 November 2026: 25 hours, 24 on the clock.
	ask("start=2026-11-01&end=2026-11-01")
	if got := r.to.Sub(r.from); got != 25*time.Hour {
		t.Errorf("the day is %v long", got)
	}
	ask("start=2026-10-29&end=2026-11-10")
	if w := strings.Join(r.all("week"), " "); w != "2026-10-26 2026-11-02 2026-11-09" {
		t.Errorf("weeks = %s", w)
	}
	today := time.Now().In(r.loc)
	ask("last=7&start=2020-01-01")
	if r.end != today.Format(reportDay) || r.start != today.AddDate(0, 0, -6).Format(reportDay) {
		t.Errorf("last 7 days = %s to %s", r.start, r.end)
	}
	ask("start=nonsense")
	if r.start != today.AddDate(0, 0, -29).Format(reportDay) {
		t.Errorf("default start = %s", r.start)
	}
}

func TestUsageReports(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.CallRecord{}, &models.CallEvent{}, &models.Extension{}, &models.Destination{})
	db.Create(&models.Tenant{Name: "T", Domain: "t.test", Settings: `{"country":"US"}`})
	db.Create(&models.Extension{TenantID: 1, Extension: "1001", EffectiveCallerIDName: "=Ann"})
	db.Create(&models.Extension{TenantID: 1, Extension: "1002"})
	db.Create(&models.Extension{TenantID: 1, Extension: "1003", EffectiveCallerIDName: "Idle"})
	db.Create(&models.Extension{TenantID: 2, Extension: "2001"})
	db.Create(&models.Destination{UUID: uuid.New(), TenantID: 1, DestinationNumber: "+15125550100", Description: "Main"})
	db.Create(&models.Destination{UUID: uuid.New(), TenantID: 1, DestinationNumber: "+15125550101"})
	h := &Handler{DB: db}
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error { c.Locals("tenant_id", uint(1)); return c.Next() })
	app.Get("/reports/extension-usage", h.GetExtensionUsageReport)
	app.Get("/reports/number-usage", h.GetNumberUsageReport)
	app.Get("/reports/call-volume", h.GetCallVolumeReport)
	app.Get("/reports/kpi", h.GetKPIReport)
	app.Get("/reports/export", h.ExportReport)

	at := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -2).Add(9 * time.Hour)
	// answered and picked are seconds into the call, -1 for never.
	add := func(r models.CallRecord, answered, picked, length int, reached ...string) {
		r.UUID, r.StartTime, r.Duration = uuid.New(), at, length
		if r.TenantID == 0 {
			r.TenantID = 1
		}
		r.AlegUUID = r.UUID.String()
		sec := func(n int) *time.Time { v := at.Add(time.Duration(n) * time.Second); return &v }
		r.EndTime = sec(length)
		if answered >= 0 {
			r.AnswerTime, r.BillableSec = sec(answered), length-answered
		}
		if picked >= 0 {
			r.BridgeTime = sec(picked)
		}
		if err := db.Create(&r).Error; err != nil {
			t.Fatal(err)
		}
		for _, e := range reached {
			s := models.ReachedExtension(r.TenantID, r.AlegUUID, e, "Extension "+e)
			db.Create(&s)
		}
	}
	add(models.CallRecord{TenantID: 1, Direction: "", Extension: "web_1001_ab", StartTime: at}, -1, -1, 5) // a sign-in name
	const in, out, local = models.CallDirectionInbound, models.CallDirectionOutbound, models.CallDirectionLocal
	add(models.CallRecord{Direction: out, Extension: "1001", DestinationNumber: "+13035550111"}, 5, 5, 65)
	add(models.CallRecord{Direction: local, Extension: "1001", DestinationNumber: "1002", AnsweredBy: "1002"}, 5, 5, 35, "1002")
	add(models.CallRecord{Direction: local, Extension: "1001", DestinationNumber: "*98"}, 0, -1, 20)
	// To the number three ways, through a menu that answers at once.
	add(models.CallRecord{Direction: in, DestinationNumber: "+15125550100", AnsweredBy: "1002"}, 0, 30, 90, "1002")
	add(models.CallRecord{Direction: in, DestinationNumber: "15125550100"}, 0, -1, 40, "1002", "1001", "1002") // voicemail
	add(models.CallRecord{Direction: in, DestinationNumber: "5125550100"}, -1, -1, 10)
	add(models.CallRecord{Direction: in, DestinationNumber: "+15125550999", AnsweredBy: "1099"}, 3, 3, 13, "1099") // both gone since
	add(models.CallRecord{TenantID: 2, Direction: in, DestinationNumber: "+15125550100", AnsweredBy: "1002"}, 0, 0, 50, "1002")

	get := func(path string, into interface{}) {
		t.Helper()
		res, _ := app.Test(httptest.NewRequest("GET", "/reports/"+path, nil), -1)
		body, _ := io.ReadAll(res.Body)
		if res.StatusCode != 200 {
			t.Fatalf("%s: %d %s", path, res.StatusCode, body)
		}
		if s, ok := into.(*string); ok {
			*s = string(body)
			return
		}
		if err := json.Unmarshal(body, into); err != nil {
			t.Fatal(err)
		}
	}

	var ext struct{ Data []ExtensionUsageRow }
	get("extension-usage", &ext)
	want := []ExtensionUsageRow{
		{"1001", "=Ann (1001)", false, 1, 2, 0, 1, 60 + 30 + 20},
		{"1002", "1002", false, 0, 0, 2, 1, 30 + 60},
		{"1099", "1099", true, 0, 0, 1, 0, 10},
		{"1003", "Idle (1003)", false, 0, 0, 0, 0, 0},
	}
	if len(ext.Data) != len(want) {
		t.Fatalf("extensions = %+v", ext.Data)
	}
	for i, w := range want {
		if ext.Data[i] != w {
			t.Errorf("extension %d = %+v, want %+v", i, ext.Data[i], w)
		}
	}

	var num struct{ Data []NumberUsageRow }
	get("number-usage", &num)
	if len(num.Data) != 3 {
		t.Fatalf("numbers = %+v", num.Data)
	}
	if n := num.Data[0]; n.Number != "+15125550100" || n.Description != "Main" || !n.Own || n.Calls != 3 || n.Answered != 2 ||
		n.Spoke != 1 || n.Talk != 60+40 || n.LastCall == nil || !n.LastCall.Equal(at) {
		t.Errorf("main number = %+v", n)
	}
	if n := num.Data[1]; n.Own || n.Calls != 1 {
		t.Errorf("a number they no longer have = %+v", n)
	}
	if n := num.Data[2]; n.Number != "+15125550101" || !n.Own || n.Calls != 0 || n.LastCall != nil {
		t.Errorf("a number nobody called = %+v", n)
	}

	var vol struct{ Data []VolumeRow }
	get("call-volume?last=7&interval=day", &vol)
	if len(vol.Data) != 7 || vol.Data[4].Period != at.Format(reportDay) || vol.Data[4].TotalCalls != 8 || vol.Data[4].Missed != 2 || vol.Data[3].TotalCalls != 0 {
		t.Errorf("by day = %+v", vol.Data)
	}
	day := at.Format(reportDay)
	get("call-volume?start="+day+"&end="+day, &vol)
	if len(vol.Data) != 24 || vol.Data[9].Period != day+"T09:00" || vol.Data[9].TotalCalls != 8 {
		t.Errorf("by hour = %+v", vol.Data)
	}
	var kpi struct{ Data map[string]float64 }
	get("kpi?last=7", &kpi)
	if kpi.Data["total_calls"] != 8 || kpi.Data["answered_calls"] != 6 || kpi.Data["asr_percent"] != 75 {
		t.Errorf("totals = %v", kpi.Data)
	}

	var csv string
	get("export?type=extensions", &csv)
	if !strings.Contains(csv, "1001,'=Ann (1001),1,2,0,1,110\n") {
		t.Errorf("extensions csv:\n%s", csv)
	}
	get("export?type=numbers", &csv)
	if !strings.Contains(csv, "+15125550100,Main,3,2,1,100,"+day+" 09:00:00\n") {
		t.Errorf("numbers csv:\n%s", csv)
	}
	get("export?type=call-volume&last=7", &csv)
	if strings.Count(csv, "\n") != 8 {
		t.Errorf("volume csv:\n%s", csv)
	}
	res, _ := app.Test(httptest.NewRequest("GET", "/reports/export?type=nope", nil), -1)
	if res.StatusCode != 400 || !strings.Contains(res.Header.Get("Content-Type"), "json") {
		t.Errorf("unknown type: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
}
