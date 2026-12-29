package models

import (
	"strings"

	"gorm.io/gorm"
)

// MigrateLiveNames drops the unique indexes that covered deleted rows too,
// so that a name can be used again once its owner is deleted. AutoMigrate
// has made the ones that leave deleted rows out. Safe on every start.
func MigrateLiveNames(db *gorm.DB) error {
	m := db.Migrator()
	for _, old := range []struct {
		model interface{}
		index string
	}{
		{&User{}, "idx_users_username"},
		{&User{}, "idx_users_email"},
		{&TenantProfile{}, "idx_tenant_profiles_name"},
		{&NumberGroup{}, "idx_number_groups_name"},
		{&SystemNumber{}, "idx_system_numbers_phone_number"},
		{&MessagingNumber{}, "idx_messaging_numbers_phone_number"},
		{&ClientRegistration{}, "idx_client_registrations_registration_user"},
	} {
		if m.HasIndex(old.model, old.index) {
			if err := m.DropIndex(old.model, old.index); err != nil {
				return err
			}
		}
	}
	return nil
}

// IsTaken reports whether a save failed because another row has the name.
func IsTaken(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "SQLSTATE 23505") || strings.Contains(err.Error(), "UNIQUE constraint failed"))
}
