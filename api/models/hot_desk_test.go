package models

import (
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestHotDesk(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&Device{}, &DeviceLine{}, &Extension{}); err != nil {
		t.Fatal(err)
	}
	mk := func(n string) *Extension {
		e := &Extension{TenantID: 1, Extension: n, Enabled: true}
		if err := db.Create(e).Error; err != nil {
			t.Fatal(err)
		}
		return e
	}
	alice, bob, lobby := mk("1001"), mk("1002"), mk("1009")
	desk := func(name, mac string, hot bool) *Device {
		d := &Device{TenantID: 1, Name: name, MAC: mac, HotDesking: hot, Enabled: true}
		if err := db.Create(d).Error; err != nil {
			t.Fatal(err)
		}
		db.Model(d).Update("hot_desking", hot) // default:false would win over false
		return d
	}
	a, b, fixed := desk("Desk A", "aa", true), desk("Desk B", "bb", true), desk("Reception", "cc", false)
	// Desk A has a permanent line for the lobby extension.
	lid := lobby.ID
	db.Create(&DeviceLine{DeviceID: a.ID, LineNumber: 1, ExtensionID: &lid, LineType: "line", Enabled: true})

	lines := func(d *Device) (out []string) {
		var ls []DeviceLine
		db.Where("device_id = ?", d.ID).Order("line_number").Find(&ls)
		for _, l := range ls {
			var e Extension
			db.First(&e, *l.ExtensionID)
			s := e.Extension
			if l.HotDesk {
				s += "*"
			}
			out = append(out, s)
		}
		return out
	}
	eq := func(what string, got []string, want ...string) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s: got %v, want %v", what, got, want)
		}
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("%s: got %v, want %v", what, got, want)
			}
		}
	}

	if _, err := HotDeskLogin(db, fixed, alice); err != ErrHotDeskNotAllowed {
		t.Fatalf("a phone without hot desking: %v", err)
	}
	if _, err := HotDeskLogin(db, a, alice); err != nil {
		t.Fatal(err)
	}
	eq("alice at A", lines(a), "1001*", "1009")
	if AuthenticatedExtension(db, 1, a.RegistrationUser) != "1001" {
		t.Fatal("desk A should call out as alice")
	}
	// Bob takes desk A: alice is logged out of it.
	if _, err := HotDeskLogin(db, a, bob); err != nil {
		t.Fatal(err)
	}
	eq("bob at A", lines(a), "1002*", "1009")
	// Bob moves to desk B: one desk at a time.
	changed, _ := HotDeskLogin(db, b, bob)
	eq("A after bob moved", lines(a), "1009")
	eq("bob at B", lines(b), "1002*")
	if len(changed) < 3 {
		t.Fatalf("directory users to flush: %v", changed)
	}
	ext, _, err := HotDeskLogout(db, b)
	if err != nil || ext != "1002" {
		t.Fatalf("logout: %q %v", ext, err)
	}
	eq("B after logout", lines(b))
	if ext, _, _ := HotDeskLogout(db, b); ext != "" {
		t.Fatal("logging out an empty desk")
	}
	if d, err := HotDeskDevice(db, 1, fixed.RegistrationUser); err != ErrHotDeskNotAllowed || d == nil {
		t.Fatalf("HotDeskDevice on a fixed phone: %v", err)
	}
	if _, err := HotDeskDevice(db, 1, "1001"); err == nil {
		t.Fatal("an extension login is not a shared phone")
	}
}
