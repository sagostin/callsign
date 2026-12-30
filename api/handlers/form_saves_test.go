package handlers

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Saving a device or profile changes what the request names, and only that.
func TestDeviceSavesOnlyWhatIsNamed(t *testing.T) {
	f := newDevSecFixture(t)
	id := strconv.Itoa(int(f.a.device.ID))
	if err := f.db.Model(&f.a.device).Updates(map[string]interface{}{
		"location_id": f.a.location.ID, "device_type": "generic_sip", "SIPServer": "sip.example.test", "SIPPort": 5070, "hot_desking": true,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if st, raw := f.as(t, f.a, "PUT", "/t/devices/"+id, `{"name":"Front desk","sip_transport":"tcp","hot_desking":false}`); st != 200 {
		t.Fatalf("%d %s", st, raw)
	}
	var d models.Device
	f.db.First(&d, f.a.device.ID)
	if d.Name != "Front desk" || d.SIPTransport != "tcp" || d.HotDesking {
		t.Errorf("not saved: %+v", d)
	}
	if d.LocationID == nil || d.DeviceType != "generic_sip" || d.SIPServer != "sip.example.test" || d.SIPPort != 5070 || d.TemplateID == nil {
		t.Errorf("reset: %+v", d)
	}
}

func TestDeviceProfileSavesWhatIsTurnedOff(t *testing.T) {
	f := newDevSecFixture(t)
	st, raw := f.as(t, f.a, "POST", "/t/device-profiles", `{"name":"Lobby","timezone":"","call_waiting_enabled":false,"blf_enabled":false}`)
	if st != 200 {
		t.Fatalf("%d %s", st, raw)
	}
	var p models.DeviceProfile
	f.db.Where("name = ?", "Lobby").First(&p)
	if p.CallWaitingEnabled || p.BLFEnabled || p.Timezone != "" {
		t.Errorf("turned off or empty, saved as the default: %+v", p)
	}
	if !p.EchoCancellation || !p.Enabled || !p.DirectoryEnabled {
		t.Errorf("left out, should have the default: %+v", p)
	}
	f.db.Model(&p).Updates(map[string]interface{}{"ntp_server": "ntp.example.test", "config_overrides": `{"a":"b"}`, "is_default": true})
	path := "/t/device-profiles/" + strconv.Itoa(int(p.ID))
	if st, raw := f.as(t, f.a, "PUT", path, `{"name":"Lobby 2","echo_cancellation":false}`); st != 200 {
		t.Fatalf("%d %s", st, raw)
	}
	var got models.DeviceProfile
	f.db.First(&got, p.ID)
	if got.Name != "Lobby 2" || got.EchoCancellation {
		t.Errorf("not saved: %+v", got)
	}
	if got.NTPServer == "" || got.ConfigOverrides == "" || !got.IsDefault || !got.Enabled {
		t.Errorf("reset: %+v", got)
	}
	if st, _ := f.as(t, f.a, "PUT", path, `{"name":" "}`); st != 400 {
		t.Errorf("saved a profile with no name: %d", st)
	}
}

func TestFaxBoxSaves(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.TenantProfile{}, &models.Tenant{}, &models.Extension{}, &models.FaxBox{}, &models.FaxEndpoint{}, &models.FaxJob{}); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"a.test", "b.test"} {
		mustCreate(t, db, &models.Tenant{Name: d, Domain: d})
	}
	fh := NewFaxHandler(&Handler{DB: db})
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		c.Locals("role", models.RoleTenantAdmin)
		c.Locals("claims", &middleware.Claims{UserID: 1, Role: models.RoleTenantAdmin})
		c.Locals("tenant_id", uint(1))
		return c.Next()
	})
	app.Post("/boxes", fh.CreateFaxBox)
	app.Put("/boxes/:boxId", fh.UpdateFaxBox)

	// Another tenant's delivery address named in a new box stays theirs.
	other := models.FaxBox{TenantID: 2, Name: "Theirs"}
	mustCreate(t, db, &other)
	two := uint(2)
	ep := models.FaxEndpoint{TenantID: &two, FaxBoxID: &other.ID, EndpointType: "email", Endpoint: "them@x.test"}
	mustCreate(t, db, &ep)

	st, raw := doJSON(t, app, "POST", "/boxes", `{"id":77,"name":" Sales ","did":"+15550100","extension":"50","caller_id_name":"Sales","header":"Top",
		"notify_emails":["a@x.test","b@x.test"],"email_on_receive":false,"endpoints":[{"id":`+itoa(ep.ID)+`,"endpoint":"me@x.test"}]}`)
	if st != 201 {
		t.Fatalf("%d %s", st, raw)
	}
	var box models.FaxBox
	json.Unmarshal(raw, &box)
	load := func() models.FaxBox {
		var b models.FaxBox
		db.First(&b, box.ID)
		return b
	}
	if b := load(); b.ID == 77 || b.Name != "Sales" || b.EmailOnReceive || !b.Enabled || strings.Join(b.NotifyEmails, ",") != "a@x.test,b@x.test" {
		t.Errorf("created %+v", b)
	}
	var after models.FaxEndpoint
	db.First(&after, ep.ID)
	if after.FaxBoxID == nil || *after.FaxBoxID != other.ID || after.Endpoint != "them@x.test" {
		t.Errorf("another tenant's endpoint changed: %+v", after)
	}

	// Emptying a field empties it; leaving it out keeps it.
	if st, raw := doJSON(t, app, "PUT", "/boxes/"+itoa(box.ID), `{"extension":"","caller_id_name":"","notify_emails":[]}`); st != 200 {
		t.Fatalf("%d %s", st, raw)
	}
	if b := load(); b.Extension != "" || b.CallerIDName != "" || len(b.NotifyEmails) != 0 || b.Header != "Top" || b.Name != "Sales" || b.DID != "+15550100" {
		t.Errorf("updated %+v", b)
	}
	if st, _ := doJSON(t, app, "PUT", "/boxes/"+itoa(box.ID), `{"name":""}`); st != 400 {
		t.Errorf("saved a box with no name: %d", st)
	}
	if st, _ := doJSON(t, app, "PUT", "/boxes/"+itoa(box.ID), `{"inbound_mode":"ring_extension"}`); st != 400 {
		t.Errorf("ring an extension with none set: %d", st)
	}
}
