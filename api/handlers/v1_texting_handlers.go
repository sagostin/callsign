package handlers

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/messaging"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Texting in the public API: the tenant's texting threads (one per
// outside person and number, shared or personal), their messages and
// attachments, and sending. Keys are tenant-wide, so no member check
// applies; a key limited to some extensions or fax boxes is refused.

// V1Thread is a texting thread in the public API.
type V1Thread struct {
	ID            string     `json:"id"`
	Number        string     `json:"number"`      // the tenant's number
	Shared        bool       `json:"shared"`      // a shared inbox, not a personal number
	Remote        string     `json:"remote"`      // the outside person
	Status        string     `json:"status"`      // open, resolved
	AssignedTo    *string    `json:"assigned_to"` // extension number that has it
	LastMessageAt *time.Time `json:"last_message_at"`
	ResolvedAt    *time.Time `json:"resolved_at"`
	CreatedAt     time.Time  `json:"created_at"`
}

// V1TextMessage is one text in a thread.
type V1TextMessage struct {
	ID          string             `json:"id"`
	ThreadID    string             `json:"thread_id"`
	Direction   string             `json:"direction"` // inbound, outbound, note (from CallSign: not sent)
	From        string             `json:"from"`
	To          string             `json:"to"`
	Text        string             `json:"text"`
	Status      string             `json:"status"`
	Error       string             `json:"error,omitempty"`
	Sender      V1Sender           `json:"sender"`
	Attachments []V1TextAttachment `json:"attachments"`
	CreatedAt   time.Time          `json:"created_at"`
}

// V1Sender says who wrote a text: the outside person (contact), a member
// (extension, with its number), an admin (user), or an API key.
type V1Sender struct {
	Type      string `json:"type"`
	Name      string `json:"name,omitempty"`
	Extension string `json:"extension,omitempty"`
}

// V1TextAttachment is a picture or file sent with a text.
type V1TextAttachment struct {
	ID          string `json:"id"`
	ContentType string `json:"content_type"`
	FileName    string `json:"file_name"`
	Size        int64  `json:"size"`
}

func v1ThreadID(t *models.ChatThread) string { return messaging.ThreadRef(t.UUID.String()) }

// v1TextingKey refuses keys with extension or fax box limits: threads
// aren't filtered by those, so they'd see too much.
func v1TextingKey(c *fiber.Ctx) error {
	k := middleware.GetAPIKey(c)
	if k == nil || len(k.Constraints) == 0 {
		return nil
	}
	var cons models.APIKeyConstraints
	if json.Unmarshal(k.Constraints, &cons) != nil || len(cons.FaxBoxes) > 0 || (cons.Extensions != nil && len(cons.Extensions.Tags) > 0) {
		return problem(c, http.StatusForbidden, "out_of_scope", "A key limited to some extensions or fax boxes can't use texting: use a key without those limits")
	}
	return nil
}

// V1RequireTexting runs before every texting route.
func (h *Handler) V1RequireTexting(c *fiber.Ctx) error {
	if err := v1TextingKey(c); err != nil {
		return done(err)
	}
	return c.Next()
}

// v1Thread finds one of the tenant's texting threads by its public id.
func (h *Handler) v1Thread(c *fiber.Ctx, id string) (*models.ChatThread, error) {
	u, err := uuid.Parse(strings.TrimPrefix(id, "thr_"))
	var t models.ChatThread
	if err != nil || h.DB.Where("uuid = ? AND tenant_id = ? AND channel = ?", u, middleware.GetTenantID(c), models.ChannelSMS).First(&t).Error != nil {
		return nil, problem(c, http.StatusNotFound, "not_found", "No such thread")
	}
	return &t, nil
}

