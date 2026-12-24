package models

import (
	"strings"
	"testing"
)

// The old room list's guest names and links carry over to the extensions,
// once, and a database that never had the table is fine.
func TestMigrateLegacyRooms(t *testing.T) {
	db := settingsDB(t, "legacyrooms")
	if err := migrateLegacyRooms(db); err != nil { // no table yet
		t.Fatal(err)
	}
	db.Where("name = ?", "legacy_rooms_to_tags_v1").Delete(&AppMigration{})
	if err := db.Exec(`CREATE TABLE hotel_rooms (id integer primary key, deleted_at datetime, tenant_id integer,
		extension text, extension_id integer, guest_name text)`).Error; err != nil {
		t.Fatal(err)
	}
	a := Extension{TenantID: 1, Extension: "2104", DirectoryFirstName: "Room 2104", Tags: []string{"floor-2"}}
	b := Extension{TenantID: 1, Extension: "2105", DirectoryFirstName: "Room 2105"}
	other := Extension{TenantID: 2, Extension: "2104", DirectoryFirstName: "Theirs"}
	db.Create(&a)
	db.Create(&b)
	db.Create(&other)
	db.Exec(`INSERT INTO hotel_rooms (tenant_id, extension, extension_id, guest_name) VALUES
		(1, '', ?, ' Jones, Ann<script> '), (1, '2105', NULL, ''), (1, '9999', NULL, 'Nobody')`, a.ID)
	db.Exec(`INSERT INTO hotel_rooms (tenant_id, extension, guest_name, deleted_at) VALUES (2, '2104', 'Deleted', '2026-01-01')`)
	if err := migrateLegacyRooms(db); err != nil {
		t.Fatal(err)
	}
	db.First(&a, a.ID)
	db.First(&b, b.ID)
	db.First(&other, other.ID)
	if a.DirectoryFirstName != "Jones, Annscript" || strings.Join(a.Tags, ",") != "floor-2,room" {
		t.Fatalf("linked by id: %q %v", a.DirectoryFirstName, a.Tags)
	}
	if b.DirectoryFirstName != "Room 2105" || strings.Join(b.Tags, ",") != "room" {
		t.Fatalf("linked by number, no guest: %q %v", b.DirectoryFirstName, b.Tags)
	}
	if other.DirectoryFirstName != "Theirs" || len(other.Tags) != 0 {
		t.Fatalf("a deleted room or another tenant changed: %+v", other)
	}
}
