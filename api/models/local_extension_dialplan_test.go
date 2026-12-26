package models

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Catch-alls still as first given answer 404 for numbers that aren't
// extensions after the update; edited ones are left alone.
func TestMigrateLocalExtensionDialplan(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+uuid.NewString()+"?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&Tenant{}, &Dialplan{}, &AppMigration{}); err != nil {
		t.Fatal(err)
	}
	a := Tenant{Name: "A", Domain: "a.test"}
	b := Tenant{Name: "B", Domain: "b.test"}
	db.Create(&a)
	db.Create(&b)
	edited := strings.Replace(oldLocalExtensionXML("b.test"), "call_timeout=30", "call_timeout=45", 1)
	stock := Dialplan{TenantID: &a.ID, DialplanName: "Local Extension", DialplanContext: "a.test", DialplanXML: oldLocalExtensionXML("a.test"), Enabled: true}
	custom := Dialplan{TenantID: &b.ID, DialplanName: "Local Extension", DialplanContext: "b.test", DialplanXML: edited, Enabled: true}
	db.Create(&stock)
	db.Create(&custom)

	for i := 0; i < 2; i++ {
		if err := MigrateLocalExtensionDialplan(db); err != nil {
			t.Fatal(err)
		}
	}
	db.First(&stock, stock.ID)
	db.First(&custom, custom.ID)
	if stock.DialplanXML != localExtensionXML("a.test") {
		t.Fatalf("stock catch-all not updated:\n%s", stock.DialplanXML)
	}
	if custom.DialplanXML != edited {
		t.Fatalf("edited catch-all changed:\n%s", custom.DialplanXML)
	}
	x := localExtensionXML("a.test")
	for _, want := range []string{`${user_exists id ${destination_number} a.test}`, `user/${destination_number}@a.test`, `<anti-action application="respond" data="404 Not Found"/>`} {
		if !strings.Contains(x, want) {
			t.Fatalf("missing %q in\n%s", want, x)
		}
	}
}
