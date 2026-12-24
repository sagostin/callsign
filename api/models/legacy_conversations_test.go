package models

import (
	"testing"
	"time"
)

// Personal-number conversations move into chat threads once: messages
// keep their UUIDs, text, status and direction; queue items, history and
// media follow them; a thread already open for the same two numbers is
// joined, not duplicated.
func TestMigrateConversations(t *testing.T) {
	db := settingsDB(t, "legacyconvs")
	if err := db.AutoMigrate(&Conversation{}, &Message{}, &MessageMedia{}, &ChatThread{}, &ChatMessage{}, &ChatAttachment{},
		&MessageQueueItem{}, &MessageEvent{}); err != nil {
		t.Fatal(err)
	}
	db.Where("name = ?", "conversations_to_threads_v1").Delete(&AppMigration{})

	at := time.Date(2026, 11, 2, 15, 4, 0, 0, time.UTC)
	cv := Conversation{TenantID: 1, ExtensionID: 7, LocalNumber: "+15125550101", RemoteNumber: "+15125559001", LastMessage: at, Status: "archived"}
	db.Create(&cv)
	in := Message{TenantID: 1, ExtensionID: 7, ConversationID: &cv.ID, Direction: "inbound", From: cv.RemoteNumber, To: cv.LocalNumber,
		Body: "Is the room ready?", Status: "delivered", ExternalID: "in-1"}
	out := Message{TenantID: 1, ExtensionID: 7, ConversationID: &cv.ID, Direction: "outbound", From: cv.LocalNumber, To: cv.RemoteNumber,
		Body: "Yes, come on up", Status: "sent", ExternalID: "out-1"}
	db.Create(&in)
	db.Create(&out)
	db.Create(&MessageMedia{TenantID: 1, MessageID: in.ID, ContentType: "image/jpeg", FileName: "a.jpg", ExternalURL: "https://media.example/a.jpg"})
	item := MessageQueueItem{TenantID: 1, ProviderID: 3, FromNumber: cv.LocalNumber, ToNumber: cv.RemoteNumber, Body: "x", MessageID: &out.ID, Status: "sent"}
	db.Create(&item)
	db.Create(&MessageEvent{TenantID: 1, MessageID: &out.ID, Kind: "queued"})

	// Someone else already has a thread on the shared side of the same
	// number, written without the +.
	cv2 := Conversation{TenantID: 1, ExtensionID: 7, LocalNumber: "+15125550101", RemoteNumber: "+15125559002", LastMessage: at}
	db.Create(&cv2)
	db.Create(&Message{TenantID: 1, ExtensionID: 7, ConversationID: &cv2.ID, Direction: "inbound", Body: "hello", Status: "delivered"})
	old := ChatThread{TenantID: 1, Channel: ChannelSMS, LocalNumber: "15125550101", RemoteNumber: "+15125559002", IsGroupSMS: true, Status: "open"}
	db.Create(&old)

	if err := migrateConversations(db); err != nil {
		t.Fatal(err)
	}
	if err := migrateConversations(db); err != nil { // once only
		t.Fatal(err)
	}

	var threads []ChatThread
	db.Order("id").Find(&threads)
	if len(threads) != 2 {
		t.Fatalf("threads: %+v", threads)
	}
	var moved ChatThread
	db.Where("uuid = ?", cv.UUID).First(&moved)
	if moved.ID == 0 || moved.LocalNumber != "+15125550101" || moved.RemoteNumber != "+15125559001" || moved.Status != "resolved" ||
		moved.LastMessageAt == nil || !moved.LastMessageAt.Equal(at) {
		t.Fatalf("moved: %+v", moved)
	}
	var msgs []ChatMessage
	db.Where("thread_id = ?", moved.ID).Preload("Attachments").Order("id").Find(&msgs)
	if len(msgs) != 2 || msgs[0].UUID != in.UUID || msgs[0].Body != "Is the room ready?" || msgs[0].SenderType != "contact" ||
		msgs[0].ExternalID != "in-1" || len(msgs[0].Attachments) != 1 || msgs[0].Attachments[0].ExternalURL != "https://media.example/a.jpg" ||
		msgs[1].UUID != out.UUID || msgs[1].SenderType != "extension" || msgs[1].SenderID != 7 || msgs[1].Status != "sent" {
		t.Fatalf("messages: %+v", msgs)
	}
	db.First(&item, item.ID)
	var ev MessageEvent
	db.First(&ev)
	if item.MessageID != nil || item.ChatMessageID == nil || *item.ChatMessageID != msgs[1].ID || ev.ChatMessageID == nil || *ev.ChatMessageID != msgs[1].ID {
		t.Fatalf("queue %+v, event %+v", item, ev)
	}
	var joined int64
	db.Model(&ChatMessage{}).Where("thread_id = ?", old.ID).Count(&joined)
	if joined != 1 {
		t.Fatalf("joined the existing thread: %d", joined)
	}
	var total int64
	db.Model(&ChatMessage{}).Count(&total)
	if total != 3 {
		t.Fatalf("messages moved twice: %d", total)
	}
}
