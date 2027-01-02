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

type planAnswer struct {
	Error string
	Data  struct {
		Plans  []planList
		Lifted bool `json:"blocks_lifted"`
		Walk   *planWalk
	}
}

func TestDialPlanPage(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	h.Cache = xmlcache.New()
	if err := h.DB.AutoMigrate(&models.Gateway{}, &models.Tenant{}, &models.RoutingGrant{}, &models.DefaultOutboundRoute{}, &models.EmergencyRoute{}, &models.EmergencyCall{},
		&models.Dialplan{}, &models.DialplanDetail{}, &models.FeatureCode{}, &models.SpeedDialGroup{}, &models.PageGroup{}, &models.Bridge{},
		&models.Location{}, &models.ExtensionProfile{}, &models.FaxBox{}, &models.Device{}, &models.ClientRegistration{}); err != nil {
		t.Fatal(err)
	}
	id := tenant.ID
	trunk := models.Gateway{GatewayName: "secret_carrier", Enabled: true}
	h.DB.Create(&trunk)
	h.DB.Create(&models.DefaultOutboundRoute{Name: "National", DigitPrefix: "+1", DigitMin: 11, DigitMax: 12, TollAllow: "domestic", GatewayID: trunk.ID, Enabled: true})
	h.DB.Create(&models.DefaultOutboundRoute{Name: "No 900", DialString: `^\+1900\d{7}$`, Action: models.RouteRefuse, TenantID: &id, Enabled: true})
	gone := models.RingGroup{TenantID: id, Name: "Old group", Extension: "6000", Enabled: true}
	h.DB.Create(&gone)
	h.DB.Delete(&gone)
	if l := models.DialTargetLabel(h.DB, id, "6000"); l != "Ring group Sales (6000)" {
		t.Errorf("a deleted group's name: %q", l)
	}
	h.DB.Create(&models.CallBlock{TenantID: id, Number: "+15550000000", MatchType: "exact", Direction: models.BlockInbound, Action: "busy", Enabled: true})
	h.DB.Create(&models.Destination{TenantID: id, DestinationNumber: "+15551234567", Enabled: true, DestinationType: models.DestRingGroup, DestinationTarget: "6000",
		ReturningCallers: models.ReturningCallers{ReturnHours: 24, ReturnRingSec: 15}})
	h.DB.Create(&models.Destination{TenantID: 2, DestinationNumber: "+15557654321", Enabled: true, DestinationType: models.DestRingGroup, DestinationTarget: "6999"})
	h.DB.Create(&models.Extension{TenantID: id, Extension: "1002", Domain: "a.test", Password: "very-secret", Enabled: true, TollAllow: "none"})
	h.DB.Create(&models.Extension{TenantID: id, Extension: "1003", Domain: "a.test", Password: "x", Enabled: true, UserContext: "b.test"})
	h.DB.Create(&models.Dialplan{TenantID: &id, DialplanName: "Loop", DialplanContext: "a.test", Enabled: true, DialplanOrder: 1,
		DialplanXML: `<extension name="loop"><condition field="destination_number" expression="^77$"><action application="transfer" data="77 XML a.test"/></condition></extension>`})
	h.DB.Create(&models.Dialplan{TenantID: &id, DialplanName: "Odd", DialplanContext: "a.test", Enabled: true, DialplanOrder: 2,
		DialplanXML: `<extension name="odd"><condition field="${db(select/a/b)}" expression="^1$"/></extension>`})
	h.DB.Create(&models.Dialplan{TenantID: &id, DialplanName: "Broken", DialplanContext: "a.test", Enabled: true, DialplanOrder: 3,
		DialplanXML: `<extension name="b"><condition></extension>`})

	role := models.RoleTenantAdmin
	app := fiber.New()
	app.Post("/plan", func(c *fiber.Ctx) error {
		c.Locals("tenant_id", id)
		c.Locals("role", role)
		return h.ViewDialPlan(c)
	})
	ask := func(body string) (planAnswer, string) {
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
		if strings.Contains(raw.String(), "very-secret") || strings.Contains(raw.String(), "a1-hash") {
			t.Errorf("%s shows a phone's password", body)
		}
		return a, raw.String()
	}

	a, raw := ask(`{}`)
	if a.Data.Walk != nil || len(a.Data.Plans) != 1 || len(a.Data.Plans[0].Steps) < 12 {
		t.Fatalf("plan: %s", raw)
	}
	kinds := map[string]planStep{}
	for i, s := range a.Data.Plans[0].Steps {
		if s.Key != i || s.Name == "" || (s.Match == "" && s.Problem == "") {
			t.Errorf("step %d: %+v", i, s)
		}
		kinds[s.Kind+" "+s.Name] = s
	}
	for _, want := range []string{"rule No 900", "rule National", "ring_group Sales", "dial_plan Loop", "extension Extension 1002"} {
		if _, ok := kinds[want]; !ok {
			t.Errorf("no %q in %v", want, kinds)
		}
	}
	if s := kinds["dial_plan Broken"]; !strings.Contains(s.Problem, "broken") {
		t.Errorf("broken plan: %+v", s)
	}
	if s := kinds["rule National"]; !s.Provider || s.Does != "Goes out on the provider's trunks" {
		t.Errorf("provider's rule: %+v", s)
	}

	for _, c := range []struct{ body, outcome, text string }{
		{`{"number":"555 234-9999","extension":"1001"}`, "out", "provider's trunks, as +15552349999"},
		{`{"number":"5552349999","extension":"1002"}`, "refused", "isn't allowed outside calls"},
		{`{"number":"19005551234","extension":"1001"}`, "refused", "This rule refuses it"},
		{`{"number":"1002","extension":"1001"}`, "answered", "Rings the extension"},
		{`{"number":"6000"}`, "answered", "Rings the group"},
		{`{"number":"77"}`, "none", "keeps being sent on"},
		{`{"number":"88"}`, "none", "Nothing takes 88"},
		{`{"number":"1001","extension":"1003"}`, "unknown", "isn't this tenant's own"},
		{`{"number":"15551234567","incoming":true,"from":"+15558889999"}`, "answered", "Rings the group"},
		{`{"number":"15551234567","incoming":true,"from":"+15550000000"}`, "refused", "call block"},
	} {
		a, raw := ask(c.body)
		if w := a.Data.Walk; w == nil || w.Outcome != c.outcome || !strings.Contains(w.Text, c.text) {
			t.Errorf("%s: %+v %s", c.body, w, a.Error)
		}
		if strings.Contains(raw, "secret_carrier") {
			t.Errorf("%s names the provider's trunk", c.body)
		}
	}
	if a, _ := ask(`{"number":"88"}`); len(a.Data.Walk.Unsure) != 1 {
		t.Errorf("unsure: %+v", a.Data.Walk)
	}
	for _, body := range []string{`{"number":"abc"}`, `{"number":"1","extension":"4444"}`, `{"number":"+15557654321","incoming":true}`, `{"number":"5557654321","incoming":true}`} {
		if a, raw := ask(body); a.Error == "" || strings.Contains(raw, "6999") {
			t.Errorf("%s: %s", body, raw)
		}
	}
	h.DB.Create(&models.EmergencyCall{TenantID: id, CallID: "a", Number: "911", StartedAt: time.Now()})
	if a, _ := ask(`{"number":"15551234567","incoming":true,"from":"+15550000000"}`); !a.Data.Lifted || a.Data.Walk.Outcome != "answered" {
		t.Errorf("after an emergency call: %+v", a.Data)
	}
	role = models.RoleSystemAdmin
	if _, raw := ask(`{"number":"5552349999","extension":"1001"}`); !strings.Contains(raw, "secret_carrier") {
		t.Error("the provider can't see its own trunk")
	}
}

func TestReadablePatterns(t *testing.T) {
	for in, want := range map[string]string{
		`^1001$`: "1001", `^\*50(\d+)$`: "*50 + digits", `^\*58(\d{2})$`: "*58 + 2 digits", `^(\d{3,5})$`: "3–5 digits", `^\*0(\d)$`: "*0 + a digit",
		`^\+15551234567$`: "+15551234567", `^vmdeposit-(\d+)$`: "vmdeposit- + digits",
		`^(911|933)$`: "^(911|933)$", `^1?([2-9]\d{2}[2-9]\d{6})$`: "^1?([2-9]\\d{2}[2-9]\\d{6})$", `^1.*$`: "^1.*$", `^12+$`: "^12+$", `5`: "5",
	} {
		if got := readable(in); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}
