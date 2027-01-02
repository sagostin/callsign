package handlers

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// rgqFixture is a handler on an in-memory DB with two tenants; requests
// act as tenant 1.
type rgqFixture struct {
	db  *gorm.DB
	app *fiber.App
	ext map[string]uint // tenant 1 extension number -> id
}

func newRGQFixture(t *testing.T) *rgqFixture {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Tenant{}, &models.Extension{}, &models.RingGroup{},
		&models.RingGroupDestination{}, &models.Queue{}, &models.QueueAgent{}, &models.QueueSkill{}, &models.QueueSkillAgent{}, &models.VoicemailBox{}); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(models.NumberModels()...); err != nil {
		t.Fatal(err)
	}
	f := &rgqFixture{db: db, ext: map[string]uint{}}
	for _, tn := range []models.Tenant{{ID: 1, Name: "One", Domain: "one.test"}, {ID: 2, Name: "Two", Domain: "two.test"}} {
		if err := db.Create(&tn).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, e := range []struct {
		tenant uint
		num    string
	}{{1, "1001"}, {1, "1002"}, {1, "1003"}, {2, "2001"}} {
		ext := models.Extension{TenantID: e.tenant, Extension: e.num}
		if err := db.Create(&ext).Error; err != nil {
			t.Fatal(err)
		}
		// Each extension has a mailbox, so voicemail destinations validate.
		if err := db.Create(&models.VoicemailBox{TenantID: e.tenant, ExtensionID: ext.ID, Extension: e.num, Enabled: true}).Error; err != nil {
			t.Fatal(err)
		}
		if e.tenant == 1 {
			f.ext[e.num] = ext.ID
		} else {
			f.ext["other:"+e.num] = ext.ID
		}
	}

	h := &Handler{DB: db}
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		c.Locals("claims", &middleware.Claims{UserID: 1})
		c.Locals("tenant_id", uint(1))
		return c.Next()
	})
	app.Post("/ring-groups", h.CreateRingGroup)
	app.Get("/ring-groups/:id", h.GetRingGroup)
	app.Put("/ring-groups/:id", h.UpdateRingGroup)
	app.Post("/queues", h.CreateQueue)
	app.Get("/queues/:id", h.GetQueue)
	app.Put("/queues/:id", h.UpdateQueue)
	f.app = app
	return f
}

func (f *rgqFixture) do(t *testing.T, method, path, body string, wantStatus int, out interface{}) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := f.app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != wantStatus {
		t.Fatalf("%s %s: status %d, want %d: %s", method, path, resp.StatusCode, wantStatus, raw)
	}
	if out != nil {
		env := struct {
			Data json.RawMessage `json:"data"`
		}{}
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(env.Data, out); err != nil {
			t.Fatalf("decode %s: %v", env.Data, err)
		}
	}
}

