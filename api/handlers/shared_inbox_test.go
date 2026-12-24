package handlers

import (
	"encoding/json"
	"fmt"
	"testing"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// Shared numbers are worked by their members (and admins); a personal
// number has one owner. Members see only their numbers' threads.
func TestSharedInboxMembers(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.Extension{}, &models.User{}, &models.Destination{}, &models.SMSNumberAssignment{},
		&models.ChatThread{}, &models.ChatMessage{}, &models.ChatAttachment{}, &models.Conversation{}, &models.Message{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	a, b, other := models.Extension{TenantID: 1, Extension: "101"}, models.Extension{TenantID: 1, Extension: "102"}, models.Extension{TenantID: 2, Extension: "201"}
	db.Create(&a)
	db.Create(&b)
	db.Create(&other)
	front := models.Destination{TenantID: 1, DestinationNumber: "+15125550100", SMSEnabled: true, SMSMode: "shared", Enabled: true}
	mine := models.Destination{TenantID: 1, DestinationNumber: "+15125550101", SMSEnabled: true, SMSMode: "dedicated", Enabled: true}
	db.Create(&front)
	db.Create(&mine)

	h := &Handler{DB: db}
	sh := NewSMSNumberHandler(db)
	admin := tenantApp(1)
	admin.Post("/numbers/:id/assignments", sh.AssignNumber)
	admin.Put("/numbers/:id/sms", sh.ConfigureSMSNumber)
	admin.Post("/threads", h.CreateChatThread)
	assign := func(dest models.Destination, ext uint) (int, []byte) {
		return doJSON(t, admin, "POST", fmt.Sprintf("/numbers/%d/assignments", dest.ID), fmt.Sprintf(`{"extension_id":%d}`, ext))
	}
	if st, raw := assign(front, other.ID); st != 400 {
		t.Fatalf("another tenant's extension: %d %s", st, raw)
	}
	for _, e := range []uint{a.ID, b.ID} {
		if st, raw := assign(front, e); st != 201 {
			t.Fatalf("member: %d %s", st, raw)
		}
	}
	if st, raw := assign(mine, a.ID); st != 201 {
		t.Fatalf("owner: %d %s", st, raw)
	}
	if st, raw := assign(mine, b.ID); st != 409 {
		t.Fatalf("second owner: %d %s", st, raw)
	}
	if st, raw := doJSON(t, admin, "PUT", fmt.Sprintf("/numbers/%d/sms", front.ID), `{"sms_mode":"dedicated"}`); st != 409 {
		t.Fatalf("personal with two members: %d %s", st, raw)
	}
	if st, raw := doJSON(t, admin, "POST", "/threads", `{"channel":"sms","local_number":"+15125550100","remote_number":"+1555"}`); st != 400 {
		t.Fatalf("texting thread made by hand: %d %s", st, raw)
	}

	// Threads: one on the shared number, one on a number with no members.
	alone := models.Destination{TenantID: 1, DestinationNumber: "+15125550102", SMSEnabled: true, SMSMode: "shared", Enabled: true}
	db.Create(&alone)
	t1 := models.ChatThread{TenantID: 1, Channel: models.ChannelSMS, LocalNumber: "+15125550100", RemoteNumber: "+15125559001", IsGroupSMS: true, Status: "open"}
	t2 := models.ChatThread{TenantID: 1, Channel: models.ChannelSMS, LocalNumber: "+15125550102", RemoteNumber: "+15125559002", IsGroupSMS: true, Status: "open"}
	db.Create(&t1)
	db.Create(&t2)
	db.Create(&models.ChatThread{TenantID: 1, Channel: models.ChannelSMS, LocalNumber: "+15125550101", RemoteNumber: "+15125559003", Status: "open"})

	as := func(ext uint) *fiber.App {
		app := fiber.New()
		app.Use(func(c *fiber.Ctx) error {
			c.Locals("claims", &middleware.Claims{UserID: 9, ExtensionID: &ext})
			c.Locals("role", models.RoleUser)
			c.Locals("tenant_id", uint(1))
			return c.Next()
		})
		app.Get("/threads", h.ListChatThreads)
		app.Get("/threads/:id", h.GetChatThread)
		app.Get("/conversations", h.ListConversations)
		return app
	}
	count := func(app *fiber.App, path string) int {
		st, raw := doJSON(t, app, "GET", path, "")
		var rows []json.RawMessage
		if st != 200 || json.Unmarshal(raw, &rows) != nil {
			t.Fatalf("%s: %d %s", path, st, raw)
		}
		return len(rows)
	}
	if n := count(as(b.ID), "/threads"); n != 1 {
		t.Fatalf("member sees %d threads, want 1", n)
	}
	if st, _ := doJSON(t, as(b.ID), "GET", fmt.Sprintf("/threads/%d", t2.ID), ""); st != 404 {
		t.Fatalf("a member opened another number's thread: %d", st)
	}
	// The texting inbox: the shared number's thread, and a personal
	// number's only for its owner.
	if n := count(as(b.ID), "/conversations"); n != 1 {
		t.Fatalf("member: %d", n)
	}
	if n := count(as(a.ID), "/conversations"); n != 2 {
		t.Fatalf("the owner's personal number: %d", n)
	}
	admin.Get("/threads", h.ListChatThreads)
	if n := count(admin, "/threads"); n != 3 {
		t.Fatalf("admins see every number: %d", n)
	}
}

// Live inbox updates go to the tenant's admins and the number's members.
func TestInboxAudience(t *testing.T) {
	mk := func(role models.UserRole, tenant, ext uint) *NotificationClient {
		return &NotificationClient{authenticated: true, role: string(role), tenantID: tenant, extensionID: ext}
	}
	members := []uint{5, 6}
	for _, c := range []struct {
		cl   *NotificationClient
		want bool
	}{
		{mk(models.RoleTenantAdmin, 1, 0), true},
		{mk(models.RoleUser, 1, 5), true},
		{mk(models.RoleUser, 1, 7), false},
		{mk(models.RoleUser, 1, 0), false},
		{mk(models.RoleUser, 2, 5), false},
		{mk(models.RoleTenantAdmin, 2, 0), false},
		{&NotificationClient{role: string(models.RoleTenantAdmin), tenantID: 1}, false}, // not signed in
	} {
		if inboxAudience(c.cl, 1, members) != c.want {
			t.Errorf("%+v: want %v", c.cl, c.want)
		}
	}
}
