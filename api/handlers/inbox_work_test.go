package handlers

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// Working a shared inbox: each member's own unread count, claiming and
// assigning, resolving and reopening, who replied, and the numbers each
// person may send from.
func TestInboxWork(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.Extension{}, &models.User{}, &models.Destination{}, &models.SMSNumberAssignment{},
		&models.ChatThread{}, &models.ChatMessage{}, &models.ChatAttachment{}, &models.ChatThreadRead{}, &models.Contact{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	ann := models.Extension{TenantID: 1, Extension: "101", DirectoryFirstName: "Ann", DirectoryLastName: "Lee"}
	bob := models.Extension{TenantID: 1, Extension: "102"}
	cat := models.Extension{TenantID: 1, Extension: "103"}
	for _, e := range []*models.Extension{&ann, &bob, &cat} {
		db.Create(e)
	}
	front := models.Destination{TenantID: 1, DestinationNumber: "+15125550100", SMSEnabled: true, SMSMode: "shared", Enabled: true}
	mine := models.Destination{TenantID: 1, DestinationNumber: "+15125550101", SMSEnabled: true, SMSMode: "dedicated", Enabled: true}
	db.Create(&front)
	db.Create(&mine)
	db.Create(&models.SMSNumberAssignment{TenantID: 1, DestinationID: front.ID, ExtensionID: ann.ID, Enabled: true})
	db.Create(&models.SMSNumberAssignment{TenantID: 1, DestinationID: front.ID, ExtensionID: bob.ID, Enabled: true})
	db.Create(&models.SMSNumberAssignment{TenantID: 1, DestinationID: mine.ID, ExtensionID: ann.ID, Enabled: true, IsDefault: true})
	admin := models.User{TenantID: ptrUint(1), Username: "boss", Email: "boss@t.test", FirstName: "Pat", Role: models.RoleTenantAdmin}
	db.Create(&admin)

	th := models.ChatThread{TenantID: 1, Channel: models.ChannelSMS, LocalNumber: "+15125550100", RemoteNumber: "+15125559001", Status: "open"}
	db.Create(&th)
	for _, b := range []string{"hi", "anyone there?"} {
		db.Create(&models.ChatMessage{TenantID: 1, ThreadID: th.ID, SenderType: "contact", Body: b, Status: "delivered"})
	}
	db.Create(&models.ChatMessage{TenantID: 1, ThreadID: th.ID, SenderType: "user", SenderID: admin.ID, Body: "Yes, Pat here", Status: "sent"})

	h := &Handler{DB: db}
	as := func(ext uint, role models.UserRole, user uint) *fiber.App {
		app := fiber.New()
		app.Use(func(c *fiber.Ctx) error {
			cl := &middleware.Claims{UserID: user}
			if ext != 0 {
				e := ext
				cl.ExtensionID = &e
			}
			c.Locals("claims", cl)
			c.Locals("user_id", user)
			c.Locals("role", role)
			c.Locals("tenant_id", uint(1))
			return c.Next()
		})
		app.Get("/conversations", h.ListConversations)
		app.Get("/conversations/:id", h.GetConversation)
		app.Put("/conversations/:id/assign", h.AssignConversation)
		app.Put("/conversations/:id/status", h.SetConversationStatus)
		app.Post("/conversations/:id/unread", h.MarkConversationUnread)
		app.Get("/my-numbers", h.SendableNumbers)
		return app
	}
	annApp, bobApp, catApp := as(ann.ID, models.RoleUser, 0), as(bob.ID, models.RoleUser, 0), as(cat.ID, models.RoleUser, 0)
	adminApp := as(0, models.RoleTenantAdmin, admin.ID)

	list := func(app *fiber.App, q string) []inboxThread {
		st, raw := doJSON(t, app, "GET", "/conversations"+q, "")
		var out []inboxThread
		if st != 200 || json.Unmarshal(raw, &out) != nil {
			t.Fatalf("list %s: %d %s", q, st, raw)
		}
		return out
	}
	path := fmt.Sprintf("/conversations/%d", th.ID)

	// Unread is each person's own.
	if l := list(annApp, ""); len(l) != 1 || l[0].Unread != 2 || l[0].LastMessage != "Yes, Pat here" || !l[0].Shared {
		t.Fatalf("ann before: %+v", l)
	}
	st, raw := doJSON(t, annApp, "GET", path, "")
	var detail struct {
		Messages []inboxMessage `json:"messages"`
	}
	json.Unmarshal(raw, &detail)
	if st != 200 || len(detail.Messages) != 3 || detail.Messages[0].SenderName != "+15125559001" || detail.Messages[2].SenderName != "Pat" ||
		detail.Messages[2].Direction != "outbound" {
		t.Fatalf("detail: %d %+v", st, detail.Messages)
	}
	if l := list(annApp, ""); l[0].Unread != 0 {
		t.Fatalf("ann after reading: %d", l[0].Unread)
	}
	if l := list(bobApp, ""); l[0].Unread != 2 {
		t.Fatalf("bob: %d", l[0].Unread)
	}
	// A note from CallSign is neither the preview nor unread.
	db.Create(&models.ChatMessage{TenantID: 1, ThreadID: th.ID, SenderType: "system", Body: "That was a group text", Status: "delivered"})
	if l := list(bobApp, ""); l[0].Unread != 2 || l[0].LastMessage != "Yes, Pat here" {
		t.Fatalf("with a note: %+v", l[0])
	}
	_, raw = doJSON(t, bobApp, "GET", path, "")
	if !jsonHas(raw, `"direction":"note"`) {
		t.Fatalf("note direction: %s", raw)
	}
	doJSON(t, annApp, "POST", path+"/unread", fmt.Sprintf(`{"message_id":%d}`, detail.Messages[1].ID))
	if l := list(annApp, ""); l[0].Unread != 1 {
		t.Fatalf("ann marked unread: %d", l[0].Unread)
	}

	// Claiming.
	if st, raw := doJSON(t, catApp, "PUT", path+"/assign", fmt.Sprintf(`{"extension_id":%d}`, cat.ID)); st != 404 {
		t.Fatalf("not a member: %d %s", st, raw)
	}
	if st, raw := doJSON(t, bobApp, "PUT", path+"/assign", fmt.Sprintf(`{"extension_id":%d}`, ann.ID)); st != 403 {
		t.Fatalf("member assigning someone else: %d %s", st, raw)
	}
	st, raw = doJSON(t, annApp, "PUT", path+"/assign", fmt.Sprintf(`{"extension_id":%d}`, ann.ID))
	var view inboxThread
	json.Unmarshal(raw, &view)
	if st != 200 || view.AssignedTo == nil || *view.AssignedTo != ann.ID || view.AssignedName != "101 · Ann Lee" {
		t.Fatalf("claim: %d %s", st, raw)
	}
	if st, _ := doJSON(t, bobApp, "PUT", path+"/assign", fmt.Sprintf(`{"extension_id":%d}`, bob.ID)); st != 409 {
		t.Fatalf("taking someone's: %d", st)
	}
	if st, _ := doJSON(t, bobApp, "PUT", path+"/assign", `{"extension_id":null}`); st != 403 {
		t.Fatalf("letting go of someone's: %d", st)
	}
	if l := list(bobApp, "?assigned=me"); len(l) != 0 {
		t.Fatalf("bob's: %+v", l)
	}
	if l := list(annApp, "?assigned=me"); len(l) != 1 {
		t.Fatalf("ann's: %+v", l)
	}
	if l := list(bobApp, "?assigned=none"); len(l) != 0 {
		t.Fatalf("claimed still unclaimed: %+v", l)
	}
	if l := list(bobApp, ""); len(l) != 1 || l[0].AssignedName == "" {
		t.Fatalf("claimed threads stay visible to members: %+v", l)
	}
	if st, _ := doJSON(t, adminApp, "PUT", path+"/assign", fmt.Sprintf(`{"extension_id":%d}`, cat.ID)); st != 400 {
		t.Fatalf("admin assigning a non-member: %d", st)
	}
	if st, _ := doJSON(t, adminApp, "PUT", path+"/assign", fmt.Sprintf(`{"extension_id":%d}`, bob.ID)); st != 200 {
		t.Fatalf("admin handing over: %d", st)
	}
	if st, _ := doJSON(t, bobApp, "PUT", path+"/assign", `{"extension_id":null}`); st != 200 {
		t.Fatalf("letting go of your own: %d", st)
	}

	// Resolve and reopen.
	if st, raw := doJSON(t, bobApp, "PUT", path+"/status", `{"status":"resolved"}`); st != 200 || !jsonHas(raw, `"status":"resolved"`) {
		t.Fatalf("resolve: %d %s", st, raw)
	}
	if l := list(bobApp, "?status=open"); len(l) != 0 {
		t.Fatalf("open after resolving: %+v", l)
	}
	if st, _ := doJSON(t, bobApp, "PUT", path+"/status", `{"status":"closed"}`); st != 400 {
		t.Fatalf("unknown status: %d", st)
	}
	if st, raw := doJSON(t, bobApp, "PUT", path+"/status", `{"status":"open"}`); st != 200 || !jsonHas(raw, `"resolved_at":null`) {
		t.Fatalf("reopen: %d %s", st, raw)
	}

	// Numbers to send from: the personal default first.
	st, raw = doJSON(t, annApp, "GET", "/my-numbers", "")
	var me struct {
		Data        []map[string]interface{} `json:"data"`
		ExtensionID uint                     `json:"extension_id"`
		Admin       bool                     `json:"admin"`
	}
	json.Unmarshal(raw, &me)
	nums := me.Data
	if st != 200 || len(nums) != 2 || nums[0]["number"] != "+15125550101" || nums[0]["default"] != true || nums[0]["shared"] != false ||
		me.ExtensionID != ann.ID || me.Admin {
		t.Fatalf("ann's numbers: %s", raw)
	}
	_, raw = doJSON(t, catApp, "GET", "/my-numbers", "")
	if !jsonHas(raw, `"data":[]`) {
		t.Fatalf("cat's numbers: %s", raw)
	}
	if _, raw = doJSON(t, adminApp, "GET", "/my-numbers", ""); !jsonHas(raw, `"admin":true`) || !jsonHas(raw, `"extension_id":null`) {
		t.Fatalf("admin: %s", raw)
	}

	// An admin with an extension can claim as it.
	adminExt := models.User{TenantID: ptrUint(1), Username: "lead", Email: "lead@t.test", Role: models.RoleTenantAdmin, ExtensionID: &bob.ID}
	if err := db.Create(&adminExt).Error; err != nil {
		t.Fatal(err)
	}
	lead := as(0, models.RoleTenantAdmin, adminExt.ID)
	if st, raw := doJSON(t, lead, "PUT", path+"/assign", fmt.Sprintf(`{"extension_id":%d}`, bob.ID)); st != 200 {
		t.Fatalf("admin claiming as their extension: %d %s", st, raw)
	}
	if l := list(lead, "?assigned=me"); len(l) != 1 {
		t.Fatalf("lead's: %+v", l)
	}
}

func jsonHas(raw []byte, s string) bool { return strings.Contains(string(raw), s) }
