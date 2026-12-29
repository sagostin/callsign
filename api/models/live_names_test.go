package models

import (
	"fmt"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestNamesOfDeletedRecordsCanBeUsedAgain(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:live_names?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&User{}, &Tenant{}, &TenantProfile{}, &NumberGroup{}, &SystemNumber{}, &MessagingNumber{}, &ClientRegistration{}); err != nil {
		t.Fatal(err)
	}
	// An install from before: the old unique indexes over every row.
	for _, sql := range []string{
		"CREATE UNIQUE INDEX idx_users_username ON users (username)",
		"CREATE UNIQUE INDEX idx_users_email ON users (email)",
		"CREATE UNIQUE INDEX idx_tenant_profiles_name ON tenant_profiles (name)",
		"CREATE UNIQUE INDEX idx_number_groups_name ON number_groups (name)",
		"CREATE UNIQUE INDEX idx_system_numbers_phone_number ON system_numbers (phone_number)",
		"CREATE UNIQUE INDEX idx_messaging_numbers_phone_number ON messaging_numbers (phone_number)",
		"CREATE UNIQUE INDEX idx_client_registrations_registration_user ON client_registrations (registration_user)",
	} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ { // runs on every start
		if err := MigrateLiveNames(db); err != nil {
			t.Fatal(err)
		}
	}

	n := 0
	other := func() string { n++; return fmt.Sprintf("u%d@example.test", n) }
	for name, make := range map[string]func() interface{}{
		"username":     func() interface{} { return &User{Username: "ann", Email: other(), Password: "x"} },
		"email":        func() interface{} { return &User{Username: other(), Email: "bob@example.test", Password: "x"} },
		"plan":         func() interface{} { return &TenantProfile{Name: "Basic"} },
		"number group": func() interface{} { return &NumberGroup{Name: "Local", GatewayPriorities: GatewayPriorityList{{}}} },
		"number":       func() interface{} { return &SystemNumber{PhoneNumber: "+15125550100"} },
		"messaging":    func() interface{} { return &MessagingNumber{PhoneNumber: "+15125550100"} },
		"registration": func() interface{} { return &ClientRegistration{RegistrationUser: "app_1"} },
	} {
		first := make()
		if err := db.Create(first).Error; err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := db.Create(make()).Error; !IsTaken(err) {
			t.Errorf("%s: two at once: %v", name, err)
		}
		db.Delete(first)
		if err := db.Create(make()).Error; err != nil {
			t.Errorf("%s: again after deleting: %v", name, err)
		}
	}
}
