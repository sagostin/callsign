package models

import (
	"gorm.io/gorm"
)

// migrateLegacyRooms carries over what the old room list held that the
// generic pieces now cover: each linked extension gets the tag "room", and
// a guest name becomes its display name. Nothing depends on the tag; it's
// only there so existing data isn't lost. The old table is left in place
// (and no longer used) so nothing is dropped without a person looking.
func migrateLegacyRooms(db *gorm.DB) error {
	return RunOnce(db, "legacy_rooms_to_tags_v1", func(tx *gorm.DB) error {
		if !tx.Migrator().HasTable("hotel_rooms") {
			return nil
		}
		var rooms []struct {
			TenantID    uint
			Extension   string
			ExtensionID *uint
			GuestName   string
		}
		if err := tx.Table("hotel_rooms").Where("deleted_at IS NULL").
			Select("tenant_id, extension, extension_id, guest_name").Scan(&rooms).Error; err != nil {
			return err
		}
		for _, r := range rooms {
			var ext Extension
			q := tx.Where("tenant_id = ?", r.TenantID)
			if r.ExtensionID != nil && *r.ExtensionID != 0 {
				q = q.Where("id = ?", *r.ExtensionID)
			} else if r.Extension != "" {
				q = q.Where("extension = ?", r.Extension)
			} else {
				continue
			}
			if q.First(&ext).Error != nil {
				continue
			}
			fields := []string{}
			if tags, err := NormalizeTags(append(append([]string{}, ext.Tags...), "room")); err == nil && len(tags) != len(ext.Tags) {
				ext.Tags = tags
				fields = append(fields, "tags")
			}
			if name := cleanLegacyName(r.GuestName); name != "" {
				ext.DirectoryFirstName, ext.DirectoryLastName = name, ""
				fields = append(fields, "directory_first_name", "directory_last_name")
			}
			if len(fields) == 0 {
				continue
			}
			if err := tx.Model(&ext).Select(fields).Updates(&ext).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// cleanLegacyName keeps a stored guest name to what a display name allows.
func cleanLegacyName(s string) string {
	out := make([]rune, 0, len(s))
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r == '"' || r == '<' || r == '>' || r == '{' || r == '}' || r == '\\' || r == '|' {
			continue
		}
		out = append(out, r)
	}
	if len(out) > 60 {
		out = out[:60]
	}
	for len(out) > 0 && out[len(out)-1] == ' ' {
		out = out[:len(out)-1]
	}
	for len(out) > 0 && out[0] == ' ' {
		out = out[1:]
	}
	return string(out)
}