func (h *Handler) v1Threads(tenantID uint, ts []models.ChatThread) []V1Thread {
	var assigned []uint
	numbers := map[string]bool{}
	for _, t := range ts {
		if t.AssignedTo != nil {
			assigned = append(assigned, *t.AssignedTo)
		}
		numbers[t.LocalNumber] = true
	}
	extNumbers := map[uint]string{}
	if len(assigned) > 0 {
		var exts []models.Extension
		h.DB.Select("id", "extension").Where("tenant_id = ? AND id IN ?", tenantID, assigned).Find(&exts)
		for _, e := range exts {
			extNumbers[e.ID] = e.Extension
		}
	}
	shared := map[string]bool{}
	if len(numbers) > 0 {
		list := make([]string, 0, len(numbers))
		for n := range numbers {
			list = append(list, n)
		}
		var dests []models.Destination
		h.DB.Select("destination_number", "sms_mode").Where("tenant_id = ? AND destination_number IN ?", tenantID, list).Find(&dests)
		for _, d := range dests {
			shared[d.DestinationNumber] = d.SMSMode != "dedicated"
		}
	}
	out := make([]V1Thread, 0, len(ts))
	for i := range ts {
		t := &ts[i]
		v := V1Thread{ID: v1ThreadID(t), Number: t.LocalNumber, Shared: shared[t.LocalNumber], Remote: t.RemoteNumber, Status: t.Status,
			LastMessageAt: utcPtr(t.LastMessageAt), ResolvedAt: utcPtr(t.ResolvedAt), CreatedAt: t.CreatedAt.UTC()}
		if v.Status == "" || v.Status == "closed" {
			v.Status = map[bool]string{true: "resolved", false: "open"}[v.Status == "closed"]
		}
		if t.AssignedTo != nil {
			if n, ok := extNumbers[*t.AssignedTo]; ok {
				v.AssignedTo = &n
			}
		}
		out = append(out, v)
	}
	return out
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

func (h *Handler) v1Messages(tenantID uint, t *models.ChatThread, msgs []models.ChatMessage) []V1TextMessage {
	h.senderNames(tenantID, t, msgs)
	var exts []uint
	for _, m := range msgs {
		if m.SenderType == "extension" {
			exts = append(exts, m.SenderID)
		}
	}
	extNumbers := map[uint]string{}
	if len(exts) > 0 {
		var es []models.Extension
		h.DB.Select("id", "extension").Where("tenant_id = ? AND id IN ?", tenantID, exts).Find(&es)
		for _, e := range es {
			extNumbers[e.ID] = e.Extension
		}
	}
	out := make([]V1TextMessage, 0, len(msgs))
	for _, m := range msgs {
		v := V1TextMessage{ID: "msg_" + m.UUID.String(), ThreadID: v1ThreadID(t), Text: m.Body, Status: m.Status, Error: m.FailedReason,
			Sender: V1Sender{Type: m.SenderType, Name: m.SenderName, Extension: extNumbers[m.SenderID]}, CreatedAt: m.CreatedAt.UTC(),
			Attachments: []V1TextAttachment{}}
		if m.SenderType != "extension" {
			v.Sender.Extension = ""
		}
		if m.SenderType == "contact" {
			v.Direction, v.From, v.To, v.Status = "inbound", t.RemoteNumber, t.LocalNumber, "received"
		} else if m.SenderType == "system" {
			v.Direction, v.From, v.To = "note", "", ""
		} else {
			v.Direction, v.From, v.To = "outbound", t.LocalNumber, t.RemoteNumber
		}
		for _, a := range m.Attachments {
			v.Attachments = append(v.Attachments, V1TextAttachment{ID: "att_" + strconv.FormatUint(uint64(a.ID), 10), ContentType: a.ContentType, FileName: a.FileName, Size: a.FileSize})
		}
		out = append(out, v)
	}
	return out
}

// V1ListThreads lists texting threads, newest first. Filters:
// status (open, resolved), number (the tenant's), remote, since (RFC
// 3339, by last message); paging: limit and cursor.
// GET /api/v1/threads
func (h *Handler) V1ListThreads(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	q := h.DB.Model(&models.ChatThread{}).Where("tenant_id = ? AND channel = ?", tenantID, models.ChannelSMS)
	switch st := c.Query("status"); st {
	case "":
	case "open":
		q = q.Where("status NOT IN ?", []string{"resolved", "closed"})
	case "resolved":
		q = q.Where("status IN ?", []string{"resolved", "closed"})
	default:
		return middleware.Problem(c, 400, "invalid_parameter", "status must be open or resolved")
	}
	for param, col := range map[string]string{"number": "local_number", "remote": "remote_number"} {
		if v := strings.TrimSpace(c.Query(param)); v != "" {
			q = q.Where(col+" = ?", messaging.E164(h.DB, tenantID, v))
		}
	}
	if s := c.Query("since"); s != "" {
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return middleware.Problem(c, 400, "invalid_parameter", "since must be an RFC 3339 time, such as 2026-12-01T00:00:00Z")
		}
		q = q.Where("last_message_at >= ?", t)
	}
	limit := c.QueryInt("limit", 25)
	if limit < 1 || limit > v1MaxLimit {
		return middleware.Problem(c, 400, "invalid_parameter", fmt.Sprintf("limit must be between 1 and %d", v1MaxLimit))
	}
	if cur := c.Query("cursor"); cur != "" {
		id, err := decodeKindCursor("thr", cur)
		if err != nil {
			return middleware.Problem(c, 400, "invalid_cursor", "The cursor isn't valid; start again without one")
		}
		q = q.Where("id < ?", id)
	}
	var ts []models.ChatThread
	if err := q.Order("id DESC").Limit(limit + 1).Find(&ts).Error; err != nil {
		return middleware.Problem(c, 500, "server_error", "The threads couldn't be read")
	}
	next := ""
	if len(ts) > limit {
		ts = ts[:limit]
		next = encodeKindCursor("thr", ts[limit-1].ID)
	}
	return c.JSON(fiber.Map{"data": h.v1Threads(tenantID, ts), "next_cursor": next})
}

