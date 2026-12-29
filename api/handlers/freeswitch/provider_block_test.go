package freeswitch

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"callsign/models"
	"callsign/services/xmlcache"

	"github.com/gofiber/fiber/v2"
)

func TestProviderBlocksStopEveryTenantsCalls(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	h.Cache = xmlcache.New()
	// Steps are saved in the background; another connection would be to
	// another, empty database.
	if pool, err := h.DB.DB(); err == nil {
		pool.SetMaxOpenConns(1)
	}
	if err := h.DB.AutoMigrate(&models.ProviderBlock{}, &models.EmergencyCall{}, &models.Gateway{}, &models.Tenant{}, &models.RoutingGrant{}, &models.DefaultOutboundRoute{},
		&models.EmergencyRoute{}, &models.Dialplan{}, &models.DialplanDetail{}, &models.FeatureCode{}, &models.SpeedDialGroup{}, &models.PageGroup{},
		&models.Bridge{}, &models.Location{}, &models.CallEvent{}, &models.CallRecord{}); err != nil {
		t.Fatal(err)
	}
	h.DB.Create(&models.Destination{TenantID: tenant.ID, DestinationNumber: "+15551234567", Enabled: true, DestinationType: models.DestRingGroup, DestinationTarget: "6000"})
	h.DB.Create(&models.Destination{TenantID: 2, DestinationNumber: "+15557654321", Enabled: true, DestinationType: models.DestRingGroup, DestinationTarget: "6999"})
	in := func(from, to string) string {
		return h.handleDialplan(&XMLCurlRequest{Section: "dialplan", Context: "public", DestinationNumber: to, CallerIDNumber: from})
	}
	out := func(domain, to string) string {
		return h.handleDialplan(&XMLCurlRequest{Section: "dialplan", Context: domain, DestinationNumber: to})
	}
	// Fill the cache first: a new rule applies to the next call all the same.
	if x := in("+14155550100", "15551234567"); strings.Contains(x, "call_block") || strings.Contains(x, "<!--") || !strings.Contains(x, "inbound_") {
		t.Fatalf("no blocks yet:\n%s", x)
	}
	out("a.test", "+19005551234")

	h.DB.Create(&models.ProviderBlock{Direction: models.BlockInbound, Number: "+14155550100", MatchType: "exact", Action: "busy", Enabled: true, Notes: "private"})
	h.DB.Create(&models.ProviderBlock{Direction: models.BlockOutbound, Number: "+1900", MatchType: "prefix", Action: "reject", Enabled: true})
	h.DB.Create(&models.ProviderBlock{Direction: models.BlockInbound, MatchType: "anonymous", Action: "reject", Enabled: true})

	for _, to := range []string{"15551234567", "5557654321"} {
		x := in("4155550100", to)
		for _, want := range []string{`<extension name="call_block_p1">`, `expression="^4155550100$"`, `data="486 Busy Here"`, `callsign_call_block=p1"`, "inbound_"} {
			if !strings.Contains(x, want) {
				t.Errorf("to %s: missing %s in\n%s", to, want, x)
			}
		}
		if strings.Index(x, "call_block_p1") > strings.Index(x, "inbound_+") {
			t.Error("the block must come before the route")
		}
		if x := in("+14155550199", to); strings.Contains(x, "call_block") || strings.Contains(x, "<!--") {
			t.Errorf("another caller is blocked:\n%s", x)
		}
	}
	if x := in("anonymous", "15557654321"); !strings.Contains(x, `data="tenant_id=2"`) || !strings.Contains(x, "call_block_p3") {
		t.Errorf("a hidden caller:\n%s", x)
	}
	for _, d := range []string{"a.test", "b.test"} {
		if x := out(d, "+19005551234"); !strings.Contains(x, `<extension name="call_block_out_p2">`) || !strings.Contains(x, "603 Decline") {
			t.Errorf("%s may call a blocked number:\n%s", d, x)
		}
		if x := out(d, "+14155550100"); strings.Contains(x, "call_block_out") || strings.Contains(x, "provider's call blocks") {
			t.Errorf("%s: a rule for calls in stops calls out", d)
		}
	}

	// The list shown to people is for no caller, not for a hidden one.
	if x := h.handleDialplan(&XMLCurlRequest{Section: "dialplan", Context: "public", DestinationNumber: "15551234567", AnyCaller: true}); strings.Contains(x, "call_block") {
		t.Error("the debugger shows a block for no caller")
	}

	page := func(body string) (planAnswer, string) {
		app := fiber.New()
		app.Post("/plan", func(c *fiber.Ctx) error {
			c.Locals("tenant_id", tenant.ID)
			c.Locals("role", models.RoleTenantAdmin)
			return h.ViewDialPlan(c)
		})
		req := httptest.NewRequest("POST", "/plan", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, 10000)
		if err != nil {
			t.Fatal(err)
		}
		var raw bytes.Buffer
		raw.ReadFrom(resp.Body)
		var a planAnswer
		if err := json.Unmarshal(raw.Bytes(), &a); err != nil {
			t.Fatal(err, raw.String())
		}
		return a, raw.String()
	}
	for body, want := range map[string]string{
		`{"number":"+19005551234","extension":"1001"}`:                   "refused Stopped by a call block: numbers starting +1900 (on the provider's list)",
		`{"number":"15551234567","incoming":true,"from":"4155550100"}`:   "refused Stopped by a call block: +14155550100 (on the provider's list)",
		`{"number":"15551234567","incoming":true,"from":"+14155550199"}`: "answered Rings the group",
		`{"number":"15551234567","incoming":true}`:                       "refused Stopped by a call block: callers without a number (on the provider's list)",
	} {
		a, raw := page(body)
		if a.Data.Walk == nil || a.Data.Walk.Outcome+" "+a.Data.Walk.Text != want {
			t.Errorf("%s: %+v, want %s", body, a.Data.Walk, want)
		}
		if strings.Contains(raw, "private") {
			t.Error("a tenant sees the provider's notes")
		}
	}

	// A call record counts for the provider's rule, and says whose it is.
	rec := models.CallRecord{TenantID: 2, StartTime: time.Now()}
	h.recordCallJourney(&rec, &XMLCDRData{Variables: XMLVariables{CallBlock: "p1"}})
	var step models.CallEvent
	for i := 0; i < 100 && h.DB.Where("kind = ?", models.StepBlocked).First(&step).Error != nil; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(step.Detail, "on the provider's list") {
		t.Errorf("journey: %+v", step)
	}

	// Emergency services may be calling back.
	h.DB.Create(&models.EmergencyCall{TenantID: tenant.ID, CallID: "a", Number: "911", StartedAt: time.Now()})
	if strings.Contains(in("4155550100", "15551234567"), "call_block") {
		t.Error("blocked after an emergency call")
	}
	if !strings.Contains(in("4155550100", "15557654321"), "call_block") {
		t.Error("another tenant's blocks lifted too")
	}
}
