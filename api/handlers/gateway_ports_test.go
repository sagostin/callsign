package handlers

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"callsign/config"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

func gatewayApp(t *testing.T) (*fiber.App, *Handler, map[string]uint) {
	t.Helper()
	db := newTestDB(t, &models.Tenant{}, &models.Extension{}, &models.ExtensionProfile{}, &models.Device{}, &models.DeviceLine{}, &models.DeviceProfile{},
		&models.DeviceTemplate{}, &models.User{}, &models.Location{}, &models.Firmware{}, &models.ClientRegistration{})
	h := &Handler{DB: db, Config: &config.Config{PublicURL: "https://pbx.test"}}
	app := tenantApp(1)
	app.Post("/devices", h.CreateDevice)
	app.Post("/devices/preview", h.PreviewDevice)
	app.Get("/devices/:id", h.GetDevice)
	app.Put("/devices/:id", h.UpdateDevice)
	app.Put("/devices/:id/lines", h.UpdateDeviceLines)
	app.Post("/device-profiles", h.CreateDeviceProfile)
	app.Post("/extensions/:ext/device-lines", h.AddExtensionToDevice)
	app.Put("/extensions/:ext/device-lines/:lineId", h.UpdateExtensionLine)
	app.Delete("/extensions/:ext/device-lines/:lineId", h.RemoveExtensionFromDevice)
	app.Put("/extensions/:ext/device-configs", h.UpdateExtensionDeviceConfigs)
	must := func(v interface{}) {
		t.Helper()
		if err := db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	must(&models.Tenant{Name: "Hotel", Domain: "hotel.test", Enabled: true, ProvisioningSecret: "the-secret"})
	ids := map[string]uint{}
	for _, n := range []string{"101", "102", "103", "104"} {
		e := models.Extension{TenantID: 1, Extension: n, Password: "sip-" + n, Enabled: true}
		must(&e)
		ids[n] = e.ID
	}
	other := models.Extension{TenantID: 2, Extension: "900", Password: "sip-900", Enabled: true}
	must(&other)
	ids["other"] = other.ID
	must(&models.DeviceTemplate{Name: "Blank", Manufacturer: "Grandstream", Model: "Gateway", ConfigType: "cfg", Enabled: true,
		ConfigTemplate: "url = {{$.ProvisionURL}}\n"})
	return app, h, ids
}

func portsOf(h *Handler, device uint) string {
	var lines []models.DeviceLine
	h.DB.Preload("Extension").Where("device_id = ?", device).Order("line_number").Find(&lines)
	var out []string
	for _, l := range lines {
		out = append(out, fmt.Sprintf("%d:%s", l.LineNumber, l.Extension.Extension))
	}
	return strings.Join(out, " ")
}

func TestGatewayPortsStayPut(t *testing.T) {
	app, h, ids := gatewayApp(t)
	want := func(method, path, body string, code int, text string) {
		t.Helper()
		got, out := doJSON(t, app, method, path, body)
		if got != code || !strings.Contains(string(out), text) {
			t.Fatalf("%s %s: %d %s, want %d %q", method, path, got, out, code, text)
		}
	}
	line := func(port int, ext string) string {
		return fmt.Sprintf(`{"line_number":%d,"extension_id":%d,"line_type":"line"}`, port, ids[ext])
	}
	dev := `{"mac":"00:0b:82:aa:bb:cc","manufacturer":"Grandstream","model":"Gateway","hot_desking":true,"ports":4,"lines":[%s]}`
	want("POST", "/devices", fmt.Sprintf(dev, line(5, "101")), 400, "Port 5 doesn't exist")
	want("POST", "/devices", fmt.Sprintf(dev, line(2, "101")+","+line(2, "102")), 400, "Port 2 is there twice")
	want("POST", "/devices", fmt.Sprintf(dev, line(2, "other")), 400, "doesn't exist")
	want("POST", "/devices", fmt.Sprintf(dev, `{"line_number":1,"line_type":"blf","blf_extension":"102"}`), 400, "no keys")
	want("POST", "/devices", fmt.Sprintf(dev, line(1, "101")+","+line(3, "102")+","+line(4, "103")), 200, "")
	var d models.Device
	h.DB.First(&d)
	if d.Ports != 4 || d.HotDesking {
		t.Fatalf("ports %d, hot desking %v", d.Ports, d.HotDesking)
	}

	// Taking 102 off port 3 moves nobody, and the next one gets the first
	// free port, or the one asked for.
	lineOf := func(ext string) uint {
		var l models.DeviceLine
		h.DB.Where("extension_id = ?", ids[ext]).First(&l)
		return l.ID
	}
	want("DELETE", fmt.Sprintf("/extensions/%d/device-lines/%d", ids["102"], lineOf("102")), "", 200, "")
	if got := portsOf(h, d.ID); got != "1:101 4:103" {
		t.Fatal(got)
	}
	add := func(ext string, port int) string { return fmt.Sprintf(`{"device_id":%d,"port":%d}`, d.ID, port) }
	path := fmt.Sprintf("/extensions/%d/device-lines", ids["104"])
	want("POST", path, add("104", 4), 409, "Port 4 is in use")
	want("POST", path, add("104", 9), 409, "doesn't exist")
	want("POST", path, add("104", 0), 201, "")
	want("POST", fmt.Sprintf("/extensions/%d/device-lines", ids["102"]), add("102", 3), 201, "")
	if got := portsOf(h, d.ID); got != "1:101 2:104 3:102 4:103" {
		t.Fatal(got)
	}
	var full models.Extension
	full = models.Extension{TenantID: 1, Extension: "105", Password: "x", Enabled: true}
	h.DB.Create(&full)
	want("POST", fmt.Sprintf("/extensions/%d/device-lines", full.ID), add("105", 0), 409, "Every port")

	// Moving, and a port's own settings.
	want("DELETE", fmt.Sprintf("/extensions/%d/device-lines/%d", ids["101"], lineOf("101")), "", 200, "")
	one := fmt.Sprintf("/extensions/%d/device-lines/%d", ids["103"], lineOf("103"))
	want("PUT", one, `{"port":2}`, 409, "in use")
	want("PUT", one, `{"config_additions":"nonsense"}`, 400, "isn't a setting")
	want("PUT", one, `{"port":1,"config_additions":"gain_{{.Port}} = 2"}`, 200, "")
	want("PUT", fmt.Sprintf("/extensions/%d/device-lines/%d", ids["102"], lineOf("103")), `{"port":4}`, 404, "")
	if got := portsOf(h, d.ID); got != "1:103 2:104 3:102" {
		t.Fatal(got)
	}

	// Fewer ports than are in use.
	want("PUT", fmt.Sprintf("/devices/%d", d.ID), `{"ports":2}`, 400, "Port 3 is in use")
	want("PUT", fmt.Sprintf("/devices/%d", d.ID), `{"name":"Floor 1"}`, 200, "")
	want("PUT", fmt.Sprintf("/devices/%d", d.ID), `{"ports":3,"hot_desking":true}`, 200, "")
	h.DB.First(&d, d.ID)
	if d.Ports != 3 || d.HotDesking || d.Name != "Floor 1" {
		t.Fatalf("%+v", d)
	}
}

func TestPreviewHidesPasswords(t *testing.T) {
	app, _, ids := gatewayApp(t)
	if code, out := doJSON(t, app, "POST", "/device-profiles", `{"name":"Bad","port_additions":"x = {{.Rom}}"}`); code != 400 {
		t.Fatalf("%d %s", code, out)
	}
	if code, out := doJSON(t, app, "POST", "/device-profiles", `{"name":"Rooms","port_additions":"p{{.Port}}.user = {{.UserID}}\np{{.Port}}.pass = {{.Password}}"}`); code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	configs := fmt.Sprintf("/extensions/%d/device-configs", ids["101"])
	if code, out := doJSON(t, app, "PUT", configs, `[{"manufacturer":"Grandstream","additions":"p{{.Port}}.gain = 3"},{"manufacturer":"grandstream","additions":"a = 1"}]`); code != 400 {
		t.Fatalf("twice: %d %s", code, out)
	}
	if code, out := doJSON(t, app, "PUT", configs, `[{"manufacturer":"Grandstream","additions":"p{{.Port}}.gain = 3"},{"manufacturer":"Yealink","additions":"other = 1"}]`); code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	code, out := doJSON(t, app, "POST", "/devices/preview", fmt.Sprintf(`{"mac":"000b82aabbcc","manufacturer":"Grandstream","model":"Gateway","profile_id":1,"ports":2,
		"lines":[{"line_number":2,"extension_id":%d}]}`, ids["101"]))
	if code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	var res struct {
		Data struct{ Config string }
	}
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatal(err)
	}
	file := res.Data.Config
	for _, want := range []string{"p1.user = \n", "p2.user = 101\n", "p2.gain = 3\n", "p2.pass = •"} {
		if !strings.Contains(file, want) {
			t.Errorf("no %q in\n%s", want, file)
		}
	}
	for _, not := range []string{"sip-101", "the-secret", "other"} {
		if strings.Contains(string(out), not) {
			t.Errorf("shows %q", not)
		}
	}
	// Another tenant's extension isn't shown.
	if code, _ := doJSON(t, app, "POST", "/devices/preview", fmt.Sprintf(`{"manufacturer":"Grandstream","model":"Gateway","lines":[{"extension_id":%d}]}`, ids["other"])); code != 400 {
		t.Errorf("another tenant's: %d", code)
	}
}

// A gateway's ports sign in one by one from its one address.
func TestGatewayPortRegistrations(t *testing.T) {
	d := &models.Device{MAC: "000b82aabbcc", RegistrationIP: "10.0.0.5", Ports: 48}
	live := map[string][]liveRegistration{
		"101": {{User: "101@a", CallID: "a", NetworkIP: "10.0.0.5"}, {User: "101@a", CallID: "app", NetworkIP: "192.0.2.1"}},
		"102": {{User: "102@a", CallID: "b", NetworkIP: "10.0.0.5"}},
		"103": {{User: "103@a", CallID: "c", NetworkIP: "10.0.0.5"}, {User: "103@a", CallID: "d", NetworkIP: "10.0.0.5"}},
	}
	exact, shared := phoneRegistrations(d, []string{"101", "102", "103"}, live)
	if ids(exact) != "a,b" || ids(shared) != "app,c,d" {
		t.Fatalf("exact %s, shared %s", ids(exact), ids(shared))
	}
}
