package freeswitch

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"callsign/config"
	"callsign/models"

	"github.com/lib/pq"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newDialplanTestHandler(t *testing.T) (*FSHandler, models.Tenant) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=private"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Tenant{}, &models.Destination{}, &models.CallBlock{}, &models.Extension{},
		&models.RingGroup{}, &models.Queue{}, &models.IVRMenu{}, &models.TimeCondition{}, &models.Conference{},
		&models.CallFlow{}, &models.HolidayList{}, &models.ModuleState{}, &models.TenantProfile{}); err != nil {
		t.Fatal(err)
	}
	tenant := models.Tenant{Name: "A", Domain: "a.test", Enabled: true}
	if err := db.Create(&tenant).Error; err != nil {
		t.Fatal("tenant:", err)
	}
	other := models.Tenant{Name: "B", Domain: "b.test", Enabled: true}
	db.Create(&other)
	db.Create(&models.Extension{TenantID: tenant.ID, Extension: "1001", Domain: "a.test", Password: "x", Enabled: true})
	db.Create(&models.RingGroup{TenantID: tenant.ID, Name: "Sales", Extension: "6000", Enabled: true})
	// Another tenant's ring group with an id the first tenant might guess.
	db.Create(&models.RingGroup{TenantID: other.ID, Name: "Theirs", Extension: "6999", Enabled: true})
	return &FSHandler{DB: db, Config: &config.Config{}}, tenant
}

func inbound(h *FSHandler, number string) string {
	return h.buildSingleDialplan(&XMLCurlRequest{Context: "public", DestinationNumber: number})
}

func TestInboundNumberRoutesIntoTenant(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	var rg models.RingGroup
	h.DB.Where("extension = ?", "6000").First(&rg)
	h.DB.Create(&models.Destination{TenantID: tenant.ID, DestinationNumber: "+15551234567", Enabled: true,
		DestinationType: models.DestRingGroup, DestinationTarget: "1"})
	h.DB.Create(&models.CallBlock{TenantID: tenant.ID, Number: "+15550000000", MatchType: "exact", Action: "busy", Enabled: true})

	// The carrier sends the number without "+".
	xml := inbound(h, "15551234567")
	for _, want := range []string{
		`data="domain_name=a.test"`,
		`data="tenant_id=1"`,
		`data="6000 XML a.test"`, // ring group id 1 → its extension, in the tenant's context
		`<condition field="caller_id_number" expression="^(?:(?:\+|011)15550000000$|`,
		`data="486 Busy Here"`,
	} {
		if !strings.Contains(xml, want) {
			t.Errorf("missing %s in:\n%s", want, xml)
		}
	}
	// The block is tried before the route.
	if strings.Index(xml, "call_block_") > strings.Index(xml, "inbound_") {
		t.Error("call block must come before the route")
	}
	// Ten-digit form also matches.
	if !strings.Contains(inbound(h, "5551234567"), "6000 XML a.test") {
		t.Error("10-digit form should match the stored E.164 number")
	}
	if inbound(h, "15559999999") != "" {
		t.Error("unknown number should produce nothing")
	}
}

func TestInboundTargetsStayInTenant(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	// Ring group id 2 belongs to the other tenant.
	h.DB.Create(&models.Destination{TenantID: tenant.ID, DestinationNumber: "+15551110000", Enabled: true,
		DestinationType: models.DestRingGroup, DestinationTarget: "2"})
	xml := inbound(h, "+15551110000")
	if strings.Contains(xml, "6999") || !strings.Contains(xml, "UNALLOCATED_NUMBER") {
		t.Fatalf("another tenant's ring group must not resolve:\n%s", xml)
	}
}

func TestInboundLegacyActionRewritten(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	h.DB.Create(&models.Destination{TenantID: tenant.ID, DestinationNumber: "+15552220000", Enabled: true,
		DestinationType: "extension", DestinationAction: "transfer 1001 XML default"})
	xml := inbound(h, "+15552220000")
	if !strings.Contains(xml, `data="1001 XML a.test"`) {
		t.Fatalf("legacy action should transfer into the tenant context:\n%s", xml)
	}
}

func TestIVRDialplanEntry(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	h.DB.Create(&models.IVRMenu{TenantID: tenant.ID, Name: "Main", Extension: "5000", Enabled: true})
	xml := h.buildIVRDialplans(&XMLCurlRequest{Context: "a.test"})
	for _, want := range []string{`expression="^5000$"`, `data="tenant_id=1"`, `callsign_app=ivr`, `application="socket"`} {
		if !strings.Contains(xml, want) {
			t.Errorf("missing %s in:\n%s", want, xml)
		}
	}
	// An ivr destination goes to the menu's extension.
	a := h.buildDestinationAction(models.DestIVR, "1", "a.test")
	if a.App != "transfer" || a.Data != "5000 XML a.test" {
		t.Fatalf("ivr destination = %+v", a)
	}
}

