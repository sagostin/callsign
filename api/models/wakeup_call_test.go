package models

import (
	"testing"
	"time"
)

func TestWakeupNextRun(t *testing.T) {
	loc, _ := time.LoadLocation("America/Toronto")
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	date := func(s string) *string { return &s }

	cases := []struct {
		name string
		w    WakeupCall
		now  string
		want string // "" = none
	}{
		{"once later today", WakeupCall{Time: "07:00", Recurrence: WakeupOnce}, "2026-12-23 06:00", "2026-12-23 07:00"},
		{"once rolls to tomorrow", WakeupCall{Time: "07:00", Recurrence: WakeupOnce}, "2026-12-23 08:00", "2026-12-24 07:00"},
		{"once on a future date", WakeupCall{Time: "07:00", Date: date("2026-12-30"), Recurrence: WakeupOnce}, "2026-12-23 08:00", "2026-12-30 07:00"},
		{"once on a passed date", WakeupCall{Time: "07:00", Date: date("2026-12-20"), Recurrence: WakeupOnce}, "2026-12-23 08:00", ""},
		{"once on today, passed", WakeupCall{Time: "07:00", Date: date("2026-12-23"), Recurrence: WakeupOnce}, "2026-12-23 08:00", ""},
		{"daily after ringing", WakeupCall{Time: "07:00", Recurrence: WakeupDaily}, "2026-12-23 07:00", "2026-12-24 07:00"},
		{"weekdays skip weekend", WakeupCall{Time: "07:00", Recurrence: WakeupWeekdays}, "2026-12-25 07:30", "2026-12-28 07:00"}, // Fri -> Mon
		{"daily from a start date", WakeupCall{Time: "06:15", Date: date("2027-01-04"), Recurrence: WakeupDaily}, "2026-12-23 08:00", "2027-01-04 06:15"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := c.w.NextRun(at(c.now), loc)
			if c.want == "" {
				if got != nil {
					t.Fatalf("want none, got %v", got)
				}
				return
			}
			if got == nil || !got.Equal(at(c.want)) {
				t.Fatalf("want %s, got %v", c.want, got)
			}
		})
	}
}

func TestWakeupValidate(t *testing.T) {
	ok := WakeupCall{Extension: "101", Time: "07:00", Recurrence: WakeupDaily, Status: WakeupPending}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []WakeupCall{
		{Time: "07:00", Recurrence: WakeupOnce, Status: WakeupPending},
		{Extension: "101", Time: "7am", Recurrence: WakeupOnce, Status: WakeupPending},
		{Extension: "101", Time: "07:00", Recurrence: "hourly", Status: WakeupPending},
		{Extension: "101", Time: "07:00", Recurrence: WakeupOnce, Status: "ringing"},
	} {
		if bad.Validate() == nil {
			t.Errorf("expected error for %+v", bad)
		}
	}
}
