package freeswitch

import (
	"encoding/xml"
	"strings"
	"testing"

	"callsign/models"
)

// Rooms with the same profile name shared one room's settings and PINs, also
// between tenants.
func TestEachRoomHasItsOwnProfile(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	if err := h.DB.AutoMigrate(&models.SettingValue{}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []models.Conference{
		{Name: "A", Extension: "3000", PIN: "1111", ModeratorPIN: "9999", WaitForModerator: true, JoinTones: true},
		{Name: "B", Extension: "3001", WaitForModerator: true, MusicOnHold: "silence_stream://-1"},
	} {
		c.TenantID = tenant.ID
		if err := h.DB.Create(&c).Error; err != nil {
			t.Fatal(err)
		}
	}
	out := h.buildConferenceConfig()
	if err := xml.Unmarshal([]byte(out), new(struct{ XMLName xml.Name })); err != nil {
		t.Fatal(err)
	}
	_, rest, _ := strings.Cut(out, `<profile name="room-1">`)
	a, b, ok := strings.Cut(rest, `<profile name="room-2">`)
	if !ok || !strings.Contains(out, `<profile name="default">`) {
		t.Fatalf("profiles missing in:\n%s", out)
	}
	if !strings.Contains(a, "wait-mod") || !strings.Contains(a, "enter-sound") {
		t.Errorf("room A's settings are missing:\n%s", a)
	}
	// Without a moderator PIN nobody could ever start it.
	if strings.Contains(b, "wait-mod") || strings.Contains(b, "enter-sound") || !strings.Contains(b, "silence_stream://-1") {
		t.Errorf("room B's settings are wrong:\n%s", b)
	}
	if strings.Contains(out, "1111") || strings.Contains(out, "9999") {
		t.Error("a PIN is in the switch's configuration, which would ask for it twice")
	}
}
