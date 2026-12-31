package handlers

import (
	"fmt"
	"strings"
	"testing"

	"callsign/models"
)

// Keys saved on a profile are in the settings file of its phones, after the
// phone's own, and a save that doesn't name them leaves them.
func TestDeviceProfileKeys(t *testing.T) {
	f := newDevSecFixture(t)
	path := fmt.Sprintf("/t/device-profiles/%d", f.a.profile.ID)
	keys := `[{"line_type":"blf","blf_extension":"103","label":"Sam"},{"line_type":"speed_dial","speed_dial":"5551234"},{"line_type":"blf","blf_extension":"dnd+"}]`
	if code, body := f.as(t, f.a, "PUT", path, `{"keys":`+keys+`}`); code != 200 {
		t.Fatalf("save: %d %s", code, body)
	}
	if code, body := f.as(t, f.a, "PUT", path, `{"name":"Renamed"}`); code != 200 {
		t.Fatalf("rename: %d %s", code, body)
	}
	var p models.DeviceProfile
	if err := f.db.First(&p, f.a.profile.ID).Error; err != nil || p.Name != "Renamed" || len(p.Keys) != 3 || p.Keys[0].Label != "Sam" {
		t.Fatalf("stored %+v, %v", p.Keys, err)
	}

	f.db.Model(&f.a.device).Update("profile_id", p.ID)
	code, out := f.fetch(t, fmt.Sprintf("/provision/%s/%s/%s.cfg", f.a.tenant.UUID, f.a.secret, f.a.device.MAC))
	if code != 200 {
		t.Fatalf("provision: %d", code)
	}
	for _, w := range []string{"linekey.2.value = 103", "linekey.2.type = 16", "linekey.3.value = 5551234", "linekey.3.type = 13", "linekey.4.value = dnd+101"} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %s", w)
		}
	}

	if code, body := f.as(t, f.a, "PUT", path, `{"keys":[{"line_type":"line"}]}`); code != 400 || !strings.Contains(body, "Key 1") {
		t.Errorf("a line as a shared key: %d %s", code, body)
	}
	if code, body := f.as(t, f.a, "PUT", path, `{"keys":[]}`); code != 200 {
		t.Errorf("clear: %d %s", code, body)
	}
	p = models.DeviceProfile{}
	if f.db.First(&p, f.a.profile.ID); len(p.Keys) != 0 {
		t.Errorf("not cleared: %+v", p.Keys)
	}
	if code, body := f.as(t, f.a, "POST", "/t/device-profiles", `{"name":"New","keys":`+keys+`}`); code != 200 || !strings.Contains(body, `"label":"Sam"`) {
		t.Errorf("create: %d %s", code, body)
	}
}
