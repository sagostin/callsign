package handlers

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

func newBroadcastFixture(t *testing.T) (*gorm.DB, *fiber.App) {
	t.Helper()
	db, app := newIVRFixture(t)
	if err := db.AutoMigrate(&models.BroadcastCampaign{}, &models.BroadcastRecipient{}, &models.BroadcastOptOut{},
		&models.Gateway{}, &models.Tenant{}, &models.RoutingGrant{}, &models.DefaultOutboundRoute{}, &models.CallBlock{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&models.ModuleState{Scope: models.ModuleScopeTenant, ScopeID: 1, Module: models.ModuleCallBroadcast, Enabled: true})
	db.Create(&models.Destination{TenantID: 1, DestinationNumber: "+15125550142", Enabled: true})
	db.Create(&models.Destination{TenantID: 2, DestinationNumber: "+15125550199", Enabled: true})
	db.Create(&models.Gateway{GatewayName: "main", Enabled: true})
	db.Create(&models.DefaultOutboundRoute{Name: "LD", DigitPrefix: "+1", Enabled: true, GatewayID: 1})
	h := &Handler{DB: db}
	g := app.Group("/broadcast")
	g.Get("/", h.ListBroadcasts)
	g.Post("/", h.CreateBroadcast)
	g.Get("/opt-outs", h.ListBroadcastOptOuts)
	g.Post("/opt-outs", h.AddBroadcastOptOuts)
	g.Delete("/opt-outs/:id", h.DeleteBroadcastOptOut)
	g.Get("/:id", h.GetBroadcast)
	g.Put("/:id", h.UpdateBroadcast)
	g.Delete("/:id", h.DeleteBroadcast)
	g.Post("/:id/start", h.StartBroadcast)
	g.Post("/:id/stop", h.StopBroadcast)
	g.Get("/:id/recipients", h.ListBroadcastRecipients)
	return db, app
}

type obj = map[string]interface{}

func readBroadcast(t *testing.T, body string) broadcastView {
	t.Helper()
	var out struct{ Data broadcastView }
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return out.Data
}

func TestBroadcastSaving(t *testing.T) {
	db, app := newBroadcastFixture(t)
	code, body := ivrRequest(t, app, "POST", "/broadcast", obj{
		"name": "Closed", "say": "We are closed.", "caller_id": "+15125550142",
		"recipients": []string{"(512) 555-0101\n5125550101, 1001", "+1 512 555 0102"},
		// Not a client's to set.
		"status": "running", "tenant_id": 2, "note": "x",
	})
	if code != 201 {
		t.Fatalf("%d %s", code, body)
	}
	b := readBroadcast(t, body)
	if b.Status != models.BroadcastStatusDraft || b.TenantID != 1 || b.Note != "" ||
		fmt.Sprint(b.Recipients) != "[+15125550101 1001 +15125550102]" || b.Counts.Total != 3 || !b.OptOut || b.WindowStart != "09:00" {
		t.Fatalf("%+v", b)
	}
	path := fmt.Sprintf("/broadcast/%d", b.ID)

	for want, in := range map[string]obj{
		"emergency number":       {"recipients": []string{"911"}},
		"another country":        {"recipients": []string{"+447700900123"}},
		"isn't a phone number":   {"recipients": []string{"Jane}&system(x)"}},
		"one of your numbers":    {"caller_id": "+15125550199"},
		"not both":               {"play": "recording:1"},
		"brackets":               {"caller_name": "x}y"},
		"Calls at once":          {"concurrent_limit": 500},
		"end after they start":   {"window_start": "20:00"},
		"choose a recording":     {"say": "", "play": "http://evil.test/x"},
		"doesn't exist":          {"say": "", "play": "recording:99"},
		"Give the broadcast a n": {"name": " "},
	} {
		if code, body := ivrRequest(t, app, "PUT", path, in); code != 400 || !strings.Contains(body, want) {
			t.Errorf("%v: %d %s", in, code, body)
		}
	}

	// Someone already called keeps their result and stays off the new list.
	db.Model(&models.BroadcastRecipient{}).Where("number = ?", "+15125550101").Update("status", models.BroadcastAnswered)
	code, body = ivrRequest(t, app, "PUT", path, obj{"opt_out": false, "window_start": "", "window_end": "", "recipients": []string{"5125550101", "5125550103"}})
	if b = readBroadcast(t, body); code != 200 || b.OptOut || b.WindowStart != "" || b.Name != "Closed" ||
		b.Counts.Answered != 1 || b.Counts.Pending != 1 || b.Counts.Total != 2 || b.Counts.Progress != 50 {
		t.Fatalf("%d %s", code, body)
	}

	// Another tenant's is out of reach.
	db.Create(&models.BroadcastCampaign{ID: 50, TenantID: 2, Name: "Theirs"})
	for _, m := range []string{"GET", "PUT", "DELETE"} {
		if code, _ := ivrRequest(t, app, m, "/broadcast/50", obj{"name": "x"}); code != 404 {
			t.Errorf("%s another tenant's: %d", m, code)
		}
	}
	if code, _ := ivrRequest(t, app, "POST", "/broadcast/50/start", obj{}); code != 404 {
		t.Errorf("start another tenant's: %d", code)
	}
	if _, body := ivrRequest(t, app, "GET", "/broadcast", nil); strings.Contains(body, "Theirs") {
		t.Error("lists another tenant's")
	}
}

func TestBroadcastStartStop(t *testing.T) {
	db, app := newBroadcastFixture(t)
	db.Model(&models.Tenant{}).Where("id = 1").Update("settings", `{"timezone":"America/Chicago"}`)
	_, body := ivrRequest(t, app, "POST", "/broadcast", obj{"name": "Closed", "say": "Hi", "recipients": []string{"5125550101"}})
	id := readBroadcast(t, body).ID
	path := fmt.Sprintf("/broadcast/%d", id)
	start := func(in obj) (int, string) { return ivrRequest(t, app, "POST", path+"/start", in) }

	if code, body := start(obj{}); code != 400 || !strings.Contains(body, "which of your numbers") {
		t.Fatalf("no caller ID: %d %s", code, body)
	}
	ivrRequest(t, app, "PUT", path, obj{"caller_id": "+15125550142"})
	if code, body := start(obj{}); code != 503 {
		t.Fatalf("no phone system: %d %s", code, body)
	}
	if code, _ := start(obj{"at": "2020-01-01T09:00"}); code != 400 {
		t.Error("scheduled in the past")
	}
	chicago, _ := time.LoadLocation("America/Chicago")
	at := time.Now().In(chicago).Add(48 * time.Hour).Truncate(time.Minute)
	code, body := start(obj{"at": at.Format("2006-01-02T15:04")})
	b := readBroadcast(t, body)
	if code != 200 || b.Status != models.BroadcastStatusScheduled || !b.ScheduledAt.Equal(at) || b.ScheduledLocal != at.Format("2006-01-02T15:04") {
		t.Fatalf("%d %s", code, body)
	}
	if code, body = ivrRequest(t, app, "POST", path+"/stop", nil); code != 200 || readBroadcast(t, body).ScheduledAt != nil {
		t.Fatalf("stop: %d %s", code, body)
	}
	if code, _ = ivrRequest(t, app, "POST", path+"/stop", nil); code != 409 {
		t.Errorf("stop twice: %d", code)
	}

	db.Model(&models.BroadcastCampaign{}).Where("id = ?", id).Update("status", models.BroadcastStatusRunning)
	for _, m := range []string{"PUT", "DELETE"} {
		if code, _ := ivrRequest(t, app, m, path, obj{"name": "x"}); code != 409 {
			t.Errorf("%s while running: %d", m, code)
		}
	}
	db.Model(&models.BroadcastCampaign{}).Where("id = ?", id).Update("status", models.BroadcastStatusCompleted)
	if code, _ := start(obj{}); code != 409 {
		t.Error("restarted a finished one")
	}
	if code, body := ivrRequest(t, app, "GET", path+"/recipients?status=pending", nil); code != 200 || !strings.Contains(body, `"total":1`) {
		t.Errorf("%d %s", code, body)
	}
	if code, _ := ivrRequest(t, app, "DELETE", path, nil); code != 200 {
		t.Error("couldn't delete")
	}
	var left int64
	if db.Model(&models.BroadcastRecipient{}).Count(&left); left != 0 {
		t.Errorf("%d numbers left behind", left)
	}
}

func TestBroadcastModuleAndOptOuts(t *testing.T) {
	db, app := newBroadcastFixture(t)
	_, body := ivrRequest(t, app, "POST", "/broadcast", obj{"name": "x", "say": "Hi", "recipients": []string{"1001"}})
	path := fmt.Sprintf("/broadcast/%d/start", readBroadcast(t, body).ID)
	db.Where("1 = 1").Delete(&models.ModuleState{})
	if code, body := ivrRequest(t, app, "POST", path, obj{"at": time.Now().Add(time.Hour).Format(time.RFC3339)}); code != 400 || !strings.Contains(body, "turned off") {
		t.Errorf("off by default: %d %s", code, body)
	}

	if code, body := ivrRequest(t, app, "POST", "/broadcast/opt-outs", obj{"numbers": []string{"(512) 555-0101", "5125550101"}}); code != 200 || strings.Count(body, "+15125550101") != 1 {
		t.Fatalf("%d %s", code, body)
	}
	db.Create(&models.BroadcastOptOut{ID: 9, TenantID: 2, Number: "+15125550102"})
	if code, _ := ivrRequest(t, app, "DELETE", "/broadcast/opt-outs/9", nil); code != 404 {
		t.Error("removed another tenant's opt-out")
	}
	if code, body := ivrRequest(t, app, "DELETE", "/broadcast/opt-outs/1", nil); code != 200 {
		t.Errorf("%d %s", code, body)
	}
}
