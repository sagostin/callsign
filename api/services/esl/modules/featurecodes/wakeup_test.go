package featurecodes

import (
	"testing"
	"time"

	"callsign/models"
)

func TestParseHHMM(t *testing.T) {
	for in, want := range map[string]string{"0630": "06:30", "2359": "23:59", "0000": "00:00", "2400": "", "0660": "", "630": "", "06a0": ""} {
		got, ok := parseHHMM(in)
		if got != want || ok != (want != "") {
			t.Errorf("%q: got %q %v", in, got, ok)
		}
	}
}

func TestSpokenWhen(t *testing.T) {
	now := time.Date(2026, 12, 23, 22, 0, 0, 0, time.UTC)
	for at, want := range map[time.Time]string{
		time.Date(2026, 12, 23, 23, 30, 0, 0, time.UTC): "11:30 PM today",
		time.Date(2026, 12, 24, 6, 30, 0, 0, time.UTC):  "6:30 AM tomorrow",
		time.Date(2026, 12, 26, 6, 30, 0, 0, time.UTC):  "6:30 AM on Saturday",
	} {
		if got := spokenWhen(at, now); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestScheduledMenu(t *testing.T) {
	if got := scheduledMenu(&models.WakeupCall{SnoozeMin: 9}); got != "Press 1 to confirm. Press 2 to snooze for 9 minutes." {
		t.Errorf("snooze: %q", got)
	}
	if got := scheduledMenu(&models.WakeupCall{SnoozeMin: 9, Snoozes: models.MaxWakeupSnoozes}); got != "Press 1 to confirm." {
		t.Errorf("no snoozes left: %q", got)
	}
	if got := scheduledMenu(&models.WakeupCall{}); got != "Press 1 to confirm." {
		t.Errorf("no snooze: %q", got)
	}
}
