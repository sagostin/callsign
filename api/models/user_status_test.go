package models

import (
	"strings"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestUserStatus(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:userstatus?mode=memory"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&Tenant{}, &Extension{}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 30, 22, 10, 0, 0, time.FixedZone("x", -5*3600))
	past, later := now.Add(-time.Minute).UTC(), now.Add(time.Hour).UTC()

	var e Extension
	if err := e.PickStatus("dnd", "  In\n surgery\u202e ", &later); err != nil || !e.DoNotDisturb || e.StatusNote != "In surgery" || e.StatusNow() != "dnd" {
		t.Errorf("%+v %v", e.StatusNote, err)
	}
	if err := e.PickStatus("available", "", &later); err != nil || e.DoNotDisturb || e.StatusUntil != nil {
		t.Errorf("available: %v %v", e.StatusUntil, err)
	}
	if e.PickStatus("invisible", "", nil) == nil || e.PickStatus("away", strings.Repeat("é", 61), nil) == nil || e.PickStatus("away", strings.Repeat("é", 60), nil) != nil {
		t.Error("checks")
	}
	for after, want := range map[string]string{"": "never", "30m": "2026-12-31T03:40:00Z", "today": "2026-12-31T05:00:00Z", "5s": "refused", "-1h": "refused", "soon": "refused"} {
		got := "never"
		if u, err := StatusEnds(after, now); err != nil {
			got = "refused"
		} else if u != nil {
			got = u.Format(time.RFC3339)
		}
		if got != want {
			t.Errorf("%q ends %s, want %s", after, got, want)
		}
	}

	many := SavedStatuses{}
	for i := 0; i < 13; i++ {
		many = append(many, SavedStatus{"away", strings.Repeat("x", i+1)})
	}
	if got, err := (SavedStatuses{{"away", " Lunch "}, {"away", "Lunch"}, {"dnd", "Lunch"}}).Clean(); err != nil || len(got) != 2 {
		t.Errorf("saved: %v %v", got, err)
	}
	for _, bad := range []SavedStatuses{many, {{"away", " "}}, {{"gone", "x"}}} {
		if _, err := bad.Clean(); err == nil {
			t.Errorf("%v taken", bad)
		}
	}

	for _, x := range []Extension{
		{Extension: "1", UserStatus: "dnd", DoNotDisturb: true, StatusNote: "a", StatusUntil: &past},
		{Extension: "2", UserStatus: "away", StatusNote: "b", StatusUntil: &past},
		{Extension: "3", UserStatus: "dnd", DoNotDisturb: true, StatusUntil: &later},
		{Extension: "4", UserStatus: "dnd", DoNotDisturb: true},
		{Extension: "5", UserStatus: "away", DoNotDisturb: true, StatusUntil: &past}, // a star code's do not disturb stays
	} {
		x.TenantID = 1
		if err := db.Create(&x).Error; err != nil {
			t.Fatal(err)
		}
	}
	off, err := EndStatuses(db, now)
	if err != nil || len(off) != 1 || off[0].Extension != "1" || !off[0].DoNotDisturb {
		t.Errorf("ended %v %v", off, err)
	}
	var all []Extension
	db.Order("extension").Find(&all)
	got := ""
	for _, x := range all {
		got += x.Extension + x.StatusNow() + x.StatusNote + " "
	}
	if got != "1available 2available 3dnd 4dnd 5dnd " {
		t.Errorf("after: %s", got)
	}

	// Turned off and on again by star code, it isn't the picker's any more.
	e = Extension{UserStatus: "dnd", DoNotDisturb: true}
	e.DNDSetElsewhere(true)
	if e.UserStatus != "dnd" {
		t.Error("nothing had changed")
	}
	e.DNDSetElsewhere(false)
	if e.UserStatus != "" {
		t.Error("still the picker's")
	}
}