func TestRingGroupRoundTrip(t *testing.T) {
	f := newRGQFixture(t)

	// The payload RingGroupForm.vue sends.
	create := `{
		"name": "Sales", "extension": "500", "strategy": "sequence",
		"ring_timeout": 25, "enabled": false, "skip_busy_members": false,
		"timeout_destination_type": "voicemail", "timeout_destination": "1001",
		"ringback_tone": "local_stream://default",
		"destinations": [
			{"destination_type": "extension", "destination": "1002"},
			{"destination_type": "external", "destination": "+15551234567"},
			{"destination_type": "extension", "destination": "1001"}
		]
	}`
	var created models.RingGroup
	f.do(t, "POST", "/ring-groups", create, 201, &created)

	var got models.RingGroup
	f.do(t, "GET", fmt.Sprintf("/ring-groups/%d", created.ID), "", 200, &got)
	if got.Name != "Sales" || got.Extension != "500" || got.Strategy != models.RingStrategySequence ||
		got.RingTimeout != 25 || got.Enabled || got.SkipBusyMembers ||
		got.TimeoutDestinationType != "voicemail" || got.TimeoutDestination != "1001" ||
		got.RingbackTone != "local_stream://default" {
		t.Fatalf("stored ring group wrong: %+v", got)
	}
	if len(got.Destinations) != 3 {
		t.Fatalf("destinations: %+v", got.Destinations)
	}
	d := got.Destinations
	if d[0].Destination != "1002" || d[0].ExtensionID != f.ext["1002"] || d[0].Priority != 1 ||
		d[1].DestinationType != "external" || d[1].Destination != "+15551234567" || d[1].ExtensionID != 0 ||
		d[2].Destination != "1001" || d[2].Priority != 3 || d[0].TenantID != 1 {
		t.Fatalf("destinations wrong: %+v", d)
	}

	// The form sends the full record back; reorder and drop one.
	update := `{
		"name": "Sales Team", "extension": "501", "strategy": "simultaneous",
		"ring_timeout": 40, "enabled": true, "skip_busy_members": true,
		"timeout_destination_type": "hangup", "timeout_destination": "1001",
		"ringback_tone": "",
		"destinations": [
			{"destination_type": "extension", "destination": "1001"},
			{"destination_type": "extension", "destination": "1003"}
		]
	}`
	f.do(t, "PUT", fmt.Sprintf("/ring-groups/%d", created.ID), update, 200, nil)
	f.do(t, "GET", fmt.Sprintf("/ring-groups/%d", created.ID), "", 200, &got)
	if got.Name != "Sales Team" || got.Extension != "501" || got.RingTimeout != 40 || !got.Enabled ||
		!got.SkipBusyMembers || got.TimeoutDestinationType != "hangup" || got.TimeoutDestination != "" ||
		got.RingbackTone != "" {
		t.Fatalf("updated ring group wrong: %+v", got)
	}
	if len(got.Destinations) != 2 || got.Destinations[0].Destination != "1001" || got.Destinations[1].Destination != "1003" {
		t.Fatalf("destinations not replaced: %+v", got.Destinations)
	}

	// A partial update (no destinations, no enabled) keeps both.
	f.do(t, "PUT", fmt.Sprintf("/ring-groups/%d", created.ID), `{"name":"Renamed"}`, 200, nil)
	f.do(t, "GET", fmt.Sprintf("/ring-groups/%d", created.ID), "", 200, &got)
	if got.Name != "Renamed" || !got.Enabled || got.RingTimeout != 40 || len(got.Destinations) != 2 {
		t.Fatalf("partial update changed other fields: %+v", got)
	}

	// Another tenant's extension, an unknown one, or a bad strategy is
	// rejected and changes nothing.
	for _, bad := range []string{
		`{"destinations":[{"destination_type":"extension","destination":"2001"}]}`,
		`{"destinations":[{"destination_type":"extension","destination":"9999"}]}`,
		`{"destinations":[{"destination_type":"device","destination":"1001"}]}`,
		`{"strategy":"bogus"}`,
		`{"ring_timeout":0}`,
	} {
		f.do(t, "PUT", fmt.Sprintf("/ring-groups/%d", created.ID), bad, 400, nil)
	}
	f.do(t, "GET", fmt.Sprintf("/ring-groups/%d", created.ID), "", 200, &got)
	if len(got.Destinations) != 2 || got.Strategy != models.RingStrategySimultaneous {
		t.Fatalf("rejected update changed the group: %+v", got)
	}
}

