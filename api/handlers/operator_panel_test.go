package handlers

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"callsign/models"
)

func leg(id, call, name, dir, state, presence, context string) string {
	return fmt.Sprintf(`{"uuid":%q,"call_uuid":%q,"name":%q,"direction":%q,"callstate":%q,"presence_id":%q,"context":%q,
		"created_epoch":"1000","cid_name":"N %s","cid_num":"num-%s","dest":"now","initial_dest":"dialled"}`,
		id, call, name, dir, state, presence, context, id, id)
}

func TestOperatorPanelStates(t *testing.T) {
	const dom = "one.test"
	exts := []models.Extension{}
	for i, n := range []string{"1001", "1002", "1003", "1004", "1005", "1006", "1007", "1008", "1009"} {
		exts = append(exts, models.Extension{ID: uint(i + 1), Extension: n, DoNotDisturb: n == "1005" || n == "1006"})
	}
	regs := map[string][]liveRegistration{"1001": {{}}, "1002": {{}}, "1003": {{}}, "1005": {{}}, "d_aa": {{}}, "web_9": {{}}}
	users := map[string][]uint{"d_aa": {7, 8}, "web_9": {9}}
	legs, ok := parsePanelLegs(`{"row_count":9,"rows":[` + strings.Join([]string{
		// 1001 rings 1002.
		leg("a", "a", "sofia/internal/1001@x", "inbound", "RINGING", "1001@"+dom, dom),
		leg("b", "a", "sofia/internal/1002@x", "outbound", "RINGING", "1002@"+dom, dom),
		// A trunk call to 1003, who put it on hold; it's also being rung.
		leg("c", "c", "sofia/external/+1555@x", "inbound", "ACTIVE", "", "public"),
		leg("d", "c", "sofia/internal/1003@x", "outbound", "HELD", "1003@"+dom, dom),
		leg("e", "a", "sofia/internal/1003@x", "outbound", "RINGING", "1003@"+dom, dom),
		// A desk phone with its own sign-in calls out.
		leg("f", "f", "sofia/internal/d_aa@x", "inbound", "ACTIVE", "d_aa@"+dom, dom),
		leg("g", "f", "sofia/external/+1666@x", "outbound", "ACTIVE", "", "public"),
		// Another company's, with the same number.
		leg("h", "h", "sofia/internal/1001@y", "inbound", "ACTIVE", "1001@two.test", "two.test"),
		leg("i", "h", "sofia/external/+1777@y", "outbound", "ACTIVE", "", "public"),
	}, ",") + `]}`)
	if !ok {
		t.Fatal("legs not read")
	}

	got, calls := operatorPanel(exts, users, regs, legs, dom, time.Unix(1065, 0), true)
	want := map[string]string{"1001": "busy a", "1002": "ringing a", "1003": "onhold c", "1004": "offline", "1005": "dnd",
		"1006": "offline", "1007": "busy f", "1008": "available", "1009": "available"}
	for _, e := range got {
		s := string(e.Presence)
		if e.Call != nil {
			s += " " + e.Call.UUID
		}
		if s != want[e.Extension] {
			t.Errorf("%s: %q, want %q", e.Extension, s, want[e.Extension])
		}
	}
	var list []string
	for _, c := range calls {
		list = append(list, fmt.Sprintf("%s %s %s %s>%s %ds", c.UUID, c.Direction, c.State, c.CallerNumber, c.Destination, c.Seconds))
	}
	if s, w := strings.Join(list, "\n"), "a internal ringing num-a>dialled 65s\nc inbound onhold num-c>dialled 65s\nf outbound active num-f>dialled 65s"; s != w {
		t.Errorf("calls:\n%s\nwant:\n%s", s, w)
	}

	// Without an answer from the switch, nobody is called offline.
	got, calls = operatorPanel(exts, users, nil, nil, dom, time.Now(), false)
	if got[0].Presence != panelUnknown || len(calls) != 0 {
		t.Errorf("not connected: %+v %v", got[0], calls)
	}
}

// A phone or app counts for the extension it rings for, unless it's off.
func TestOperatorPanelPhones(t *testing.T) {
	db := newTestDB(t, &models.TenantProfile{}, &models.Tenant{}, &models.Extension{}, &models.Device{}, &models.DeviceLine{}, &models.ClientRegistration{}, &models.ModuleState{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "one.test"})
	no := false
	exts := []models.Extension{{ID: 1, TenantID: 1, Extension: "1001"}, {ID: 2, TenantID: 1, Extension: "1002", SoftphoneEnabled: &no}}
	db.Create(&exts)
	one, two := uint(1), uint(2)
	db.Create(&models.Device{ID: 1, TenantID: 1, MAC: "aa", RegistrationUser: "d_aa", Enabled: true})
	db.Create(&models.DeviceLine{DeviceID: 1, LineNumber: 2, ExtensionID: &one, LineType: "line", Enabled: true})
	db.Create(&models.DeviceLine{DeviceID: 1, LineNumber: 1, ExtensionID: &two, LineType: "line", Enabled: true, UserID: "shared"})
	db.Create(&models.DeviceLine{DeviceID: 1, LineNumber: 3, ExtensionID: &one, LineType: "blf", Enabled: true, UserID: "watch"})
	db.Create(&models.ClientRegistration{TenantID: 1, ExtensionID: &one, EndpointType: models.EndpointTypeWebClient, RegistrationUser: "web_1", Enabled: true})
	db.Create(&models.ClientRegistration{TenantID: 1, ExtensionID: &two, EndpointType: models.EndpointTypeWebClient, RegistrationUser: "web_2", Enabled: true})

	h := &Handler{DB: db}
	got, err := h.registrationUsers(1, exts)
	if s := fmt.Sprint(got); err != nil || s != "map[d_aa:[2 1] shared:[2] web_1:[1]]" {
		t.Errorf("%s %v", s, err)
	}

	app := tenantApp(1)
	app.Get("/operator-panel", h.GetOperatorPanelData)
	st, raw := doJSON(t, app, "GET", "/operator-panel", "")
	var out struct {
		Live        bool
		Extensions  []panelExtension
		ActiveCalls []panelCall `json:"active_calls"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || st != 200 || out.Live || len(out.Extensions) != 2 || out.ActiveCalls == nil {
		t.Errorf("%d %s", st, raw)
	}
}
