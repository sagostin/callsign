package models

import (
	"encoding/json"
	"strings"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestScrubAuditPassphrases(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&AuditLog{}, &AppMigration{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&AuditLog{NewValue: json.RawMessage(`{"history":true,"passphrase":"export file key"}`)})
	db.Create(&AuditLog{NewValue: json.RawMessage(`{"name":"Front desk"}`)})
	if err := scrubAuditPassphrases(db); err != nil {
		t.Fatal(err)
	}
	var logs []AuditLog
	db.Order("id").Find(&logs)
	if strings.Contains(string(logs[0].NewValue), "export file key") || !strings.Contains(string(logs[0].NewValue), `"history":true`) {
		t.Fatalf("scrubbed: %s", logs[0].NewValue)
	}
	if string(logs[1].NewValue) != `{"name":"Front desk"}` {
		t.Fatalf("other entry changed: %s", logs[1].NewValue)
	}
}
