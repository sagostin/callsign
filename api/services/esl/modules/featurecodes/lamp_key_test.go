package featurecodes

import (
	"testing"

	"callsign/models"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestPressedLampKey(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:lampkey?mode=memory&cache=private"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.FeatureCode{}, &models.ParkSlot{}); err != nil {
		t.Fatal(err)
	}
	tid := uint(1)
	add := func(code string, a models.FeatureCodeAction) {
		if err := db.Create(&models.FeatureCode{TenantID: &tid, Code: code, Name: code, Action: a, Enabled: true}).Error; err != nil {
			t.Fatal(err)
		}
	}
	press := func(dest, own string) string {
		k := pressedLampKey(db, 1, dest, own)
		switch {
		case k == nil:
			return ""
		case k.Dial != "":
			return "dial " + k.Dial
		}
		return k.Function + " " + k.Params["mode"] + k.Params["fixed_call_flow"] + " by " + k.Code.Code
	}
	if got := press("dnd+1001", "1001"); got != "" {
		t.Errorf("no code for it, but got %q", got)
	}
	add("*57", models.FCActionParkSlot)
	add("*58", models.FCActionParkRetrieve)
	add("*78", models.FCActionDND)
	add("*72", models.FCActionCallForward)
	add("*28", models.FCActionCallFlowToggle)
	if err := db.Create(&models.ParkSlot{TenantID: 1, SlotNumber: 2, LotName: "default", IsOccupied: true}).Error; err != nil {
		t.Fatal(err)
	}
	db.Create(&models.ParkSlot{TenantID: 2, SlotNumber: 1, LotName: "default", IsOccupied: true}) // another tenant's

	for _, c := range [][3]string{
		{"park+*5701", "1001", "dial *5701"}, // free: park there
		{"park+*5702", "1001", "dial *5802"}, // someone waits: pick up
		{"park+oops", "1001", ""},
		{"flow+*30", "", "call_flow.toggle *30 by *28"},
		{"dnd+1001", "1001", "dnd.set toggle by *78"},
		{"dnd+1002", "1001", ""}, // someone else's
		{"dnd+1001", "", ""},     // not signed in
		{"forward+1001", "1001", "call_forward.set toggle by *72"},
		{"dnd+", "1001", ""}, {"1001", "1001", ""},
	} {
		if got := press(c[0], c[1]); got != c[2] {
			t.Errorf("%s pressed by %q: got %q, want %q", c[0], c[1], got, c[2])
		}
	}
}
