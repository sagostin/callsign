package handlers

import (
	"fmt"
	"net/http/httptest"
	"testing"

	"callsign/models"
)

func TestDeviceEditKeepsProfile(t *testing.T) {
	f := newDevSecFixture(t)
	body := fmt.Sprintf(`{"name":"Desk","profile_id":%d}`, f.a.profile.ID)
	if code, out := f.as(t, f.a, "PUT", fmt.Sprintf("/t/devices/%d", f.a.device.ID), body); code != 200 {
		t.Fatalf("update: %d %s", code, out)
	}
	var d models.Device
	f.db.First(&d, f.a.device.ID)
	if d.ProfileID == nil || *d.ProfileID != f.a.profile.ID {
		t.Fatalf("profile not saved: %v", d.ProfileID)
	}
}

func TestProvisioningRecordsThePhonesAddress(t *testing.T) {
	f := newDevSecFixture(t)
	req := httptest.NewRequest("GET", fmt.Sprintf("/provision/%s/%s/%s.cfg", f.a.tenant.UUID, f.a.secret, f.a.device.MAC), nil)
	req.Header.Set("User-Agent", "Yealink SIP-T54W 96.86.0.100 00:15:65:00:00:01")
	if code, out := f.send(t, req); code != 200 {
		t.Fatalf("fetch: %d %s", code, out)
	}
	var d models.Device
	f.db.First(&d, f.a.device.ID)
	if d.RegistrationIP == "" || d.UserAgent != "Yealink SIP-T54W 96.86.0.100 00:15:65:00:00:01" || d.LastProvision.IsZero() {
		t.Fatalf("not recorded: ip %q agent %q", d.RegistrationIP, d.UserAgent)
	}
}
