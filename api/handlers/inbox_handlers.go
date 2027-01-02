package handlers

import (
	"net/http"
	"strings"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/messaging"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Working a shared inbox (docs/SHARED_INBOX_DESIGN.md §2.3): each person
// has their own unread count; a thread can be claimed by a member or
// assigned by an admin, and resolved and reopened. Claiming only marks
// who has it: every member still sees it.

// inboxReader is who is reading: their extension, or for an admin with
// none, their user.
func (h *Handler) inboxReader(c *fiber.Ctx) (string, uint) {
	if ext := h.inboxViewer(c).ExtensionID; ext != 0 {
		return "extension", ext
	}
	return "user", middleware.GetUserID(c)
}

// unreadCounts counts, per thread, the outside person's messages after
// the reader's last read one.
func (h *Handler) unreadCounts(c *fiber.Ctx, tenantID uint, threadIDs []uint) map[uint]int {
	out := map[uint]int{}
	if len(threadIDs) == 0 {
		return out
	}
	var rows []struct {
		ThreadID uint
		N        int
	}
	h.unreadIn(c, tenantID, threadIDs).Select("m.thread_id AS thread_id, COUNT(*) AS n").
		Group("m.thread_id").Scan(&rows)
	for _, r := range rows {
		out[r.ThreadID] = r.N
	}
	return out
}

// unreadIn selects the messages unreadCounts counts, m, in threads: their
// ids or a query for them.
func (h *Handler) unreadIn(c *fiber.Ctx, tenantID uint, threads interface{}) *gorm.DB {
	typ, id := h.inboxReader(c)
	q := h.DB.Table("chat_messages AS m").
		Joins("LEFT JOIN chat_thread_reads r ON r.thread_id = m.thread_id AND r.reader_type = ? AND r.reader_id = ?", typ, id).
		Where("m.tenant_id = ? AND m.thread_id IN (?) AND m.sender_type = ? AND m.deleted_at IS NULL AND m.id > COALESCE(r.last_read_id, 0)",
			tenantID, threads, "contact")
	if id == 0 {
		q = q.Where("1 = 0")
	}
	return q
}

// markRead records that the reader has seen a thread up to a message.
func (h *Handler) markRead(c *fiber.Ctx, t *models.ChatThread, lastID uint) {
	typ, id := h.inboxReader(c)
	if id == 0 || lastID == 0 {
		return
	}
	row := models.ChatThreadRead{TenantID: t.TenantID, ThreadID: t.ID, ReaderType: typ, ReaderID: id, LastReadID: lastID}
	h.DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "thread_id"}, {Name: "reader_type"}, {Name: "reader_id"}},
		DoUpdates: clause.Assignments(map[string]interface{}{"last_read_id": gorm.Expr("CASE WHEN chat_thread_reads.last_read_id > ? THEN chat_thread_reads.last_read_id ELSE ? END", lastID, lastID), "updated_at": time.Now()}),
	}).Create(&row)
}

// MarkConversationUnread makes a thread unread again for the reader, from
// a message on. POST /api/messaging/conversations/:id/unread {message_id}
func (h *Handler) MarkConversationUnread(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	t, ok := h.textThreadFor(c, tenantID, c.Params("id"))
	if !ok {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Conversation not found"})
	}
	var in struct {
		MessageID uint `json:"message_id"`
	}
	c.BodyParser(&in)
	typ, id := h.inboxReader(c)
	last := uint(0)
	if in.MessageID > 0 {
		last = in.MessageID - 1
	}
	h.DB.Where("thread_id = ? AND reader_type = ? AND reader_id = ?", t.ID, typ, id).Delete(&models.ChatThreadRead{})
	if last > 0 {
		h.DB.Create(&models.ChatThreadRead{TenantID: tenantID, ThreadID: t.ID, ReaderType: typ, ReaderID: id, LastReadID: last})
	}
	return c.SendStatus(http.StatusNoContent)
}

// AssignConversation gives a thread to someone, or takes it back.
// Members may claim an unclaimed thread or let go of their own; admins
// assign it to any member of the number. PUT
// /api/messaging/conversations/:id/assign {extension_id} (null: nobody)
func (h *Handler) AssignConversation(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	t, ok := h.textThreadFor(c, tenantID, c.Params("id"))
	if !ok {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Conversation not found"})
	}
	var in struct {
		ExtensionID *uint `json:"extension_id"`
	}
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	v := h.inboxViewer(c)
	if in.ExtensionID != nil && *in.ExtensionID == 0 {
		in.ExtensionID = nil
	}
	if !v.Admin {
		switch {
		case in.ExtensionID != nil && *in.ExtensionID != v.ExtensionID:
			return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "Only admins assign conversations to someone else"})
		case in.ExtensionID != nil && t.AssignedTo != nil && *t.AssignedTo != v.ExtensionID:
			return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "Someone else has this conversation: ask them or an admin to hand it over", "assigned_to": *t.AssignedTo})
		case in.ExtensionID == nil && t.AssignedTo != nil && *t.AssignedTo != v.ExtensionID:
			return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "Only the person who has it, or an admin, can let it go"})
		}
	}
	if in.ExtensionID != nil {
		var ext models.Extension
		if h.DB.Where("id = ? AND tenant_id = ?", *in.ExtensionID, tenantID).First(&ext).Error != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Choose one of your extensions"})
		}
		if !messaging.CanSee(h.DB, messaging.Viewer{ExtensionID: ext.ID}, tenantID, t.LocalNumber) {
			_, members := messaging.NumberAudience(h.DB, tenantID, t.LocalNumber)
			if len(members) > 0 { // a number with no members: admins only, any extension may be given it
				return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "That extension isn't a member of this number"})
			}
		}
	}
	h.DB.Model(t).Update("assigned_to", in.ExtensionID)
	t.AssignedTo = in.ExtensionID
	h.notifyThread(t, "assigned", map[string]interface{}{"thread_id": t.ID, "assigned_to": in.ExtensionID})
	return c.JSON(h.inboxView(c, t))
}