func TestQueueRoundTrip(t *testing.T) {
	f := newRGQFixture(t)

	// The payload QueueForm.vue sends.
	create := fmt.Sprintf(`{
		"name": "Support", "extension": "8000", "strategy": "longest-idle-agent",
		"enabled": true,
		"agents": [
			{"extension_id": %d, "tier_level": 1, "tier_position": 1},
			{"extension_id": %d, "tier_level": 2, "tier_position": 2}
		],
		"max_wait_time": 0, "max_wait_time_no_agent": 0, "moh_sound": "",
		"tier_rules_apply": false, "tier_rule_wait_sec": 45,
		"exit_action": "voicemail", "exit_destination": "1001",
		"announce_position": false, "announce_wait_time": true, "announce_frequency": 30
	}`, f.ext["1001"], f.ext["1002"])
	var created models.Queue
	f.do(t, "POST", "/queues", create, 201, &created)

	var got models.Queue
	f.do(t, "GET", fmt.Sprintf("/queues/%d", created.ID), "", 200, &got)
	if got.Name != "Support" || got.Extension != "8000" || got.Strategy != models.QueueStrategyLongestIdle ||
		got.MaxWaitTime != 0 || got.MaxWaitTimeNoAgent != 0 || got.TierRulesApply || got.TierRuleWaitSec != 45 ||
		got.ExitAction != "voicemail" || got.ExitDestination != "1001" || got.AnnouncePosition ||
		!got.AnnounceWaitTime || got.AnnounceFrequency != 30 || !got.Enabled {
		t.Fatalf("stored queue wrong: %+v", got)
	}
	if len(got.Agents) != 2 {
		t.Fatalf("agents: %+v", got.Agents)
	}
	a := got.Agents[0]
	if a.ExtensionID != f.ext["1001"] || a.AgentName != "1001@one.test" || a.Contact != "user/1001@one.test" ||
		a.TierLevel != 1 || a.TenantID != 1 || a.Status != models.AgentStatusLoggedOut {
		t.Fatalf("agent wrong: %+v", a)
	}
	if got.Agents[1].AgentName != "1002@one.test" || got.Agents[1].TierLevel != 2 {
		t.Fatalf("agent wrong: %+v", got.Agents[1])
	}

	// An agent that is logged in keeps its row and status across saves.
	keptID := got.Agents[0].ID
	f.db.Model(&models.QueueAgent{}).Where("id = ?", keptID).Update("status", models.AgentStatusAvailable)

	update := fmt.Sprintf(`{
		"name": "Support", "extension": "8000", "strategy": "simultaneous", "enabled": true,
		"agents": [
			{"extension_id": %d, "tier_level": 1, "tier_position": 1},
			{"extension_id": %d, "tier_level": 1, "tier_position": 2}
		],
		"max_wait_time": 300, "max_wait_time_no_agent": 90, "moh_sound": "default",
		"tier_rules_apply": true, "tier_rule_wait_sec": 30,
		"exit_action": "hangup", "exit_destination": "1001",
		"announce_position": true, "announce_wait_time": false, "announce_frequency": 60
	}`, f.ext["1003"], f.ext["1001"])
	f.do(t, "PUT", fmt.Sprintf("/queues/%d", created.ID), update, 200, nil)
	f.do(t, "GET", fmt.Sprintf("/queues/%d", created.ID), "", 200, &got)
	if got.Strategy != models.QueueStrategyRingAll || got.MaxWaitTime != 300 || got.MaxWaitTimeNoAgent != 90 ||
		got.MohSound != "" || !got.TierRulesApply || got.ExitAction != "hangup" || got.ExitDestination != "" ||
		!got.AnnouncePosition || got.AnnounceWaitTime || got.AnnounceFrequency != 60 {
		t.Fatalf("updated queue wrong: %+v", got)
	}
	if len(got.Agents) != 2 || got.Agents[0].AgentName != "1003@one.test" || got.Agents[1].ID != keptID ||
		got.Agents[1].Status != models.AgentStatusAvailable || got.Agents[1].TierPosition != 2 {
		t.Fatalf("agents not synced: %+v", got.Agents)
	}

	// A partial update keeps agents and enabled.
	f.do(t, "PUT", fmt.Sprintf("/queues/%d", created.ID), `{"name":"Help Desk"}`, 200, nil)
	f.do(t, "GET", fmt.Sprintf("/queues/%d", created.ID), "", 200, &got)
	if got.Name != "Help Desk" || !got.Enabled || len(got.Agents) != 2 || got.MaxWaitTime != 300 {
		t.Fatalf("partial update changed other fields: %+v", got)
	}

	// Another tenant's extension, an unknown strategy, or the old string
	// agents format is rejected.
	for _, bad := range []string{
		fmt.Sprintf(`{"agents":[{"extension_id":%d}]}`, f.ext["other:2001"]),
		`{"strategy":"bogus"}`,
		`{"agents":["1001"]}`,
	} {
		f.do(t, "PUT", fmt.Sprintf("/queues/%d", created.ID), bad, 400, nil)
	}
	f.do(t, "GET", fmt.Sprintf("/queues/%d", created.ID), "", 200, &got)
	if len(got.Agents) != 2 {
		t.Fatalf("rejected update changed agents: %+v", got.Agents)
	}
}

// A timeout or exit destination must exist in the tenant.
func TestRingGroupQueueDestinationsValidated(t *testing.T) {
	f := newRGQFixture(t)
	f.do(t, "POST", "/ring-groups", `{"name":"A","extension":"501","timeout_destination_type":"queue","timeout_destination":"8999"}`, 400, nil)
	f.do(t, "POST", "/ring-groups", `{"name":"A","extension":"501","timeout_destination_type":"voicemail","timeout_destination":"2001"}`, 400, nil) // other tenant's box
	f.do(t, "POST", "/ring-groups", `{"name":"A","extension":"501","timeout_destination_type":"extension","timeout_destination":"1002"}`, 201, nil)
	f.do(t, "POST", "/queues", `{"name":"Q","extension":"8100","exit_action":"ring_group","exit_destination":"999"}`, 400, nil)
	f.do(t, "POST", "/queues", `{"name":"Q","extension":"8100","exit_action":"ring_group","exit_destination":"501"}`, 201, nil)
}

