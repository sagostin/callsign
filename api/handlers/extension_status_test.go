package handlers

import (
	"encoding/json"
	"testing"
	"time"

	"callsign/models"
)

func TestExtensionStatusEndpoints(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.Extension{}, &models.Device{}, &models.DeviceLine{},
		&models.ClientRegistration{}, &models.CallRecord{})
	h := &Handler{DB: db}
	must := func(v interface{}) {
		t.Helper()
		if err := db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	must(&models.Tenant{ID: 1, Name: "One", Domain: "one.test"})
	must(&models.Tenant{ID: 2, Name: "Two", Domain: "two.test"})
	var exts []models.Extension
	for i, n := range []string{"1001", "1002", "1003", "1004"} {
		exts = append(exts, models.Extension{ID: uint(i + 1), TenantID: 1, Extension: n})
	}
	exts = append(exts, models.Extension{ID: 9, TenantID: 2, Extension: "1001"})
	must(&exts)
	one, two := uint(1), uint(2)
	must(&models.Device{ID: 1, TenantID: 1, MAC: "805ec0a1b2c3", Name: "Front desk", Enabled: true})
	must(&models.Device{ID: 2, TenantID: 1, MAC: "805ec0a1b2c4", Name: "Back office", Enabled: true})
	must(&models.DeviceLine{DeviceID: 1, LineNumber: 1, ExtensionID: &one, LineType: "line", Enabled: true})
	must(&models.DeviceLine{DeviceID: 1, LineNumber: 2, ExtensionID: &two, LineType: "line", Enabled: true})
	must(&models.DeviceLine{DeviceID: 2, LineNumber: 1, ExtensionID: &two, LineType: "line", Enabled: true})
	// A key that only watches 1003 isn't a phone of 1003's.
	three := uint(3)
	must(&models.DeviceLine{DeviceID: 2, LineNumber: 2, ExtensionID: &three, LineType: "blf", Enabled: true})
	must(&models.ClientRegistration{TenantID: 1, ExtensionID: &three, EndpointType: models.EndpointTypeWebClient, RegistrationUser: "web_3", Enabled: true})
	must(&models.ClientRegistration{TenantID: 1, ExtensionID: &one, EndpointType: models.EndpointTypeMobileApp, RegistrationUser: "app_1", Enabled: true})

	// The front desk phone is signed in on both its lines, 1004 has a phone
	// set up by hand, and 1003 the web softphone.
	regs := map[string][]liveRegistration{
		"1001":  {{CallID: "a", Agent: "Phone 80:5e:c0:a1:b2:c3"}},
		"1002":  {{CallID: "b", Agent: "Phone 80:5e:c0:a1:b2:c3"}},
		"1004":  {{CallID: "c", Agent: "Other"}},
		"web_3": {{CallID: "d"}},
	}
	panel := make([]panelExtension, 4)
	out := map[uint]*extensionStatus{}
	for i := range panel {
		panel[i] = panelExtension{ID: exts[i].ID, Extension: exts[i].Extension}
		out[exts[i].ID] = &extensionStatus{}
	}
	if err := h.addPhones(1, panel, out, regs); err != nil {
		t.Fatal(err)
	}
	if err := h.addApps(1, out, regs); err != nil {
		t.Fatal(err)
	}
	show := func(es []extensionEndpoint) (s string) {
		for _, e := range es {
			s += e.Name
			if e.Online {
				s += "+"
			}
			s += ";"
		}
		return s
	}
	for id, want := range map[uint][2]string{
		1: {"Front desk+;", ""},             // its mobile app isn't signed in
		2: {"Back office;Front desk+;", ""}, // one of its two phones is off
		3: {"", "Softphone+;"},
		4: {"Phone+;", ""},
	} {
		if p, a := show(out[id].Phones), show(out[id].Apps); p != want[0] || a != want[1] {
			t.Errorf("extension %d: phones %q, apps %q; want %q", id, p, a, want)
		}
	}

	// The newest call either way counts; another tenant's and old ones don't.
	now := time.Now().UTC().Truncate(time.Second)
	for i, r := range []models.CallRecord{
		{TenantID: 1, CallerIDNumber: "1001", DestinationNumber: "1002", StartTime: now.Add(-2 * time.Hour)},
		{TenantID: 1, CallerIDNumber: "+15125550100", DestinationNumber: "1001", StartTime: now.Add(-time.Hour)},
		{TenantID: 2, CallerIDNumber: "1002", DestinationNumber: "1003", StartTime: now},
		{TenantID: 1, CallerIDNumber: "1004", DestinationNumber: "9", StartTime: now.Add(-lastCallWindow - time.Hour)},
	} {
		r.ID = uint(i + 1)
		must(&r)
	}
	if err := h.addLastCalls(1, panel, out); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[uint]time.Duration{1: time.Hour, 2: 2 * time.Hour, 3: 0, 4: 0} {
		got := out[id].LastCall
		if (got == nil) != (want == 0) || (got != nil && !got.Equal(now.Add(-want))) {
			t.Errorf("extension %d: last call %v, want %v ago", id, got, want)
		}
	}
}

// With FreeSWITCH out of reach nothing is known, so nobody is "offline".
func TestExtensionStatusNotLive(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.Extension{}, &models.Device{}, &models.DeviceLine{},
		&models.ClientRegistration{}, &models.CallRecord{})
	h := &Handler{DB: db}
	db.Create(&models.Tenant{ID: 1, Name: "One", Domain: "one.test"})
	db.Create(&models.Extension{ID: 1, TenantID: 1, Extension: "1001"})
	db.Create(&models.Extension{ID: 2, TenantID: 2, Extension: "1001"})
	app := tenantApp(1)
	app.Get("/extensions/status", h.ListExtensionStatus)
	st, raw := doJSON(t, app, "GET", "/extensions/status?last_call=1", "")
	var got struct {
		Data map[string]extensionStatus
		Live bool
	}
	if err := json.Unmarshal(raw, &got); st != 200 || err != nil {
		t.Fatalf("%d %s", st, raw)
	}
	if got.Live || len(got.Data) != 1 || got.Data["1"].Presence != panelUnknown {
		t.Fatalf("%s", raw)
	}
}