func TestTimeConditionXML(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	list := models.HolidayList{TenantID: tenant.ID, Name: "US", Enabled: true,
		Dates: []byte(`[{"date":"2026-12-25","name":"Christmas"}]`)}
	h.DB.Create(&list)
	tc := models.TimeCondition{TenantID: tenant.ID, Name: "Hours", Extension: "7000", Timezone: "America/Denver",
		Rules: models.TimeRules{
			{Weekdays: []int{1, 2, 3, 4, 5}, StartTime: "09:00", EndTime: "17:00"},
			{Weekdays: []int{6}, StartTime: "10:00", EndTime: "14:00"},
		},
		HolidayListID: &list.ID, HolidayDestType: "extension", HolidayDestValue: "1001",
		MatchDestType: models.DestRingGroup, MatchDestValue: "6000",
		NoMatchDestType: "hangup", Weekdays: pq.Int32Array{}, Enabled: true}
	h.DB.Create(&tc)

	xml := h.buildTimeConditionXML(&tc, &tenant, "a.test")
	if strings.Contains(xml, `break="never"`) {
		t.Fatal(`break="never" makes the time rule apply to every number`)
	}
	for _, want := range []string{
		`data="timezone=America/Denver" inline="true"`,
		`date-time="2026-12-25 00:00:00~2026-12-25 23:59:59"`,
		`wday="2,3,4,5,6" time-of-day="09:00-17:00"`,
		`wday="7" time-of-day="10:00-14:00"`,
		`data="6000 XML a.test"`,
		`_nomatch`,
	} {
		if !strings.Contains(xml, want) {
			t.Errorf("missing %s in:\n%s", want, xml)
		}
	}
	// Holiday first, windows next, no-match last.
	if !(strings.Index(xml, "_h0") < strings.Index(xml, "_r0") && strings.Index(xml, "_r1") < strings.Index(xml, "_nomatch")) {
		t.Errorf("wrong order:\n%s", xml)
	}
}

func TestTimeRuleExpressions(t *testing.T) {
	cases := []struct {
		r    models.TimeRule
		want []string
	}{
		{models.TimeRule{Weekdays: []int{0}, StartTime: "9:00", EndTime: "17:30"}, []string{`wday="1" time-of-day="09:00-17:30"`}},
		{models.TimeRule{StartTime: "22:00", EndTime: "06:00"}, []string{`time-of-day="22:00-23:59:59"`, `time-of-day="00:00-06:00"`}},
		{models.TimeRule{Weekdays: []int{0, 1, 2, 3, 4, 5, 6}, StartTime: "00:00", EndTime: "23:59"}, []string{""}},
	}
	for _, c := range cases {
		got := timeRuleExpressions(c.r)
		if strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("%+v: got %q want %q", c.r, got, c.want)
		}
	}
}

func TestModuleOffExtensionsUnavailable(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	h.DB.Create(&models.Queue{TenantID: tenant.ID, Name: "support", Extension: "8000", Enabled: true})
	h.DB.Create(&models.Conference{TenantID: tenant.ID, Name: "room", Extension: "3000", Enabled: true})
	req := &XMLCurlRequest{Context: "a.test"}

	if !strings.Contains(h.buildQueueDialplans(req), "callsign_app=queue") {
		t.Fatal("queue should route to the queue engine while the module is on")
	}
	off := false
	models.SetTenantModule(h.DB, tenant.ID, models.ModuleCallCenter, &off)
	models.SetTenantModule(h.DB, tenant.ID, models.ModuleConference, &off)
	for name, xml := range map[string]string{"queue": h.buildQueueDialplans(req), "conference": h.buildConferenceDialplans(req)} {
		if strings.Contains(xml, `application="socket"`) || !strings.Contains(xml, "ivr-call_cannot_be_completed_as_dialed") {
			t.Errorf("%s extension should answer as unavailable when its module is off:\n%s", name, xml)
		}
	}
}