// SetConversationStatus resolves a thread or reopens it. A new text from
// the person reopens it too. PUT /api/messaging/conversations/:id/status
// {status: open|resolved}
func (h *Handler) SetConversationStatus(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	t, ok := h.textThreadFor(c, tenantID, c.Params("id"))
	if !ok {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Conversation not found"})
	}
	var in struct {
		Status string `json:"status"`
	}
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	updates := map[string]interface{}{}
	switch in.Status {
	case "resolved":
		now := time.Now()
		updates["status"], updates["resolved_at"] = "resolved", &now
	case "open":
		updates["status"], updates["resolved_at"] = "open", nil
	default:
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "status is open or resolved"})
	}
	h.DB.Model(t).Updates(updates)
	h.DB.First(t, t.ID)
	h.notifyThread(t, "status", map[string]interface{}{"thread_id": t.ID, "status": t.Status})
	return c.JSON(h.inboxView(c, t))
}

// SendableNumbers lists the texting numbers the viewer may send from (to
// start a conversation), default first, and who the viewer is to the
// inbox: their extension (for claiming) and whether they're an admin.
// GET /api/messaging/my-numbers
func (h *Handler) SendableNumbers(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	v := h.inboxViewer(c)
	var dests []models.Destination
	q := h.DB.Where("tenant_id = ? AND sms_enabled = ? AND sms_mode IN ?", tenantID, true, []string{"shared", "dedicated"})
	if !v.Admin {
		_, numbers := messaging.VisibleNumbers(h.DB, v, tenantID)
		if len(numbers) == 0 {
			return c.JSON(fiber.Map{"data": []fiber.Map{}, "extension_id": nilIfZero(v.ExtensionID), "admin": false})
		}
		q = q.Where("destination_number IN ?", numbers)
	}
	q.Order("destination_number").Find(&dests)
	defaults := map[uint]bool{}
	if v.ExtensionID != 0 {
		var ids []uint
		h.DB.Model(&models.SMSNumberAssignment{}).Where("tenant_id = ? AND extension_id = ? AND is_default = ?", tenantID, v.ExtensionID, true).Pluck("destination_id", &ids)
		for _, id := range ids {
			defaults[id] = true
		}
	}
	out := make([]fiber.Map, 0, len(dests))
	for _, d := range dests {
		row := fiber.Map{"id": d.ID, "number": d.DestinationNumber, "description": d.Description, "shared": d.SMSMode != "dedicated", "default": defaults[d.ID]}
		if defaults[d.ID] {
			out = append([]fiber.Map{row}, out...)
		} else {
			out = append(out, row)
		}
	}
	return c.JSON(fiber.Map{"data": out, "extension_id": nilIfZero(v.ExtensionID), "admin": v.Admin})
}

func nilIfZero(n uint) interface{} {
	if n == 0 {
		return nil
	}
	return n
}

// inboxView is one thread as the inbox lists it, for the viewer.
func (h *Handler) inboxView(c *fiber.Ctx, t *models.ChatThread) inboxThread {
	views := h.inboxViews(c, t.TenantID, []models.ChatThread{*t})
	return views[0]
}

