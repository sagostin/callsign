package models

import (
	"strings"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestTenantSecrets(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:tenantsecrets?mode=memory"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&Tenant{}); err != nil {
		t.Fatal(err)
	}
	plain := `{"country":"CA","messaging_auth_token":"tok","smtp_password":"hunter2"}`
	db.Create(&Tenant{ID: 1, Name: "a", Domain: "a.test", Settings: plain})
	db.Create(&Tenant{ID: 2, Name: "b", Domain: "b.test", Settings: `{"country": "US", "smtp_password": ""}`})
	stored := func(id uint) string {
		var x Tenant
		db.First(&x, id)
		return x.Settings
	}

	// Without a key there's nothing to seal with; with one, the next start does.
	t.Setenv("ENCRYPTION_KEY", "")
	t.Setenv("ENCRYPTION_SALT", "")
	if err := SealStoredTenantSettings(db); err != nil || stored(1) != plain {
		t.Fatalf("no key: %v", err)
	}
	t.Setenv("ENCRYPTION_KEY", "test-key-for-tenant-secrets-only")
	t.Setenv("ENCRYPTION_SALT", "test-salt-for-tenant")
	if err := SealStoredTenantSettings(db); err != nil {
		t.Fatal(err)
	}
	sealed := stored(1)
	if strings.Contains(sealed, "hunter2") || strings.Contains(sealed, `"tok"`) || !strings.Contains(sealed, `"smtp_password":"enc:`) || !strings.Contains(sealed, `"country":"CA"`) {
		t.Fatal("not sealed, or something else was lost")
	}
	if OpenTenantSettings(sealed) != plain {
		t.Fatal("doesn't open again")
	}
	if err := SealStoredTenantSettings(db); err != nil || stored(1) != sealed {
		t.Fatal("sealed twice")
	}
	if got := stored(2); got != `{"country": "US", "smtp_password": ""}` {
		t.Fatalf("a tenant without passwords changed: %s", got)
	}
	if got := HideTenantSecrets(sealed); got != `{"country":"CA"}` {
		t.Fatalf("hidden: %s", got)
	}
	for _, s := range []string{"", "null", "{}", "not json", `{"smtp_password":5}`} {
		if SealTenantSettings(s) != s {
			t.Errorf("%q changed", s)
		}
	}
}
