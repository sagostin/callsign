package models

import (
	"strings"

	"gorm.io/gorm"
)

// migrateConversations moves personal-number conversations into chat
// threads, so shared and personal texting are one thread model
// (docs/SHARED_INBOX_DESIGN.md §2.2). Each conversation joins the thread
// for the same two numbers, or becomes one; each message becomes a chat
// message with the same UUID (event ids stay the same), status, provider
// id and time. Queue items and message history point at the new
// message, so delivery reports still find it. The old tables are left in
// place and no longer written.
func migrateConversations(db *gorm.DB) error {
	return RunOnce(db, "conversations_to_threads_v1", func(tx *gorm.DB) error {
		if !tx.Migrator().HasTable(&Conversation{}) || !tx.Migrator().HasTable(&ChatThread{}) {
			return nil
		}
		var convs []Conversation
		if err := tx.Order("id").Find(&convs).Error; err != nil {
			return err
		}
		for _, cv := range convs {
			thread, err := threadFor(tx, cv)
			if err != nil {
				return err
			}
			var msgs []Message
			if err := tx.Where("conversation_id = ?", cv.ID).Order("id").Find(&msgs).Error; err != nil {
				return err
			}
			for _, m := range msgs {
				if err := moveMessage(tx, thread, m); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func threadFor(tx *gorm.DB, cv Conversation) (*ChatThread, error) {
	var t ChatThread
	err := tx.Where("tenant_id = ? AND channel IN ? AND remote_number = ? AND (local_number IN ? OR group_sms_number IN ?)",
		cv.TenantID, []string{ChannelSMS, ChannelMMS}, cv.RemoteNumber, legacyNumberForms(cv.LocalNumber), legacyNumberForms(cv.LocalNumber)).
		Order("id").First(&t).Error
	if err == nil {
		if t.LastMessageAt == nil || cv.LastMessage.After(*t.LastMessageAt) {
			last := cv.LastMessage
			tx.Model(&t).Update("last_message_at", &last)
		}
		return &t, nil
	}
	if err != gorm.ErrRecordNotFound {
		return nil, err
	}
	status := "open"
	switch cv.Status {
	case "archived":
		status = "resolved"
	case "blocked":
		status = "closed"
	}
	last := cv.LastMessage
	t = ChatThread{UUID: cv.UUID, TenantID: cv.TenantID, Channel: ChannelSMS, LocalNumber: cv.LocalNumber, RemoteNumber: cv.RemoteNumber,
		Status: status, LastMessageAt: &last}
	t.CreatedAt = cv.CreatedAt
	if err := tx.Create(&t).Error; err != nil {
		return nil, err
	}
	return &t, nil
}

func moveMessage(tx *gorm.DB, t *ChatThread, m Message) error {
	cm := ChatMessage{UUID: m.UUID, TenantID: m.TenantID, ThreadID: t.ID, ContentType: "text",
		BodyEncrypted: m.BodyEncrypted, BodyHash: m.BodyHash, Status: m.Status, DeliveredAt: m.DeliveredAt, ReadAt: m.ReadAt,
		FailedReason: m.ErrorMessage, ExternalID: m.ExternalID}
	cm.CreatedAt, cm.UpdatedAt = m.CreatedAt, m.UpdatedAt
	if m.Direction == "inbound" {
		cm.SenderType = "contact"
		if t.ContactID != nil {
			cm.SenderID = *t.ContactID
		}
	} else {
		cm.SenderType, cm.SenderID = "extension", m.ExtensionID
	}
	if cm.Status == "" {
		cm.Status = "sent"
	}
	if err := tx.Create(&cm).Error; err != nil {
		return err
	}
	for _, model := range []interface{}{&MessageQueueItem{}, &MessageEvent{}} {
		if !tx.Migrator().HasTable(model) {
			continue
		}
		if err := tx.Model(model).Where("message_id = ?", m.ID).
			Updates(map[string]interface{}{"message_id": nil, "chat_message_id": cm.ID}).Error; err != nil {
			return err
		}
	}
	var media []MessageMedia
	tx.Where("message_id = ?", m.ID).Find(&media)
	for _, md := range media {
		name := md.FileName
		if name == "" {
			name = "attachment"
		}
		if err := tx.Create(&ChatAttachment{CreatedAt: md.CreatedAt, MessageID: cm.ID, TenantID: md.TenantID, FileName: name,
			ContentType: md.ContentType, FileSize: md.FileSize, DataBase64: md.DataBase64, ThumbnailBase64: md.ThumbnailBase64,
			ExternalURL: md.ExternalURL, DataHash: md.DataHash}).Error; err != nil {
			return err
		}
	}
	return nil
}

// legacyNumberForms: a number as stored, with and without + and the
// North American 1, so an older thread written another way is found.
func legacyNumberForms(n string) []string {
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, n)
	forms := []string{n, digits, "+" + digits}
	if len(digits) == 11 && digits[0] == '1' {
		forms = append(forms, digits[1:])
	} else if len(digits) == 10 {
		forms = append(forms, "1"+digits, "+1"+digits)
	}
	return forms
}