func TestOutboundRouteRecording(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	h.DB.AutoMigrate(&models.DefaultOutboundRoute{}, &models.Gateway{}, &models.Tenant{}, &models.RoutingGrant{})
	gw := models.Gateway{GatewayName: "carrier", Enabled: true}
	h.DB.Create(&gw)
	h.DB.Create(&models.DefaultOutboundRoute{Name: "us", GatewayID: gw.ID, DigitMin: 10, DigitMax: 11, Enabled: true})
	req := &XMLCurlRequest{Context: "a.test", DestinationNumber: "5550100123"}

	xml := h.buildOutboundRoute(req)
	if !strings.Contains(xml, `field="${record_outbound}"`) ||
		!strings.Contains(xml, "execute_on_answer=record_session ${record_path}") ||
		strings.Contains(xml, `application="record_session"`) {
		t.Fatalf("outbound route should record on answer for record_outbound extensions:\n%s", xml)
	}
	if strings.Index(xml, "execute_on_answer") > strings.Index(xml, `application="bridge"`) {
		t.Fatal("recording must be set up before the bridge")
	}
	off := false
	models.SetTenantModule(h.DB, tenant.ID, models.ModuleRecording, &off)
	if strings.Contains(h.buildOutboundRoute(req), "record") {
		t.Fatal("no recording actions while the module is off")
	}
}

// Blocks on calls out stop them before any route, for that tenant only, and
// blocks on calls in don't.
func TestOutboundCallBlocks(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	add := func(number, direction string) models.CallBlock {
		b := models.CallBlock{TenantID: tenant.ID, Number: number, MatchType: models.BlockPrefix, Direction: direction, Action: "reject", Enabled: true}
		if err := h.DB.Create(&b).Error; err != nil {
			t.Fatal(err)
		}
		return b
	}
	out := add("+1900", models.BlockOutbound)
	add("+1555", models.BlockInbound)

	xml := h.outboundCallBlocks("a.test")
	for _, want := range []string{
		`expression="^\+?1900"`,
		`expression="^\+?\d{7,}$"`, // outside numbers only: never 911
		fmt.Sprintf(`data="callsign_call_block=%d"`, out.ID),
		`data="603 Decline"`,
	} {
		if !strings.Contains(xml, want) {
			t.Errorf("missing %s in:\n%s", want, xml)
		}
	}
	if strings.Contains(xml, "1555") {
		t.Error("a rule for incoming calls must not stop calls out")
	}
	if h.outboundCallBlocks("b.test") != "" {
		t.Error("another tenant's rule applied")
	}

	h.DB.Create(&models.Destination{TenantID: tenant.ID, DestinationNumber: "+15551234567", Enabled: true,
		DestinationType: models.DestExtension, DestinationTarget: "1001"})
	xml = inbound(h, "15551234567")
	if strings.Contains(xml, "1900") || !strings.Contains(xml, "1555") {
		t.Errorf("only the incoming rule belongs here:\n%s", xml)
	}
	// The refused call's record must belong to the tenant.
	block := xml[strings.Index(xml, "call_block_"):strings.Index(xml, "inbound_+")]
	if !strings.Contains(block, `data="tenant_id=1"`) || !strings.Contains(block, "callsign_call_block=") {
		t.Errorf("the block doesn't say whose call it is:\n%s", block)
	}
}

// Speed dial lists answer their own codes, whatever the prefix and with
// more than one digit, without a feature code for them.
func TestSpeedDialDialplan(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	if err := h.DB.AutoMigrate(&models.SpeedDialGroup{}, &models.FeatureCode{}); err != nil {
		t.Fatal(err)
	}
	h.DB.Create(&models.SpeedDialGroup{TenantID: tenant.ID, Name: "Vendors", Prefix: "*7", Enabled: true,
		Entries: models.SpeedDialEntries{{Slot: 1, Destination: "1001"}, {Slot: 120, Destination: "4155550100"}}})
	xml := h.buildFeatureCodeDialplans(&XMLCurlRequest{Context: "a.test"})
	if !strings.Contains(xml, `expression="^\*7(1|120)$"`) || !strings.Contains(xml, `application="socket"`) {
		t.Errorf("the list doesn't answer:\n%s", xml)
	}
	if xml := h.buildFeatureCodeDialplans(&XMLCurlRequest{Context: "b.test"}); xml != "" {
		t.Errorf("another tenant's list answers:\n%s", xml)
	}
}