// V1GetThread returns one thread. GET /api/v1/threads/:id
func (h *Handler) V1GetThread(c *fiber.Ctx) error {
	t, err := h.v1Thread(c, c.Params("id"))
	if err != nil {
		return done(err)
	}
	return c.JSON(h.v1Threads(t.TenantID, []models.ChatThread{*t})[0])
}

// V1UpdateThread resolves or reopens a thread, or gives it to an
// extension (a member of the number; "" for nobody).
// PATCH /api/v1/threads/:id {status, assigned_to}
func (h *Handler) V1UpdateThread(c *fiber.Ctx) error {
	t, err := h.v1Thread(c, c.Params("id"))
	if err != nil {
		return done(err)
	}
	var in struct {
		Status     *string `json:"status"`
		AssignedTo *string `json:"assigned_to"`
	}
	if err := json.Unmarshal(c.Body(), &in); err != nil {
		return middleware.Problem(c, 400, "invalid_body", "The body must be JSON")
	}
	updates := map[string]interface{}{}
	if in.Status != nil {
		switch *in.Status {
		case "resolved":
			now := time.Now()
			updates["status"], updates["resolved_at"] = "resolved", &now
		case "open":
			updates["status"], updates["resolved_at"] = "open", nil
		default:
			return middleware.Problem(c, 400, "invalid_parameter", "status must be open or resolved")
		}
	}
	if in.AssignedTo != nil {
		if n := strings.TrimSpace(*in.AssignedTo); n == "" {
			updates["assigned_to"] = nil
		} else {
			var ext models.Extension
			if h.DB.Where("tenant_id = ? AND extension = ?", t.TenantID, n).First(&ext).Error != nil {
				return middleware.Problem(c, 400, "invalid_parameter", "assigned_to must be one of the tenant's extensions")
			}
			_, members := messaging.NumberAudience(h.DB, t.TenantID, t.LocalNumber)
			if len(members) > 0 && !containsUint(members, ext.ID) {
				return middleware.Problem(c, 400, "not_a_member", "That extension isn't a member of this number")
			}
			updates["assigned_to"] = ext.ID
		}
	}
	if len(updates) == 0 {
		return middleware.Problem(c, 400, "invalid_body", "Give status, assigned_to or both")
	}
	if err := h.DB.Model(t).Updates(updates).Error; err != nil {
		return middleware.Problem(c, 500, "server_error", "The thread couldn't be changed")
	}
	h.DB.First(t, t.ID)
	if _, ok := updates["status"]; ok {
		h.notifyThread(t, "status", map[string]interface{}{"thread_id": t.ID, "status": t.Status})
	}
	if _, ok := updates["assigned_to"]; ok {
		h.notifyThread(t, "assigned", map[string]interface{}{"thread_id": t.ID, "assigned_to": t.AssignedTo})
	}
	return c.JSON(h.v1Threads(t.TenantID, []models.ChatThread{*t})[0])
}

// V1ListThreadMessages lists a thread's texts, newest first, in pages.
// GET /api/v1/threads/:id/messages
func (h *Handler) V1ListThreadMessages(c *fiber.Ctx) error {
	t, err := h.v1Thread(c, c.Params("id"))
	if err != nil {
		return done(err)
	}
	limit := c.QueryInt("limit", 25)
	if limit < 1 || limit > v1MaxLimit {
		return middleware.Problem(c, 400, "invalid_parameter", fmt.Sprintf("limit must be between 1 and %d", v1MaxLimit))
	}
	q := h.DB.Where("thread_id = ? AND tenant_id = ?", t.ID, t.TenantID)
	if cur := c.Query("cursor"); cur != "" {
		id, err := decodeKindCursor("msg", cur)
		if err != nil {
			return middleware.Problem(c, 400, "invalid_cursor", "The cursor isn't valid; start again without one")
		}
		q = q.Where("id < ?", id)
	}
	var msgs []models.ChatMessage
	if err := q.Preload("Attachments", func(db *gorm.DB) *gorm.DB { return db.Omit("data_base64") }).
		Order("id DESC").Limit(limit + 1).Find(&msgs).Error; err != nil {
		return middleware.Problem(c, 500, "server_error", "The messages couldn't be read")
	}
	next := ""
	if len(msgs) > limit {
		msgs = msgs[:limit]
		next = encodeKindCursor("msg", msgs[limit-1].ID)
	}
	return c.JSON(fiber.Map{"data": h.v1Messages(t.TenantID, t, msgs), "next_cursor": next})
}

