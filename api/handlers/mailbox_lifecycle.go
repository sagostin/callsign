package handlers

import (
	"os"
	"path/filepath"
	"time"

	"callsign/models"
	"callsign/services/esl"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// A mailbox is found by its number, so one that outlives its extension
// would open for whoever gets the number next. These keep the two together.

// deleteMailbox deletes a mailbox with its messages, recordings, greeting
// and on-call list.
func (h *Handler) deleteMailbox(box *models.VoicemailBox) error {
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Delete(box).Error; err != nil {
			return err
		}
		if err := tx.Where("box_id = ?", box.ID).Delete(&models.OnCallList{}).Error; err != nil {
			return err
		}
		return tx.Model(&models.OnCallAlert{}).Where("box_id = ? AND status IN ?", box.ID, models.OnCallOpen).
			Updates(map[string]interface{}{"status": models.OnCallCancelled, "next_at": nil, "closed_at": time.Now()}).Error
	})
	if err != nil {
		return err
	}
	h.clearMailbox(box)
	h.resetGreeting(box)
	h.mailboxLampOff(box.TenantID, box.Extension)
	return nil
}

func (h *Handler) mailboxLampOff(tenantID uint, number string) {
	if h.ESLManager != nil {
		h.ESLManager.SendMWI(number, h.tenantDomain(tenantID), 0, 0)
	}
}

// deleteExtensionMailboxes deletes the mailboxes of a deleted extension.
func (h *Handler) deleteExtensionMailboxes(ext *models.Extension) error {
	var boxes []models.VoicemailBox
	if err := h.DB.Where("tenant_id = ? AND (extension_id = ? OR (extension = ? AND extension_id = 0))", ext.TenantID, ext.ID, ext.Extension).
		Find(&boxes).Error; err != nil {
		return err
	}
	for i := range boxes {
		if err := h.deleteMailbox(&boxes[i]); err != nil {
			return err
		}
	}
	return nil
}

// freeMailboxNumber makes sure nobody else's mailbox is on a number that an
// extension is about to get. One left by a deleted extension is deleted;
// one whose owner has moved to another number goes to them. A mailbox made
// without an extension stays, for the extension to take over.
func (h *Handler) freeMailboxNumber(tenantID uint, number string, extID uint) error {
	var boxes []models.VoicemailBox
	if err := h.DB.Where("tenant_id = ? AND extension = ? AND extension_id NOT IN ?", tenantID, number, []uint{0, extID}).
		Find(&boxes).Error; err != nil {
		return err
	}
	for i := range boxes {
		var owner models.Extension
		found := h.DB.Where("id = ? AND tenant_id = ?", boxes[i].ExtensionID, tenantID).Limit(1).Find(&owner)
		if found.Error != nil {
			return found.Error
		}
		var err error
		if found.RowsAffected == 0 {
			err = h.deleteMailbox(&boxes[i])
		} else if owner.Extension != number {
			err = h.moveMailbox(&boxes[i], owner.Extension)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// moveMailbox gives a mailbox its owner's new number. If they already have
// one there, the messages move into it.
func (h *Handler) moveMailbox(box *models.VoicemailBox, number string) error {
	from := box.Extension
	var there models.VoicemailBox
	found := h.DB.Where("tenant_id = ? AND extension = ? AND id <> ?", box.TenantID, number, box.ID).Order("id").Limit(1).Find(&there)
	if found.Error != nil {
		return found.Error
	}
	if found.RowsAffected > 0 {
		if err := h.DB.Model(&models.VoicemailMessage{}).Where("box_id = ?", box.ID).Update("box_id", there.ID).Error; err != nil {
			return err
		}
		if err := h.deleteMailbox(box); err != nil {
			return err
		}
		h.syncVoicemailBox(there.ID)
		return nil
	}
	if err := h.DB.Model(box).Update("extension", number).Error; err != nil {
		return err
	}
	h.moveGreeting(box, from, number)
	h.mailboxLampOff(box.TenantID, from)
	h.syncVoicemailBox(box.ID)
	return nil
}

// moveGreeting moves a recorded greeting to the new number's folder: the
// next person on the old number records theirs under the same name.
func (h *Handler) moveGreeting(box *models.VoicemailBox, from, to string) {
	domain := h.tenantDomain(box.TenantID)
	if box.GreetingPath == "" || domain == "" || filepath.Dir(box.GreetingPath) != esl.MailboxDir(domain, from) {
		return
	}
	moved := filepath.Join(esl.MailboxDir(domain, to), filepath.Base(box.GreetingPath))
	err := os.MkdirAll(filepath.Dir(moved), 0755)
	if err == nil {
		err = os.Rename(box.GreetingPath, moved)
	}
	if err == nil {
		err = h.DB.Model(box).Update("greeting_path", moved).Error
	}
	if err != nil {
		log.WithError(err).WithField("box_id", box.ID).Warn("Voicemail greeting not moved to the new number")
	}
}
