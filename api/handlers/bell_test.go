package handlers

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// bellTitles asks for the bell and returns the titles, with * for new ones,
// and the newest time.
func bellTitles(t *testing.T, app *fiber.App, path, tok string) (titles []string, newest string) {
	t.Helper()
	code, out := call(t, app, "GET", path, tok, "")
	if code != 200 {
		t.Fatalf("%s: %d %v", path, code, out)
	}
	for _, x := range out["data"].([]interface{}) {
		a := x.(map[string]interface{})
		title := a["title"].(string)
		if a["new"] == true {
			title = "*" + title
		}
		if newest == "" {
			newest = a["at"].(string)
		}
		titles = append(titles, title)
	}
	return titles, newest
}

func bellApp(t *testing.T) (*fiber.App, *Handler, uint) {
	t.Helper()
	app, h := signInAppWith(t, nil, func(h *Handler, p fiber.Router) {
		p.Get("/bell", func(c *fiber.Ctx) error {
			if g := c.Get("X-Area"); g != "" {
				c.Locals("admin_access", &models.AdminAccess{Areas: map[models.AdminArea]string{models.AdminArea(g): models.AccessView}})
			}
			return h.GetBell(c)
		})
		p.Put("/bell/seen", h.SeeBell)
		p.Get("/system/bell", h.GetBell)
		p.Put("/system/bell/seen", h.SeeBell)
	})
	if err := h.DB.AutoMigrate(&models.BellSeen{}, &models.EmergencyCall{}, &models.OnCallAlert{}, &models.FaxJob{}, &models.ServerAlert{}, &models.Alert{}, &models.Backup{}, &models.CallLimitHit{}); err != nil {
		t.Fatal(err)
	}
	var tenant models.Tenant
	h.DB.First(&tenant)
	return app, h, tenant.ID
}