func TestBridgeDialplan(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	if err := h.DB.AutoMigrate(&models.Bridge{}); err != nil {
		t.Fatal(err)
	}
	for _, b := range []models.Bridge{
		{Name: "Door", Extension: "650", Address: "door@sip.example.com"},
		{Name: "Old", Extension: "651", Address: "pbx.example.com"}, // saved before addresses were checked
	} {
		b.TenantID, b.Enabled = &tenant.ID, true
		if err := h.DB.Create(&b).Error; err != nil {
			t.Fatal(err)
		}
	}
	xml := h.buildBridgeDialplans(&XMLCurlRequest{Context: "a.test"})
	if !strings.Contains(xml, `expression="^650$"`) || !strings.Contains(xml, `application="bridge" data="[leg_timeout=30]sofia/external/door@sip.example.com"`) {
		t.Errorf("the bridge doesn't answer:\n%s", xml)
	}
	if strings.Contains(xml, "651") {
		t.Errorf("a bad address is dialled:\n%s", xml)
	}
	if h.buildBridgeDialplans(&XMLCurlRequest{Context: "b.test"}) != "" {
		t.Error("another tenant's bridge answers")
	}
}

// Calls from outside, and calls already in the tenant's context, get the
// tenant's language; a phone that brought its own keeps it.
func TestTenantLanguageInDialplan(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	if err := h.DB.AutoMigrate(&models.SettingValue{}); err != nil {
		t.Fatal(err)
	}
	old := models.PromptsRoot
	models.PromptsRoot = t.TempDir()
	defer func() { models.PromptsRoot = old }()
	pack := filepath.Join(models.PromptsRoot, "fr/ca/june")
	for _, d := range []string{"digits", "ivr"} {
		if err := os.MkdirAll(filepath.Join(pack, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	h.DB.Create(&models.Destination{TenantID: tenant.ID, DestinationNumber: "+15551234567", Enabled: true,
		DestinationType: models.DestRingGroup, DestinationTarget: "1"})
	if xml := inbound(h, "15551234567") + h.languageStep("a.test"); strings.Contains(xml, "sound_prefix") {
		t.Error("no language set, but the dialplan sets one")
	}
	if err := models.SetSettingValue(h.DB, models.SettingScopeTenant, tenant.ID, models.SettingsCallHandling, models.SetCHLanguage,
		models.SettingSet{Value: json.RawMessage(`"fr/ca/june"`)}); err != nil {
		t.Fatal(err)
	}
	if xml := inbound(h, "15551234567"); !strings.Contains(xml, `<action application="set" data="sound_prefix=`+pack+`"/>`) ||
		!strings.Contains(xml, `<action application="set" data="sound_prefix_enforced=true"/>`) {
		t.Errorf("inbound:\n%s", xml)
	}
	if xml := h.languageStep("a.test"); !strings.Contains(xml, `<anti-action application="set" data="sound_prefix=`+pack+`"/>`) {
		t.Errorf("tenant context:\n%s", xml)
	}
	if h.languageStep("b.test") != "" {
		t.Error("another tenant got it too")
	}
}

// Names and prefixes people save were run as switch commands.
func TestSavedTextNeverRunsCommands(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	const evil = "x${uuid_kill abc}${sys${none}tem(id)}"
	h.DB.Model(&models.RingGroup{}).Where("extension = ?", "6000").Updates(map[string]interface{}{"name": evil, "caller_id_name_prefix": evil})
	h.DB.Create(&models.Destination{TenantID: tenant.ID, DestinationNumber: "+15551234567", Enabled: true,
		CallerIDNamePrefix: evil, AccountCode: evil, DestinationType: models.DestRingGroup, DestinationTarget: "1"})
	for name, xml := range map[string]string{
		"inbound":     inbound(h, "15551234567"),
		"ring groups": h.buildRingGroupDialplans(&XMLCurlRequest{Context: "a.test"}),
	} {
		if !strings.Contains(xml, "%{uuid_kill abc}") || strings.Contains(xml, "${uuid_kill") || strings.Contains(xml, "${sys") {
			t.Errorf("%s: a command is left in:\n%s", name, xml)
		}
		if name == "inbound" && !strings.Contains(xml, "${caller_id_name}") {
			t.Errorf("%s: our own variables must stay:\n%s", name, xml)
		}
	}
	// A system admin may still write one in a number's custom action.
	h.DB.Create(&models.Destination{TenantID: tenant.ID, DestinationNumber: "+15551234568", Enabled: true,
		DestinationType: models.DestCustom, DestinationAction: "log INFO ${hostname()}"})
	if xml := inbound(h, "15551234568"); !strings.Contains(xml, "${hostname()}") {
		t.Errorf("custom action changed:\n%s", xml)
	}
}

func TestNumberRingTone(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	for n, tone := range map[string]string{"+15551234567": "sales", "+15551234568": "", "+15551234569": "autoanswer"} {
		h.DB.Create(&models.Destination{TenantID: tenant.ID, DestinationNumber: n, Enabled: true, AlertInfo: tone,
			DestinationType: models.DestRingGroup, DestinationTarget: "1"})
	}
	if xml := inbound(h, "15551234567"); !strings.Contains(xml, `data="sip_h_Alert-Info=&lt;http://127.0.0.1&gt;;info=sales"`) ||
		!strings.Contains(xml, `data="number_alert_info=&lt;`) {
		t.Errorf("no ring tone in:\n%s", xml)
	}
	for _, n := range []string{"15551234568", "15551234569"} {
		if xml := inbound(h, n); strings.Contains(strings.ToLower(xml), "alert") {
			t.Errorf("%s: unexpected ring tone in:\n%s", n, xml)
		}
	}
}

func TestCallerRules(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	h.DB.Create(&models.Destination{TenantID: tenant.ID, DestinationNumber: "+15551234567", Enabled: true, AlertInfo: "main",
		DestinationType: models.DestRingGroup, DestinationTarget: "1", CallerRules: []models.CallerRule{
			{Name: "Big ${system x}", Callers: []string{"+15125550188", "+1303*"}, DestinationType: models.DestExtension, DestinationTarget: "1001", AlertInfo: "vip", QueueWants: models.QueueWants{QueuePriority: models.PriorityUrgent}},
			{Name: "Hidden", Callers: []string{models.CallerHidden}, DestinationType: models.DestHangup},
			{Name: "Empty", DestinationType: models.DestHangup}, // never "everyone"
		}})
	h.DB.Create(&models.CallBlock{TenantID: tenant.ID, Number: "+15125550188", MatchType: "exact", Action: "busy", Enabled: true})
	xml := inbound(h, "15551234567")
	at := func(s string) int {
		i := strings.Index(xml, s)
		if i < 0 {
			t.Fatalf("missing %s in:\n%s", s, xml)
		}
		return i
	}
	// Blocks, then the rules in order, then everyone else.
	if !(at("call_block_1") < at("caller_rule_1_") && at("caller_rule_1_") < at("caller_rule_2_") && at("caller_rule_2_") < at(`name="inbound_`)) {
		t.Error("wrong order")
	}
	first := xml[at("caller_rule_1_"):at("caller_rule_2_")]
	for _, want := range []string{`field="caller_id_number"`, "15125550188$", `data="1001 XML a.test"`, "info=vip", "callsign_queue_priority=urgent", `data="tenant_id=1"`, models.CallerRuleVar} {
		if !strings.Contains(first, want) {
			t.Errorf("rule 1 lacks %s:\n%s", want, first)
		}
	}
	if strings.Contains(first, "info=main") || strings.Contains(xml, "${system") || strings.Contains(xml, "Empty") {
		t.Errorf("in:\n%s", xml)
	}
	if last := xml[at(`name="inbound_`):]; strings.Contains(last, "caller_id_number\"") || !strings.Contains(last, "6000 XML a.test") || !strings.Contains(last, "info=main") {
		t.Errorf("everyone else:\n%s", last)
	}
}

// A trunk that sends the caller's number in From must not on a *67 call.
func TestHiddenNumberStaysOutOfFrom(t *testing.T) {
	h, _ := newDialplanTestHandler(t)
	h.DB.AutoMigrate(&models.DefaultOutboundRoute{}, &models.Gateway{}, &models.Tenant{}, &models.RoutingGrant{})
	from := models.Gateway{GatewayName: "infrom", Enabled: true, CallerIDInFrom: true}
	plain := models.Gateway{GatewayName: "plain", Enabled: true}
	h.DB.Create(&from)
	h.DB.Create(&plain)
	h.DB.Create(&models.DefaultOutboundRoute{Name: "us", GatewayID: from.ID, Gateway2ID: &plain.ID, DigitMin: 10, DigitMax: 11, Enabled: true})
	xml := h.buildOutboundRoute(&XMLCurlRequest{Context: "a.test", DestinationNumber: "5550100123"})
	_, bridge, _ := strings.Cut(xml, `application="bridge" data="`)
	first, second, ok := strings.Cut(strings.SplitN(bridge, `"/>`, 2)[0], "|")
	const hide = "sip_invite_from_uri=${callsign_hidden_from}]sofia/gateway/infrom/"
	if !ok || !strings.HasPrefix(first, "[limit_") || strings.Count(first, "[") != 1 || !strings.Contains(first, hide) {
		t.Errorf("first trunk: %s", first)
	}
	if strings.Contains(second, "sip_invite_from_uri") || !strings.Contains(second, "sofia/gateway/plain/") {
		t.Errorf("second trunk: %s", second)
	}
}