func TestQueueCallbackSettings(t *testing.T) {
	f := newRGQFixture(t)
	if err := f.db.AutoMigrate(&models.Destination{}); err != nil {
		t.Fatal(err)
	}
	f.db.Create(&models.Destination{TenantID: 1, DestinationNumber: "+15125550142", Enabled: true})
	f.db.Create(&models.Destination{TenantID: 2, DestinationNumber: "+15125550999", Enabled: true})

	var q models.Queue
	f.do(t, "POST", "/queues", `{"name":"Plain","extension":"8001"}`, 201, &q)
	if q.CallbackEnabled || q.CallbackInternational || q.CallbackThreshold != 5 || q.CallbackMaxAttempts != 3 || q.CallbackRetryDelay != 300 || q.CallbackExpireHours != 8 {
		t.Fatalf("defaults: %+v", q)
	}
	// 0 offers it to everyone; it must not turn into the default.
	f.do(t, "POST", "/queues", `{"name":"Sales","extension":"8002","callback_enabled":true,"callback_threshold":0,
		"callback_caller_id":"+15125550142","callback_international":true,"callback_max_attempts":2,"callback_retry_delay":60,"callback_expire_hours":4}`, 201, &q)
	path := fmt.Sprintf("/queues/%d", q.ID)
	f.do(t, "GET", path, "", 200, &q)
	want := func(when string) {
		t.Helper()
		if !q.CallbackEnabled || q.CallbackThreshold != 0 || q.CallbackCallerID != "+15125550142" || !q.CallbackInternational ||
			q.CallbackMaxAttempts != 2 || q.CallbackRetryDelay != 60 || q.CallbackExpireHours != 4 {
			t.Fatalf("%s: %+v", when, q)
		}
	}
	want("created")
	for _, bad := range []string{`{"callback_threshold":-1}`, `{"callback_max_attempts":0}`, `{"callback_max_attempts":11}`,
		`{"callback_retry_delay":5}`, `{"callback_expire_hours":0}`, `{"callback_expire_hours":100}`,
		`{"callback_caller_id":"+15125550999"}`} { // another tenant's number
		f.do(t, "PUT", path, bad, 400, nil)
	}
	// A queue whose number has gone can still be edited.
	f.db.Where("tenant_id = 1").Delete(&models.Destination{})
	f.do(t, "PUT", path, `{"name":"Sales team","callback_caller_id":"+15125550142"}`, 200, nil)
	f.do(t, "GET", path, "", 200, &q)
	want("after edits")
	f.do(t, "PUT", path, `{"callback_enabled":false,"callback_caller_id":""}`, 200, nil)
	f.do(t, "GET", path, "", 200, &q)
	if q.CallbackEnabled || q.CallbackCallerID != "" {
		t.Fatalf("not turned off: %+v", q)
	}
}

func TestRingGroupRingToneAndPrefix(t *testing.T) {
	f := newRGQFixture(t)
	var rg models.RingGroup
	f.do(t, "POST", "/ring-groups", `{"name":"Sales","extension":"500","alert_info":" sales ","caller_id_name_prefix":"Sales: "}`, 201, &rg)
	if rg.AlertInfo != "sales" || rg.CallerIDNamePrefix != "Sales: " {
		t.Fatalf("saved %+v", rg)
	}
	path := fmt.Sprintf("/ring-groups/%d", rg.ID)
	f.do(t, "PUT", path, `{"alert_info":"autoanswer"}`, 400, nil)
	f.do(t, "PUT", path, `{"name":"Sales team"}`, 200, &rg)
	if rg.AlertInfo != "sales" {
		t.Error("a save without a ring tone removed it")
	}
	rg = models.RingGroup{}
	f.do(t, "PUT", path, `{"alert_info":"","caller_id_name_prefix":""}`, 200, &rg)
	if rg.AlertInfo != "" || rg.CallerIDNamePrefix != "" {
		t.Errorf("clearing kept %+v", rg)
	}
}
