package handlers

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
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
	if err := db.AutoMigrate(&models.CallSurvey{}, &models.CallNote{}, &models.CallRecord{}); err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC) // days are the tenant's, UTC with none set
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

// Every entry is in one category, the one its row says, and search and dates
// cover the whole log, not one page.
func TestListAuditLogsFilters(t *testing.T) {
	db := newTestDB(t, &models.AuditLog{})
	at := time.Now().Add(-time.Minute)
	for _, l := range []models.AuditLog{
		{Username: "ann", Action: models.AuditActionLogin, Resource: "sign_in"},
		{Username: "ann", Action: models.AuditActionCreate, Resource: "users", ResourceID: "7"},
		{Username: "bob", Action: models.AuditActionDelete, Resource: "system/gateways"},
		{Username: "bob", Action: models.AuditActionUpdate, Resource: "routing/plan"},
		{Username: "b_b", Action: models.AuditActionUpdate, Resource: "tenant/settings"},
		{Username: "bob", Action: models.AuditActionUpdate, CreatedAt: at.AddDate(0, 0, -10)},
	} {
		l := l
		l.TenantID, l.Success = 1, true
		if l.CreatedAt.IsZero() {
			l.CreatedAt = at
		}
		if err := db.Create(&l).Error; err != nil {
			t.Fatal(err)
		}
	}
	app := tenantApp(1)
	app.Get("/audit", (&Handler{DB: db}).ListAuditLogs)
	list := func(q url.Values) (int, []string) {
		st, raw := doJSON(t, app, "GET", "/audit?"+q.Encode(), "")
		if st != 200 {
			t.Fatalf("%v: %d %s", q, st, raw)
		}
		var out struct {
			Total int
			Data  []struct{ Category string }
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		var categories []string
		for _, e := range out.Data {
			categories = append(categories, e.Category)
		}
		return out.Total, categories
	}

	for category, want := range map[string]int{"security": 1, "user": 1, "telephony": 2, "configuration": 2, "bogus": 6} {
		total, got := list(url.Values{"category": {category}})
		if total != want || len(got) != want {
			t.Errorf("%s: %d entries, want %d", category, total, want)
		}
		for _, c := range got {
			if category != "bogus" && c != category {
				t.Errorf("%s lists an entry shown as %s", category, c)
			}
		}
	}
	for q, want := range map[string]int{"ANN": 2, "deleted trunks": 1, "bob updated": 2, "b_b": 1, "%": 0, "users 7": 1, "ann trunk": 0} {
		if total, _ := list(url.Values{"q": {q}}); total != want {
			t.Errorf("search %q: %d entries, want %d", q, total, want)
		}
	}
	if total, _ := list(url.Values{"since": {at.AddDate(0, 0, -7).Format(time.RFC3339)}}); total != 5 {
		t.Errorf("last 7 days: %d entries, want 5", total)
	}
	if total, page := list(url.Values{"limit": {"4"}, "page": {"2"}}); total != 6 || len(page) != 2 {
		t.Errorf("page 2 of 4 each: %d entries of %d, want 2 of 6", len(page), total)
	}
}

// The list's filters, totals and order cover every call, not one page.
func TestListCDRFiltersTotalsAndOrder(t *testing.T) {
	db := newTestDB(t, &models.CallSurvey{}, &models.CallRecord{}, &models.CallNote{}, &models.CallRecording{})
	app := tenantApp(7)
	h := &Handler{DB: db}
	app.Get("/cdr", h.ListCDR)
	app.Get("/cdr/export", h.ExportCDR)
	at := time.Now().Add(-time.Hour)
	add := func(tenant uint, from, to, cause string, answered bool, secs int) *models.CallRecord {
		at = at.Add(time.Second)
		r := &models.CallRecord{TenantID: tenant, UUID: uuid.New(), CallerIDNumber: from, CallerIDName: "Name, " + from, DestinationNumber: to, HangupCause: cause, StartTime: at, BillableSec: secs}
		if answered {
			r.AnswerTime = &at
		}
		if err := db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
		return r
	}
	rec := add(7, "+13105550123", "15125550142", "NORMAL_CLEARING", true, 30)
	db.Model(rec).Update("recorded", true)
	db.Create(&models.CallRecording{TenantID: 7, CallUUID: rec.UUID.String()})
	add(7, "+13105550124", "+15125550142", "NORMAL_CLEARING", false, 0)
	add(7, "5125550142", "+13105550125", "USER_BUSY", false, 0)
	add(7, "1001", "1002", "NO_ROUTE_DESTINATION", false, 0)
	add(7, "100%", "1003", "NO_ANSWER", false, 0)
	db.Model(add(7, "1004", "1005", "NORMAL_CLEARING", true, 90)).Update("voicemail", true)
	add(8, "+13105550123", "15125550142", "NORMAL_CLEARING", true, 5)

	type result struct {
		Data     []cdrRow
		Total    int
		Statuses map[string]int
	}
	list := func(q string) (r result) {
		t.Helper()
		resp, err := app.Test(httptest.NewRequest("GET", "/cdr?"+q, nil))
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("%s: %v %v", q, err, resp)
		}
		if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	all := list("limit=2")
	if all.Total != 6 || len(all.Data) != 2 {
		t.Fatalf("all: %d of %d", len(all.Data), all.Total)
	}
	for s, n := range map[string]int{"Answered": 1, "Missed": 1, "Busy": 1, "Failed": 1, "No Answer": 1, "Voicemail": 1} {
		if all.Statuses[s] != n {
			t.Errorf("%s: %d in the totals", s, all.Statuses[s])
		}
		if r := list("status=" + strings.ReplaceAll(s, " ", "%20")); r.Total != n || r.Data[0].Status != s {
			t.Errorf("%s: %+v", s, r)
		}
	}
	for q, n := range map[string]int{
		"number=%2B15125550142": 3, "number=5125550142": 3, "number=%2B15125550199": 0,
		"search=100%25": 1, "search=NAME,%20100": 3, "search=31055501": 3, "search=1%25": 0,
		"sort=nonsense;drop&order=x": 6, "page=0&limit=-1": 6,
	} {
		if r := list(q); r.Total != n {
			t.Errorf("%s: %d calls, want %d", q, r.Total, n)
		}
	}
	if r := list("sort=duration&order=desc&limit=2"); r.Data[0].BillableSec != 90 || r.Data[1].BillableSec != 30 || r.Data[1].RecordingID != 1 || r.Data[0].RecordingID != 0 {
		t.Errorf("longest first: %+v", r.Data)
	}
	if r := list("page=3&limit=2&sort=time&order=asc"); len(r.Data) != 2 || r.Data[1].DestinationNumber != "1005" {
		t.Errorf("last page: %+v", r.Data)
	}

	resp, err := app.Test(httptest.NewRequest("GET", "/cdr/export?number=%2B15125550142", nil))
	if err != nil {
		t.Fatal(err)
	}
	lines, err := csv.NewReader(resp.Body).ReadAll()
	if err != nil || len(lines) != 4 || lines[3][2] != "+13105550123" {
		t.Errorf("export: %v %v", err, lines)
	}
	if csvNumber("+1+cmd") != "'+1+cmd" || csvNumber("=1") != "'=1" {
		t.Error("a number can be a formula")
	}
}

// A call's journey opens for its own tenant only.
func TestGetCDRJourney(t *testing.T) {
	db := newTestDB(t, &models.CallSurvey{}, &models.CallRecord{}, &models.CallNote{}, &models.CallEvent{}, &models.CallRecording{}, &models.Transcription{}, &models.TranscriptionSegment{})
	h := &Handler{DB: db}
	r := &models.CallRecord{TenantID: 7, UUID: uuid.New(), AlegUUID: "leg-a", StartTime: time.Now()}
	if err := db.Create(r).Error; err != nil {
		t.Fatal(err)
	}
	for tenant, want := range map[uint]int{7: 200, 8: 404} {
		app := tenantApp(tenant)
		app.Get("/cdr/:id/journey", h.GetCDRJourney)
		resp, err := app.Test(httptest.NewRequest("GET", fmt.Sprintf("/cdr/%d/journey", r.ID), nil))
		if err != nil || resp.StatusCode != want {
			t.Errorf("tenant %d: %v %v, want %d", tenant, err, resp.StatusCode, want)
		}
	}
}
