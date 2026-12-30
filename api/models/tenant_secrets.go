package models

import (
	"encoding/json"
	"strings"

	"gorm.io/gorm"
)

// The passwords in a tenant's settings JSON. They are stored sealed with
// the server's key, as other credentials are, and never shown.
var tenantSecrets = []string{"smtp_password", "messaging_auth_token"}

// IsTenantSecret says whether a tenant setting is a password.
func IsTenantSecret(key string) bool {
	for _, k := range tenantSecrets {
		if k == key {
			return true
		}
	}
	return false
}

// SealTenantSettings seals the passwords in a settings JSON that aren't yet.
func SealTenantSettings(settings string) string {
	return eachTenantSecret(settings, func(s string) string {
		if strings.HasPrefix(s, bodySealedPrefix) {
			return s
		}
		return SealSecret(s)
	})
}

// OpenTenantSettings reads them back, for an export (encrypted as a whole).
func OpenTenantSettings(settings string) string { return eachTenantSecret(settings, OpenSecret) }

// HideTenantSecrets leaves them out, for an answer.
func HideTenantSecrets(settings string) string {
	return eachTenantSecret(settings, func(string) string { return "" })
}

// eachTenantSecret changes the passwords in a settings JSON, leaving out one
// that becomes empty. JSON without any comes back as it was.
func eachTenantSecret(settings string, f func(string) string) string {
	var all map[string]json.RawMessage
	if json.Unmarshal([]byte(settings), &all) != nil {
		return settings
	}
	changed := false
	for _, k := range tenantSecrets {
		var s string
		if json.Unmarshal(all[k], &s) != nil || s == "" {
			continue
		}
		v := f(s)
		if v == s {
			continue
		}
		changed = true
		if v == "" {
			delete(all, k)
		} else {
			all[k], _ = json.Marshal(v)
		}
	}
	if !changed {
		return settings
	}
	out, err := json.Marshal(all)
	if err != nil {
		return settings
	}
	return string(out)
}

// SealStoredTenantSettings seals passwords stored before they were, or
// before the server had a key. It runs at every start.
func SealStoredTenantSettings(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var rows []Tenant
		if err := tx.Unscoped().Select("id", "settings").Find(&rows).Error; err != nil {
			return err
		}
		for _, t := range rows {
			if s := SealTenantSettings(t.Settings); s != t.Settings {
				if err := tx.Unscoped().Model(&Tenant{}).Where("id = ?", t.ID).UpdateColumn("settings", s).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
}
