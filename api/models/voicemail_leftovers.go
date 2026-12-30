package models

import (
	"os"
	"strings"
	"time"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// SeparateReusedMailboxes repairs numbers that were given to somebody new
// while the mailbox of a deleted extension was still on them. Mailboxes
// are found by number, oldest first, so the new person was using the old
// one: it held both people's messages, and theirs was never used.
//
// The mailbox in use stays, with its settings, and becomes the new
// person's. Messages from before their extension existed are deleted (the
// recordings are left on disk). Mailboxes on numbers nobody has are left
// alone: calls may be sent to them on purpose. Creating an extension on
// such a number deletes them.
func SeparateReusedMailboxes(db *gorm.DB) error {
	return RunOnce(db, "voicemail_reused_numbers", func(tx *gorm.DB) error {
		var exts []Extension
		if err := tx.Where(`EXISTS (SELECT 1 FROM voicemail_boxes b JOIN extensions gone ON gone.id = b.extension_id
			WHERE b.deleted_at IS NULL AND b.tenant_id = extensions.tenant_id AND b.extension = extensions.extension
			AND gone.deleted_at IS NOT NULL AND gone.tenant_id = b.tenant_id AND gone.extension = b.extension)`).
			Order("id").Find(&exts).Error; err != nil {
			return err
		}
		for i := range exts {
			if err := separateMailbox(tx, &exts[i]); err != nil {
				return err
			}
		}
		return nil
	})
}

func separateMailbox(tx *gorm.DB, ext *Extension) error {
	var boxes []VoicemailBox
	if err := tx.Where("tenant_id = ? AND extension = ?", ext.TenantID, ext.Extension).Order("id").Find(&boxes).Error; err != nil {
		return err
	}
	used := &boxes[0]
	ids := make([]uint, len(boxes))
	for i, b := range boxes {
		ids[i] = b.ID
	}
	old := tx.Where("box_id IN ? AND created_at < ?", ids, ext.CreatedAt).Delete(&VoicemailMessage{})
	if old.Error != nil {
		return old.Error
	}
	if len(ids) > 1 {
		if err := tx.Model(&VoicemailMessage{}).Where("box_id IN ?", ids[1:]).Update("box_id", used.ID).Error; err != nil {
			return err
		}
		if err := tx.Where("box_id IN ?", ids[1:]).Delete(&OnCallList{}).Error; err != nil {
			return err
		}
		if err := tx.Where("id IN ?", ids[1:]).Delete(&VoicemailBox{}).Error; err != nil {
			return err
		}
	}
	on, _ := VoicemailOn(tx, ext)
	set := map[string]interface{}{"extension_id": ext.ID, "password": ext.VoicemailPassword, "email": ext.VoicemailMailTo, "enabled": on}
	if olderFile(used.GreetingPath, ext.CreatedAt) {
		set["greeting_path"], set["greeting_type"] = "", ""
	}
	if err := tx.Model(used).Updates(set).Error; err != nil {
		return err
	}
	used.Recount(tx)
	log.Infof("Voicemail: mailbox %s of tenant %d now belongs to the extension's current holder; %d older messages deleted", ext.Extension, ext.TenantID, old.RowsAffected)
	return nil
}

func olderFile(path string, than time.Time) bool {
	if path == "" {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && st.ModTime().Before(than)
}

// DropGreetingFile deletes a greeting that a mailbox no longer uses, unless
// it's one of the saved greetings, which can be chosen again.
func DropGreetingFile(db *gorm.DB, path string) {
	if path == "" {
		return
	}
	var saved int64
	if rel, ok := strings.CutPrefix(path, MediaStorageRoot+"/"); ok && db.Migrator().HasTable(&MediaFile{}) {
		db.Model(&MediaFile{}).Where("path = ?", rel).Count(&saved)
		if saved > 0 {
			return
		}
	}
	if db.Model(&GreetingScript{}).Where("file_path = ?", path).Count(&saved).Error == nil && saved == 0 {
		os.Remove(path)
	}
}