func TestBellOfATenant(t *testing.T) {
	app, h, tid := bellApp(t)
	now := time.Now()
	ago := func(d time.Duration) *time.Time { at := now.Add(-d); return &at }
	create := func(v interface{}) {
		t.Helper()
		if err := h.DB.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	create(&models.EmergencyCall{TenantID: tid, CallID: "a", Number: "911", Extension: "101", CallerName: "Pat", LocationName: "Front desk", StartedAt: *ago(3 * time.Hour)})
	create(&models.OnCallAlert{TenantID: tid, MessageID: 1, MailboxName: "After hours", From: "+14155550100", Status: models.OnCallMissed, ClosedAt: ago(2 * time.Hour)})
	fax := &models.FaxJob{TenantID: tid, Direction: "outbound", CalleeNumber: "+14155550111", Status: models.FaxStatusFailed, LastError: "Busy", CompletedAt: ago(time.Hour)}
	create(fax)
	// None of these belong: another tenant's, an address check, an old one,
	// one that was taken, a fax that came in.
	create(&models.EmergencyCall{TenantID: tid + 1, CallID: "b", Number: "112", StartedAt: now})
	create(&models.EmergencyCall{TenantID: tid, CallID: "c", Number: models.EmergencyTestNumber, StartedAt: now})
	create(&models.EmergencyCall{TenantID: tid, CallID: "d", Number: "911", StartedAt: now.AddDate(0, 0, -8)})
	create(&models.OnCallAlert{TenantID: tid, MessageID: 2, Status: models.OnCallTaken, ClosedAt: &now})
	create(&models.FaxJob{TenantID: tid, Direction: "inbound", Status: models.FaxStatusFailed, CompletedAt: &now})

	admin := signIn(t, app, "/api/auth/admin/login", "admin")
	got, newest := bellTitles(t, app, "/api/bell", admin)
	eq(t, got, []string{"*Fax to +14155550111 not sent", "*Nobody on call took a voicemail", "*Emergency call to 911"})

	_, out := call(t, app, "GET", "/api/bell", admin, "")
	list := out["data"].([]interface{})
	for i, want := range []string{"Busy", "After hours · From +14155550100", "Pat (101) · Front desk"} {
		if msg := list[i].(map[string]interface{})["message"]; msg != want {
			t.Errorf("message %q, want %q", msg, want)
		}
	}

	// Seeing the two older ones leaves the newest new, and seeing less
	// afterwards takes nothing back.
	see := func(at string) {
		t.Helper()
		if code, out := call(t, app, "PUT", "/api/bell/seen", admin, `{"at":"`+at+`"}`); code != 200 {
			t.Fatalf("seen: %d %v", code, out)
		}
	}
	see(ago(90 * time.Minute).Format(time.RFC3339Nano))
	see(ago(150 * time.Minute).Format(time.RFC3339Nano))
	got, _ = bellTitles(t, app, "/api/bell", admin)
	eq(t, got, []string{"*Fax to +14155550111 not sent", "Nobody on call took a voicemail", "Emergency call to 911"})
	see(newest)
	if got, _ = bellTitles(t, app, "/api/bell", admin); strings.Contains(strings.Join(got, ""), "*") {
		t.Fatalf("still new: %v", got)
	}
	// A time to come would hide what hasn't happened yet.
	see(now.AddDate(1, 0, 0).Format(time.RFC3339Nano))
	create(&models.EmergencyCall{TenantID: tid, CallID: "e", Number: "112", StartedAt: time.Now()})
	h.DB.Delete(fax) // sent again, or removed
	got, _ = bellTitles(t, app, "/api/bell", admin)
	eq(t, got, []string{"*Emergency call to 112", "Nobody on call took a voicemail", "Emergency call to 911"})

	if code, _ := call(t, app, "PUT", "/api/bell/seen", admin, `{}`); code != 400 {
		t.Fatalf("no time: %d", code)
	}
}

func TestBellKeepsToTheAdminsAreas(t *testing.T) {
	_, h, tid := bellApp(t)
	now := time.Now()
	h.DB.Create(&models.EmergencyCall{TenantID: tid, CallID: "a", Number: "911", StartedAt: now})
	h.DB.Create(&models.OnCallAlert{TenantID: tid, MessageID: 1, Status: models.OnCallMissed, ClosedAt: &now})
	h.DB.Create(&models.FaxJob{TenantID: tid, Direction: "outbound", Status: models.FaxStatusFailed, CompletedAt: &now})
	for _, kind := range []string{models.AlertQueueWait, models.AlertTrunk, models.AlertGuessing} {
		h.DB.Create(&models.Alert{TenantID: tid, Kind: kind, RaisedAt: &now})
	}
	h.DB.Create(&models.Alert{TenantID: tid, Kind: models.AlertTrunk, RaisedAt: &now, OverAt: &now})
	h.DB.Create(&models.Alert{TenantID: tid, Kind: models.AlertTrunk})  // may be a blip
	h.DB.Create(&models.Alert{Kind: models.AlertTrunk, RaisedAt: &now}) // the provider's
	for area, want := range map[models.AdminArea]string{models.AreaLive: "queue", models.AreaOutbound: "trunk", models.AreaExtensions: "attack", models.AreaSettings: "emergency", models.AreaVoicemail: "voicemail", models.AreaFax: "fax", models.AreaHours: ""} {
		list, err := tenantBell(h.DB, tid, now.Add(-time.Hour), func(a models.AdminArea) bool { return a == area })
		if err != nil {
			t.Fatal(err)
		}
		kinds := ""
		for _, a := range list {
			kinds += a.Kind
		}
		if kinds != want {
			t.Errorf("%s sees %q, want %q", area, kinds, want)
		}
	}
}

func TestBellOfTheSystem(t *testing.T) {
	app, h, tid := bellApp(t)
	now := time.Now()
	h.DB.Create(&models.EmergencyCall{TenantID: tid, CallID: "a", Number: "911", StartedAt: now})
	began := now.Add(-2 * time.Hour)
	h.DB.Create(&models.Alert{Kind: models.AlertTrunk, Title: "Trunk main doesn't work", RaisedAt: &began})
	h.DB.Create(&models.ServerAlert{Name: "server/b/down", Text: "b isn't running.", Since: now.Add(-time.Hour), Seen: now})
	h.DB.Create(&models.ServerAlert{Name: "server/c/down", Text: "c isn't running.", Since: now.Add(-time.Minute), Seen: now}) // may be a restart
	for i, b := range []models.Backup{{Status: "done"}, {Status: models.BackupFailed, Error: "disk full"}, {Status: "done", OffsiteStatus: "failed"}} {
		b.CreatedAt = now.Add(-time.Duration(i) * time.Minute)
		if err := h.DB.Create(&b).Error; err != nil {
			t.Fatal(err)
		}
	}
	admin := signIn(t, app, "/api/auth/admin/login", "admin")
	got, newest := bellTitles(t, app, "/api/system/bell", admin)
	eq(t, got, []string{"*A backup failed", "*A backup couldn't be copied off this server", "*Trouble with the servers", "*Trunk main doesn't work"})
	// Seen for the system, not for the tenant.
	if code, _ := call(t, app, "PUT", "/api/system/bell/seen", admin, fmt.Sprintf(`{"at":%q}`, newest)); code != 200 {
		t.Fatal("seen")
	}
	got, _ = bellTitles(t, app, "/api/system/bell", admin)
	eq(t, got, []string{"A backup failed", "A backup couldn't be copied off this server", "Trouble with the servers", "Trunk main doesn't work"})
}

// Other servers refresh after a system admin's change; looking at the
// alerts isn't one.
func TestLookingAtTheBellTellsNoServer(t *testing.T) {
	told := 0
	app := fiber.New()
	app.Use((&Handler{}).TellOthers(func() { told++ }))
	app.Put("/*", func(c *fiber.Ctx) error { return c.SendStatus(200) })
	for path, want := range map[string]int{"/api/system/bell/seen": 0, "/api/system/settings": 1} {
		told = 0
		if code, _ := doJSON(t, app, "PUT", path, "{}"); code != 200 || told != want {
			t.Errorf("%s: %d, told %d times, want %d", path, code, told, want)
		}
	}
}
