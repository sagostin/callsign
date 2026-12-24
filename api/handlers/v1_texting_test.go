package handlers

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"callsign/config"
	"callsign/middleware"
	"callsign/models"
	"callsign/services/messaging"

	"github.com/gofiber/fiber/v2"
)

// Texting in the public API: keys see their tenant's threads only, need
// the texting scopes and no extension or fax box limits, page through
// threads and messages, send, and resolve or assign.
func TestV1Texting(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.Extension{}, &models.User{}, &models.Destination{}, &models.SMSNumberAssignment{},
		&models.ChatThread{}, &models.ChatMessage{}, &models.ChatAttachment{}, &models.ChatThreadRead{}, &models.Contact{},
		&models.APIKey{}, &models.APIIdempotency{}, &models.MessageQueueItem{}, &models.MessagingProvider{}, &models.MessageEvent{},
		&models.MessagingOptOut{}, &models.MessagingSettings{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	db.Create(&models.Tenant{ID: 2, Name: "U", Domain: "u.test", Enabled: true})
	db.Create(&models.MessagingProvider{ID: 3, Name: "C", Type: "fake", Enabled: true})
	prov := uint(3)
	ann := models.Extension{TenantID: 1, Extension: "101"}
	bob := models.Extension{TenantID: 1, Extension: "102"}
	db.Create(&ann)
	db.Create(&bob)
	front := models.Destination{TenantID: 1, DestinationNumber: "+15125550100", SMSEnabled: true, SMSMode: "shared", SMSProviderID: &prov, Enabled: true}
	db.Create(&front)
	db.Create(&models.Destination{TenantID: 2, DestinationNumber: "+15125550200", SMSEnabled: true, SMSProviderID: &prov, Enabled: true})
	db.Create(&models.SMSNumberAssignment{TenantID: 1, DestinationID: front.ID, ExtensionID: ann.ID, Enabled: true})

	var threads []models.ChatThread
	for i := 0; i < 3; i++ {
		th := models.ChatThread{TenantID: 1, Channel: models.ChannelSMS, LocalNumber: "+15125550100", RemoteNumber: fmt.Sprintf("+1512555900%d", i), Status: "open"}
		db.Create(&th)
		threads = append(threads, th)
	}
	theirs := models.ChatThread{TenantID: 2, Channel: models.ChannelSMS, LocalNumber: "+15125550200", RemoteNumber: "+15125559009", Status: "open"}
	db.Create(&theirs)
	th := threads[0]
	in := models.ChatMessage{TenantID: 1, ThreadID: th.ID, SenderType: "contact", Body: "hi", Status: "delivered"}
	db.Create(&in)
	db.Create(&models.ChatAttachment{TenantID: 1, MessageID: in.ID, ContentType: "image/png", FileName: "p.png", FileSize: 1, DataBase64: "eA=="})
	db.Create(&models.ChatMessage{TenantID: 1, ThreadID: th.ID, SenderType: "extension", SenderID: ann.ID, Body: "hello", Status: "sent"})

	h := &Handler{DB: db, Config: &config.Config{}, MsgManager: &messaging.Manager{DB: db, Config: &config.Config{},
		Queue: messaging.NewQueueWorker(db, map[uint]messaging.SMSProvider{3: nil})}}
	admin := tenantApp(1)
	admin.Post("/keys", h.CreateAPIKey)
	mk := func(body string) string {
		st, raw := doJSON(t, admin, "POST", "/keys", body)
		if st != 201 {
			t.Fatalf("create: %d %s", st, raw)
		}
		var out struct{ Token string }
		json.Unmarshal(raw, &out)
		return out.Token
	}
	fullTok := mk(`{"name":"Helpdesk","scopes":["messages:read","messages:send"]}`)
	readTok := mk(`{"name":"Reader","scopes":["messages:read"]}`)
	faxTok := mk(`{"name":"Fax","scopes":["faxes:read"]}`)
	limitedTok := mk(`{"name":"Some","scopes":["messages:read"],"constraints":{"extensions":{"tags":["front"]}}}`)

	v1 := fiber.New()
	v1.Use(middleware.RequireAPIKey(db, middleware.NewRateLimiter(1000, 1000)), middleware.Idempotent(db))
	tx := h.V1RequireTexting
	v1.Get("/threads", tx, middleware.RequireScope("messages:read"), h.V1ListThreads)
	v1.Get("/threads/:id", tx, middleware.RequireScope("messages:read"), h.V1GetThread)
	v1.Patch("/threads/:id", tx, middleware.RequireScope("messages:send"), h.V1UpdateThread)
	v1.Get("/threads/:id/messages", tx, middleware.RequireScope("messages:read"), h.V1ListThreadMessages)
	v1.Get("/threads/:id/attachments/:attachmentId", tx, middleware.RequireScope("messages:read"), h.V1ThreadAttachment)
	v1.Post("/messages", tx, middleware.RequireScope("messages:send"), h.V1SendText)

	if st, raw, _ := keyRequest(t, v1, "GET", "/threads", faxTok, ""); st != 403 || problemCode(raw) != "insufficient_scope" {
		t.Fatalf("fax key: %d %s", st, raw)
	}
	if st, raw, _ := keyRequest(t, v1, "GET", "/threads", limitedTok, ""); st != 403 || problemCode(raw) != "out_of_scope" {
		t.Fatalf("limited key: %d %s", st, raw)
	}

	// Paging through the tenant's threads only, newest first.
	var page struct {
		Data       []V1Thread
		NextCursor string `json:"next_cursor"`
	}
	st, raw, _ := keyRequest(t, v1, "GET", "/threads?limit=2", readTok, "")
	json.Unmarshal(raw, &page)
	if st != 200 || len(page.Data) != 2 || page.NextCursor == "" || page.Data[0].Remote != "+15125559002" || !page.Data[0].Shared {
		t.Fatalf("page 1: %d %s", st, raw)
	}
	_, raw, _ = keyRequest(t, v1, "GET", "/threads?limit=2&cursor="+page.NextCursor, readTok, "")
	json.Unmarshal(raw, &page)
	if len(page.Data) != 1 || page.NextCursor != "" || page.Data[0].ID != "thr_"+th.UUID.String() || strings.Contains(string(raw), "5559009") {
		t.Fatalf("page 2: %s", raw)
	}
	if _, raw, _ := keyRequest(t, v1, "GET", "/threads?remote=(512)%20555-9001", readTok, ""); !strings.Contains(string(raw), "+15125559001") || strings.Contains(string(raw), "+15125559000") {
		t.Fatalf("remote filter: %s", raw)
	}
	if st, _, _ := keyRequest(t, v1, "GET", "/threads/thr_"+theirs.UUID.String(), readTok, ""); st != 404 {
		t.Fatalf("another tenant's thread: %d", st)
	}

	// Messages, newest first, with who sent them.
	tid := "thr_" + th.UUID.String()
	st, raw, _ = keyRequest(t, v1, "GET", "/threads/"+tid+"/messages", readTok, "")
	var msgs struct{ Data []V1TextMessage }
	json.Unmarshal(raw, &msgs)
	if st != 200 || len(msgs.Data) != 2 || msgs.Data[0].Sender.Extension != "101" || msgs.Data[0].Direction != "outbound" ||
		msgs.Data[1].Sender.Type != "contact" || msgs.Data[1].From != "+15125559000" || msgs.Data[1].Status != "received" || len(msgs.Data[1].Attachments) != 1 ||
		strings.Contains(string(raw), "eA==") {
		t.Fatalf("messages: %d %s", st, raw)
	}
	att := msgs.Data[1].Attachments[0].ID
	if st, raw, _ := keyRequest(t, v1, "GET", "/threads/"+tid+"/attachments/"+att, readTok, ""); st != 200 || string(raw) != "x" {
		t.Fatalf("attachment: %d %s", st, raw)
	}
	if st, _, _ := keyRequest(t, v1, "GET", "/threads/thr_"+threads[1].UUID.String()+"/attachments/"+att, readTok, ""); st != 404 {
		t.Fatalf("attachment through another thread: %d", st)
	}

	// Sending.
	if st, raw, _ := keyRequest(t, v1, "POST", "/messages", readTok, `{"thread_id":"`+tid+`","text":"x"}`); st != 403 {
		t.Fatalf("read key sending: %d %s", st, raw)
	}
	st, raw, _ = keyRequest(t, v1, "POST", "/messages", fullTok, `{"thread_id":"`+tid+`","text":"We'll call you"}`)
	var sent V1TextMessage
	json.Unmarshal(raw, &sent)
	if st != 202 || sent.Sender.Type != "api_key" || sent.Sender.Name != "Helpdesk" || sent.ThreadID != tid || sent.To != "+15125559000" {
		t.Fatalf("send: %d %s", st, raw)
	}
	var item models.MessageQueueItem
	if db.Last(&item).Error != nil || item.Body != "We'll call you" || item.FromNumber != "+15125550100" {
		t.Fatalf("queued: %+v", item)
	}
	if st, raw, _ := keyRequest(t, v1, "POST", "/messages", fullTok, `{"from":"+15125550200","to":"5125550199","text":"x"}`); st != 400 {
		t.Fatalf("from another tenant's number: %d %s", st, raw)
	}
	st, raw, _ = keyRequest(t, v1, "POST", "/messages", fullTok, `{"from":"+15125550100","to":"(512) 555-0199","text":"Hello"}`)
	json.Unmarshal(raw, &sent)
	if st != 202 || sent.To != "+15125550199" || sent.ThreadID == tid {
		t.Fatalf("new conversation: %d %s", st, raw)
	}

	// Resolving and assigning.
	if st, raw, _ := keyRequest(t, v1, "PATCH", "/threads/"+tid, fullTok, `{"assigned_to":"102"}`); st != 400 || problemCode(raw) != "not_a_member" {
		t.Fatalf("assign a non-member: %d %s", st, raw)
	}
	st, raw, _ = keyRequest(t, v1, "PATCH", "/threads/"+tid, fullTok, `{"assigned_to":"101","status":"resolved"}`)
	var got V1Thread
	json.Unmarshal(raw, &got)
	if st != 200 || got.AssignedTo == nil || *got.AssignedTo != "101" || got.Status != "resolved" || got.ResolvedAt == nil {
		t.Fatalf("assign and resolve: %d %s", st, raw)
	}
	if _, raw, _ := keyRequest(t, v1, "GET", "/threads?status=resolved", readTok, ""); !strings.Contains(string(raw), tid) || strings.Count(string(raw), `"id"`) != 1 {
		t.Fatalf("resolved filter: %s", raw)
	}
	st, raw, _ = keyRequest(t, v1, "PATCH", "/threads/"+tid, fullTok, `{"assigned_to":"","status":"open"}`)
	if st != 200 || !strings.Contains(string(raw), `"assigned_to":null`) || !strings.Contains(string(raw), `"status":"open"`) {
		t.Fatalf("unassign and reopen: %d %s", st, raw)
	}
}