// V1ThreadAttachment downloads a text's picture or file.
// GET /api/v1/threads/:id/attachments/:attachmentId
func (h *Handler) V1ThreadAttachment(c *fiber.Ctx) error {
	t, err := h.v1Thread(c, c.Params("id"))
	if err != nil {
		return done(err)
	}
	id, perr := strconv.ParseUint(strings.TrimPrefix(c.Params("attachmentId"), "att_"), 10, 64)
	var a models.ChatAttachment
	if perr != nil || h.DB.Joins("JOIN chat_messages ON chat_messages.id = chat_attachments.message_id").
		Where("chat_attachments.id = ? AND chat_attachments.tenant_id = ? AND chat_messages.thread_id = ?", id, t.TenantID, t.ID).
		First(&a).Error != nil {
		return middleware.Problem(c, 404, "not_found", "No such attachment")
	}
	return sendAttachment(c, &a)
}

// V1SendText sends a text: into a thread (thread_id), or from one of the
// tenant's texting numbers to a person (from, to), which starts or
// continues their thread. Text only; pictures come later.
// POST /api/v1/messages {thread_id | from, to; text}
func (h *Handler) V1SendText(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	var in struct {
		ThreadID string `json:"thread_id"`
		From     string `json:"from"`
		To       string `json:"to"`
		Text     string `json:"text"`
	}
	if err := json.Unmarshal(c.Body(), &in); err != nil {
		return middleware.Problem(c, 400, "invalid_body", "The body must be JSON")
	}
	in.Text = strings.TrimSpace(in.Text)
	if in.Text == "" {
		return middleware.Problem(c, 400, "invalid_parameter", "text is required")
	}
	if h.MsgManager == nil {
		return middleware.Problem(c, 503, "unavailable", "Messaging isn't set up")
	}
	var thread *models.ChatThread
	if in.ThreadID != "" {
		t, err := h.v1Thread(c, in.ThreadID)
		if err != nil {
			return done(err)
		}
		thread = t
	} else {
		if strings.TrimSpace(in.From) == "" || strings.TrimSpace(in.To) == "" {
			return middleware.Problem(c, 400, "invalid_parameter", "Give thread_id, or from and to")
		}
		dest, _, err := h.MsgManager.SenderNumber(tenantID, in.From)
		switch {
		case errors.Is(err, messaging.ErrNoConnector):
			return middleware.Problem(c, 400, "no_connector", "No messaging connector can send from this number")
		case err != nil:
			return middleware.Problem(c, 400, "invalid_parameter", "from must be one of the tenant's texting numbers")
		}
		if thread, err = h.MsgManager.TextThread(tenantID, dest, in.To); err != nil {
			return middleware.Problem(c, 400, "invalid_parameter", "to must be a phone number")
		}
	}
	var keyID uint
	if k := middleware.GetAPIKey(c); k != nil {
		keyID = k.ID
	}
	msg, no := h.queueText(tenantID, thread, in.Text, nil, "api_key", keyID)
	if no != nil {
		code := no.Code
		if code == "" {
			code = "invalid_parameter"
		}
		return middleware.Problem(c, no.Status, code, no.Detail)
	}
	return c.Status(http.StatusAccepted).JSON(h.v1Messages(tenantID, thread, []models.ChatMessage{*msg})[0])
}

func encodeKindCursor(kind string, id uint) string {
	return base64.RawURLEncoding.EncodeToString([]byte(kind + ":" + strconv.FormatUint(uint64(id), 10)))
}

func decodeKindCursor(kind, s string) (uint, error) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || !strings.HasPrefix(string(b), kind+":") {
		return 0, errors.New("bad cursor")
	}
	id, err := strconv.ParseUint(string(b[len(kind)+1:]), 10, 64)
	return uint(id), err
}