// inboxViews adds to each thread what the list shows: whether its number
// is shared, the latest message, the viewer's unread count and who has
// it.
func (h *Handler) inboxViews(c *fiber.Ctx, tenantID uint, threads []models.ChatThread) []inboxThread {
	ids := make([]uint, len(threads))
	var assignees []uint
	for i, t := range threads {
		ids[i] = t.ID
		if t.AssignedTo != nil {
			assignees = append(assignees, *t.AssignedTo)
		}
	}
	latest := map[uint]string{}
	if len(ids) > 0 {
		var msgs []models.ChatMessage
		h.DB.Where("id IN (?)", h.DB.Model(&models.ChatMessage{}).Select("MAX(id)").Where("thread_id IN ? AND sender_type <> ?", ids, "system").Group("thread_id")).Find(&msgs)
		for _, m := range msgs {
			latest[m.ThreadID] = m.Body
			if m.Body == "" && m.ContentType != "text" {
				latest[m.ThreadID] = "Attachment"
			}
		}
	}
	personal := map[string]bool{}
	var dests []models.Destination
	h.DB.Select("destination_number", "sms_mode").Where("tenant_id = ? AND sms_mode = ?", tenantID, "dedicated").Find(&dests)
	for _, d := range dests {
		for _, f := range messaging.NumberCandidates(d.DestinationNumber) {
			personal[f] = true
		}
	}
	names := h.extensionNames(tenantID, assignees)
	unread := h.unreadCounts(c, tenantID, ids)
	contact := h.contactNames(c, tenantID)
	out := make([]inboxThread, len(threads))
	for i, t := range threads {
		out[i] = inboxThread{ChatThread: t, Shared: !personal[t.LocalNumber], LastMessage: latest[t.ID], Unread: unread[t.ID], ContactName: contact(t.RemoteNumber)}
		if t.AssignedTo != nil {
			out[i].AssignedName = names[*t.AssignedTo]
		}
	}
	return out
}

// contactNames names the numbers in the contacts the viewer has: the shared
// ones, and their own.
func (h *Handler) contactNames(c *fiber.Ctx, tenantID uint) func(string) string {
	var ext *models.Extension
	if id := h.inboxViewer(c).ExtensionID; id != 0 {
		var e models.Extension
		if h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&e).Error == nil {
			ext = &e
		}
	}
	names, err := models.ContactNames(h.DB, tenantID, ext)
	if err != nil {
		h.logError("MESSAGING", "Contact names: "+err.Error(), nil)
		return func(string) string { return "" }
	}
	return names
}

// extensionNames: "101 · Ann Lee" for each extension.
func (h *Handler) extensionNames(tenantID uint, ids []uint) map[uint]string {
	out := map[uint]string{}
	if len(ids) == 0 {
		return out
	}
	var exts []models.Extension
	h.DB.Select("id", "extension", "effective_caller_id_name", "directory_first_name", "directory_last_name").
		Where("tenant_id = ? AND id IN ?", tenantID, ids).Find(&exts)
	for _, e := range exts {
		name := strings.TrimSpace(e.DirectoryFirstName + " " + e.DirectoryLastName)
		if name == "" {
			name = e.EffectiveCallerIDName
		}
		if name == "" || name == e.Extension {
			out[e.ID] = e.Extension
		} else {
			out[e.ID] = e.Extension + " · " + name
		}
	}
	return out
}

// senderNames fills in who sent each message: the member or admin who
// replied, or the outside person.
func (h *Handler) senderNames(tenantID uint, t *models.ChatThread, msgs []models.ChatMessage) {
	var exts, users, contacts, keys []uint
	for _, m := range msgs {
		switch m.SenderType {
		case "api_key":
			keys = append(keys, m.SenderID)
		case "extension":
			exts = append(exts, m.SenderID)
		case "user":
			users = append(users, m.SenderID)
		case "contact":
			if m.SenderID != 0 {
				contacts = append(contacts, m.SenderID)
			}
		}
	}
	extNames := h.extensionNames(tenantID, exts)
	userNames := map[uint]string{}
	if len(users) > 0 {
		var us []models.User
		h.DB.Select("id", "username", "first_name", "last_name").Where("id IN ?", users).Find(&us)
		for _, u := range us {
			if n := strings.TrimSpace(u.FirstName + " " + u.LastName); n != "" {
				userNames[u.ID] = n
			} else {
				userNames[u.ID] = u.Username
			}
		}
	}
	keyNames := map[uint]string{}
	if len(keys) > 0 {
		var ks []models.APIKey
		h.DB.Select("id", "name").Where("tenant_id = ? AND id IN ?", tenantID, keys).Find(&ks)
		for _, k := range ks {
			keyNames[k.ID] = k.Name
		}
	}
	contactNames := map[uint]string{}
	if len(contacts) > 0 {
		var cs []models.Contact
		h.DB.Where("tenant_id = ? AND id IN ?", tenantID, contacts).Find(&cs)
		for i := range cs {
			contactNames[cs[i].ID] = cs[i].FullName()
		}
	}
	for i := range msgs {
		m := &msgs[i]
		switch m.SenderType {
		case models.SenderMissedCall:
			m.SenderName = "Missed-call text"
		case "extension":
			m.SenderName = extNames[m.SenderID]
		case "user":
			m.SenderName = userNames[m.SenderID]
		case "api_key":
			m.SenderName = keyNames[m.SenderID]
		case "contact":
			m.SenderName = contactNames[m.SenderID]
			if m.SenderName == "" {
				m.SenderName = t.RemoteNumber
			}
		}
	}
}

// notifyThread sends a live update about a thread to whoever may see it.
func (h *Handler) notifyThread(t *models.ChatThread, kind string, data map[string]interface{}) {
	if h.MsgManager != nil {
		h.MsgManager.NotifyInbox(t.TenantID, t.LocalNumber, kind, data)
	}
}
