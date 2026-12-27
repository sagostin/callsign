package handlers

import (
	"callsign/middleware"
	"callsign/models"
	"callsign/services/messaging"
	"callsign/utils/egress"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// =====================
// Messaging (SMS/MMS)
// =====================

// inboxViewer is who's asking: the tenant's admins see every texting
// number; anyone else only the numbers they're a member of.
// An admin with an extension is both: they see everything, and can
// claim conversations as that extension.
func (h *Handler) inboxViewer(c *fiber.Ctx) messaging.Viewer {
	if v, ok := c.Locals("inbox_viewer").(messaging.Viewer); ok {
		return v
	}
	v := messaging.Viewer{}
	if r := middleware.GetRole(c); r == models.RoleTenantAdmin || r == models.RoleSystemAdmin {
		v.Admin = true
	}
	if ext := middleware.GetExtensionID(c); ext != 0 {
		v.ExtensionID = ext
	} else {
		var u models.User
		var n int64
		if id := middleware.GetUserID(c); id != 0 && h.DB.Select("id", "extension_id").First(&u, id).Error == nil && u.ExtensionID != nil &&
			h.DB.Model(&models.Extension{}).Where("id = ? AND tenant_id = ?", *u.ExtensionID, middleware.GetTenantID(c)).Count(&n).Error == nil && n > 0 {
			v.ExtensionID = *u.ExtensionID // only in the tenant it belongs to
		}
	}
	c.Locals("inbox_viewer", v)
	return v
}

// visibleTo limits a query on threads or conversations (with a
// local_number column) to the numbers the viewer may see.
func (h *Handler) visibleTo(q *gorm.DB, c *fiber.Ctx, tenantID uint) *gorm.DB {
	all, numbers := messaging.VisibleNumbers(h.DB, h.inboxViewer(c), tenantID)
	if all {
		return q
	}
	if len(numbers) == 0 {
		return q.Where("1 = 0")
	}
	return q.Where("local_number IN ?", numbers)
}

var textChannels = []string{models.ChannelSMS, models.ChannelMMS}

// inboxThread is a texting thread as the inbox lists it.
type inboxThread struct {
	models.ChatThread
	Shared       bool   `json:"shared"`                  // a shared inbox's, not a personal number's
	LastMessage  string `json:"last_message"`            // the latest message, for the list
	Unread       int    `json:"unread"`                  // the viewer's own unread count
	AssignedName string `json:"assigned_name,omitempty"` // who has it
}

// ListConversations lists the texting threads the viewer may see, newest
// first: shared and personal numbers alike, one per outside person.
// GET /api/messaging/conversations?number=&status=&assigned=me|none|<ext>
func (h *Handler) ListConversations(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	q := h.visibleTo(h.DB.Where("tenant_id = ? AND channel IN ?", tenantID, textChannels), c, tenantID)
	if n := strings.TrimSpace(c.Query("number")); n != "" {
		q = q.Where("local_number IN ?", messaging.NumberCandidates(n))
	}
	if st := c.Query("status"); st != "" {
		q = q.Where("status = ?", st)
	}
	switch a := c.Query("assigned"); a {
	case "":
	case "none":
		q = q.Where("assigned_to IS NULL")
	case "me":
		ext := h.inboxViewer(c).ExtensionID
		if ext == 0 {
			return c.JSON([]inboxThread{})
		}
		q = q.Where("assigned_to = ?", ext)
	default:
		id, err := strconv.ParseUint(a, 10, 64)
		if err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "assigned is me, none or an extension id"})
		}
		q = q.Where("assigned_to = ?", id)
	}
	var threads []models.ChatThread
	q.Order("last_message_at DESC NULLS LAST").Order("id DESC").Limit(100).Find(&threads)
	return c.JSON(h.inboxViews(c, tenantID, threads))
}

// inboxMessage is a message in a texting thread, with its direction.
type inboxMessage struct {
	models.ChatMessage
	Direction string `json:"direction"` // inbound, outbound, note (from CallSign itself)
}

// GetConversation is one texting thread and its latest 200 messages,
// oldest first. GET /api/messaging/conversations/:id
func (h *Handler) GetConversation(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	thread, ok := h.textThreadFor(c, tenantID, c.Params("id"))
	if !ok {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Conversation not found"})
	}
	var msgs []models.ChatMessage
	h.DB.Where("thread_id = ? AND tenant_id = ?", thread.ID, tenantID).Preload("Attachments", func(db *gorm.DB) *gorm.DB {
		return db.Select("id", "created_at", "message_id", "tenant_id", "file_name", "content_type", "file_size", "external_url")
	}).Order("id DESC").Limit(200).Find(&msgs)
	h.senderNames(tenantID, thread, msgs)
	if len(msgs) > 0 {
		h.markRead(c, thread, msgs[0].ID) // the latest: they're newest first here
	}
	out := make([]inboxMessage, len(msgs))
	for i, m := range msgs {
		dir := "outbound"
		switch m.SenderType {
		case "contact":
			dir = "inbound"
		case "system":
			dir = "note"
		}
		out[len(msgs)-1-i] = inboxMessage{ChatMessage: m, Direction: dir}
	}
	return c.JSON(fiber.Map{"thread": h.inboxView(c, thread), "messages": out})
}

// textThreadFor is the tenant's texting thread with that id, if the
// viewer may see it.
func (h *Handler) textThreadFor(c *fiber.Ctx, tenantID uint, id string) (*models.ChatThread, bool) {
	var t models.ChatThread
	if h.DB.Where("id = ? AND tenant_id = ? AND channel IN ?", id, tenantID, textChannels).First(&t).Error != nil ||
		!messaging.CanSee(h.DB, h.inboxViewer(c), tenantID, t.LocalNumber) {
		return nil, false
	}
	return &t, true
}

// SendMessage texts an outside person: a reply in a thread, or from one
// of the tenant's numbers to a number, which starts (or continues) that
// thread. POST /api/messaging/send
func (h *Handler) SendMessage(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var req struct {
		ThreadID uint   `json:"thread_id" form:"thread_id"` // reply in a thread, or
		From     string `json:"from" form:"from"`           // give the numbers
		To       string `json:"to" form:"to"`
		Body     string `json:"body" form:"body"`
	}
	if err := c.BodyParser(&req); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	req.Body = strings.TrimSpace(req.Body)
	media, err := readMedia(c)
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if h.MsgManager == nil {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "Messaging isn't set up"})
	}
	var thread *models.ChatThread
	if req.ThreadID != 0 {
		t, ok := h.textThreadFor(c, tenantID, strconv.FormatUint(uint64(req.ThreadID), 10))
		if !ok {
			return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Conversation not found"})
		}
		thread = t
	} else {
		if (req.Body == "" && len(media) == 0) || strings.TrimSpace(req.To) == "" {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Enter the number to text and the message"})
		}
		// The sender must be one of the tenant's numbers the viewer may
		// use; the connector comes from it, not from the request.
		dest, _, err := h.MsgManager.SenderNumber(tenantID, req.From)
		if errors.Is(err, messaging.ErrNoConnector) {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "No messaging connector can send from this number. Ask your provider to set one up."})
		}
		if err != nil || !messaging.CanSee(h.DB, h.inboxViewer(c), tenantID, dest.DestinationNumber) {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Send from one of this tenant's SMS numbers"})
		}
		if thread, err = h.MsgManager.TextThread(tenantID, dest, req.To); err != nil {
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Could not start the conversation"})
		}
	}
	started := req.ThreadID == 0 && thread.AssignedTo == nil && thread.LastMessageAt == nil
	msg, answered := h.sendText(c, tenantID, thread, req.Body, media)
	if msg == nil {
		return answered
	}
	// Whoever starts a conversation on a shared number has it.
	var personal int64
	h.DB.Model(&models.Destination{}).Where("tenant_id = ? AND destination_number = ? AND sms_mode = ?", tenantID, thread.LocalNumber, "dedicated").Count(&personal)
	if ext := h.inboxViewer(c).ExtensionID; started && ext != 0 && personal == 0 {
		if res := h.DB.Model(thread).Where("assigned_to IS NULL").Update("assigned_to", ext); res.RowsAffected == 1 {
			thread.AssignedTo = &ext
			h.notifyThread(thread, "assigned", map[string]interface{}{"thread_id": thread.ID, "assigned_to": ext})
		}
	}
	return c.Status(http.StatusCreated).JSON(fiber.Map{"thread_id": thread.ID, "message": inboxMessage{ChatMessage: *msg, Direction: "outbound"}})
}

// sendText stores a reply in a texting thread and queues it, from the
// person sending. When msg is nil the request has been answered (a
// refusal), and answered is what the handler returns.
func (h *Handler) sendText(c *fiber.Ctx, tenantID uint, thread *models.ChatThread, body string, media []messaging.MediaItem) (msg *models.ChatMessage, answered error) {
	senderType, senderID := "user", middleware.GetUserID(c)
	if ext := h.inboxViewer(c).ExtensionID; ext != 0 {
		senderType, senderID = "extension", ext
	}
	msg, no := h.queueText(tenantID, thread, body, media, senderType, senderID)
	if no != nil {
		out := fiber.Map{"error": no.Detail}
		if no.Code != "" {
			out["code"] = no.Code
		}
		return nil, c.Status(no.Status).JSON(out)
	}
	h.markRead(c, thread, msg.ID)
	return msg, nil
}

// textRefusal is why a text wasn't queued.
type textRefusal struct {
	Status       int
	Code, Detail string
}

// queueText stores a text in a thread and queues it, from senderType
// (extension, user, api_key) senderID, and tells the number's audience.
func (h *Handler) queueText(tenantID uint, thread *models.ChatThread, body string, media []messaging.MediaItem, senderType string, senderID uint) (*models.ChatMessage, *textRefusal) {
	if body == "" && len(media) == 0 {
		return nil, &textRefusal{http.StatusBadRequest, "", "Enter a message"}
	}
	media, err := h.MsgManager.PrepareMedia(media)
	if err != nil {
		return nil, &textRefusal{http.StatusBadRequest, "invalid_media", err.Error()}
	}
	if len(media) > 0 && (h.Config == nil || h.Config.PublicURL == "") {
		return nil, &textRefusal{http.StatusBadRequest, "no_public_url", "Pictures can't be sent yet: the system administrator needs to set PUBLIC_URL, the address carriers fetch them from."}
	}
	if err := h.MsgManager.CheckSend(tenantID, thread.LocalNumber, thread.RemoteNumber); err != nil {
		return nil, refusalOf(err)
	}
	msg := &models.ChatMessage{TenantID: tenantID, ThreadID: thread.ID, ContentType: contentKind(media), Body: body, Status: models.MsgStatusPending,
		SenderType: senderType, SenderID: senderID}
	saved := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(msg).Error; err != nil {
			return err
		}
		for _, it := range media {
			att := models.ChatAttachment{MessageID: msg.ID, TenantID: tenantID, FileName: it.FileName, ContentType: it.ContentType,
				FileSize: int64(len(it.Data)), DataBase64: base64.StdEncoding.EncodeToString(it.Data)}
			if att.FileName == "" {
				att.FileName = "attachment"
			}
			if err := tx.Create(&att).Error; err != nil {
				return err
			}
			att.DataBase64 = ""
			msg.Attachments = append(msg.Attachments, att)
		}
		return nil
	})
	if saved != nil {
		return nil, &textRefusal{http.StatusInternalServerError, "server_error", "Could not save the message"}
	}
	h.DB.Model(thread).Update("last_message_at", msg.CreatedAt)
	// The queue sends the stored copies; Data stays out so they aren't
	// resized twice.
	kinds := make([]messaging.MediaItem, len(media))
	for i, it := range media {
		kinds[i] = messaging.MediaItem{ContentType: it.ContentType, FileName: it.FileName}
	}
	if err := h.MsgManager.Send(messaging.Outbound{TenantID: tenantID, From: thread.LocalNumber, To: thread.RemoteNumber, Body: body, Media: kinds, ChatMessageID: &msg.ID}); err != nil {
		h.DB.Model(msg).Updates(map[string]interface{}{"status": models.MsgStatusFailed, "failed_reason": err.Error()})
		return nil, refusalOf(err)
	}
	names := []models.ChatMessage{*msg}
	h.senderNames(tenantID, thread, names)
	msg.SenderName = names[0].SenderName
	h.notifyThread(thread, "new_message", map[string]interface{}{"thread_id": thread.ID, "message_id": msg.ID, "sender_type": msg.SenderType,
		"sender_name": msg.SenderName, "body": body, "direction": "outbound", "to": thread.RemoteNumber, "from": thread.LocalNumber})
	return msg, nil
}

func contentKind(media []messaging.MediaItem) string {
	if len(media) == 0 {
		return "text"
	}
	switch ct := media[0].ContentType; {
	case strings.HasPrefix(ct, "image/"):
		return "image"
	case strings.HasPrefix(ct, "video/"):
		return "video"
	case strings.HasPrefix(ct, "audio/"):
		return "audio"
	}
	return "file"
}

// refusalOf says why a send was refused.
func refusalOf(err error) *textRefusal {
	var le *messaging.LimitError
	switch {
	case errors.Is(err, messaging.ErrTextingOff):
		return &textRefusal{http.StatusForbidden, "module_disabled", "Texting is turned off for this tenant"}
	case errors.Is(err, messaging.ErrOptedOut):
		return &textRefusal{http.StatusUnprocessableEntity, "opted_out", "This person texted STOP to this number, so texts to them are blocked. They can text START to get texts again."}
	case errors.As(err, &le):
		return &textRefusal{http.StatusTooManyRequests, "limit_exceeded", le.Error()}
	case errors.Is(err, messaging.ErrNoConnector):
		return &textRefusal{http.StatusBadRequest, "no_connector", "No messaging connector can send from this number. Ask your provider to set one up."}
	}
	return &textRefusal{http.StatusInternalServerError, "server_error", "Could not queue the message"}
}

// =====================
// Contacts
// =====================

// MessageEvents lists a message's history: queued, each send attempt,
// every delivery report (applied or not), or its arrival.
// GET /api/messaging/messages/:id/events
func (h *Handler) MessageEvents(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)
	var msg models.ChatMessage
	if err := h.DB.Select("id", "thread_id").Where("id = ? AND tenant_id = ?", id, tenantID).First(&msg).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Message not found"})
	}
	var thread models.ChatThread
	if h.DB.First(&thread, msg.ThreadID).Error != nil || !h.canSeeThread(c, &thread) {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Message not found"})
	}
	var events []models.MessageEvent
	h.DB.Where("chat_message_id = ? AND tenant_id = ?", msg.ID, tenantID).Order("id").Limit(200).Find(&events)
	return c.JSON(fiber.Map{"data": events})
}

func (h *Handler) ListContacts(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	search := c.Query("search")

	query := h.DB.Where("tenant_id = ?", tenantID)
	if search != "" {
		query = query.Where("first_name ILIKE ? OR last_name ILIKE ? OR phone ILIKE ? OR email ILIKE ?",
			"%"+search+"%", "%"+search+"%", "%"+search+"%", "%"+search+"%")
	}

	var contacts []models.Contact
	query.Order("last_name, first_name").Limit(100).Find(&contacts)
	return c.JSON(contacts)
}

func (h *Handler) CreateContact(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var contact models.Contact
	if err := c.BodyParser(&contact); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	contact.TenantID = tenantID

	if err := h.DB.Create(&contact).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	return c.Status(http.StatusCreated).JSON(contact)
}

func (h *Handler) GetContact(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var contact models.Contact
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&contact).Error; err != nil {
		h.logWarn("MESSAGING", "GetContact: Contact not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Contact not found"})
	}

	return c.JSON(contact)
}

func (h *Handler) UpdateContact(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var contact models.Contact
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&contact).Error; err != nil {
		h.logWarn("MESSAGING", "UpdateContact: Contact not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Contact not found"})
	}

	if err := bindRecord(c, &contact); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	contact.TenantID = tenantID
	h.DB.Save(&contact)
	return c.JSON(contact)
}

func (h *Handler) DeleteContact(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var contact models.Contact
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&contact).Error; err != nil {
		h.logWarn("MESSAGING", "DeleteContact: Contact not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Contact not found"})
	}

	h.DB.Delete(&contact)
	c.Status(http.StatusNoContent)
	return nil
}

func (h *Handler) SyncContact(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var contact models.Contact
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&contact).Error; err != nil {
		h.logWarn("MESSAGING", "SyncContact: Contact not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Contact not found"})
	}

	// Guard: Contact must have an external source configured
	if contact.ExternalSource == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Contact has no external source configured"})
	}

	// Guard: Contact must have an external ID
	if contact.ExternalID == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Contact has no external ID"})
	}

	// Find the webhook configuration for this source
	var webhook models.ContactWebhook
	if err := h.DB.Where("tenant_id = ? AND source = ? AND enabled = true", tenantID, contact.ExternalSource).
		First(&webhook).Error; err != nil {
		h.logWarn("MESSAGING", "SyncContact: Webhook not found", h.reqFields(c, map[string]interface{}{
			"contact_id": id,
			"source":     contact.ExternalSource,
		}))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Webhook source not found"})
	}

	// Guard: Webhook must have a fetch URL
	if webhook.FetchURL == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Webhook has no fetch URL configured"})
	}

	// Build the fetch URL by substituting the external ID
	fetchURL := replaceURLTemplate(webhook.FetchURL, contact.ExternalID)

	// Prepare the HTTP request
	req, err := http.NewRequest(http.MethodGet, fetchURL, nil)
	if err != nil {
		h.logError("MESSAGING", "SyncContact: Failed to create request", h.reqFields(c, map[string]interface{}{
			"contact_id": id,
			"error":      err.Error(),
		}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create webhook request"})
	}

	// Set default headers
	req.Header.Set("Accept", "application/json")

	// Apply custom headers from webhook configuration
	if webhook.FetchHeaders != "" {
		applyWebhookHeaders(req, webhook.FetchHeaders)
	}

	// Execute the webhook request
	resp, err := egress.Do(req, 30*time.Second)
	if err != nil {
		h.logError("MESSAGING", "SyncContact: Webhook request failed", h.reqFields(c, map[string]interface{}{
			"contact_id": id,
			"url":        fetchURL,
			"error":      err.Error(),
		}))
		return c.Status(http.StatusBadGateway).JSON(fiber.Map{"error": "Webhook request failed"})
	}
	defer resp.Body.Close()

	// Guard: Validate response status
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		h.logWarn("MESSAGING", "SyncContact: Webhook returned error", h.reqFields(c, map[string]interface{}{
			"contact_id": id,
			"status":     resp.StatusCode,
		}))
		return c.Status(http.StatusBadGateway).JSON(fiber.Map{"error": fmt.Sprintf("Webhook returned status %d", resp.StatusCode)})
	}

	// Read response body
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		h.logError("MESSAGING", "SyncContact: Failed to read response", h.reqFields(c, map[string]interface{}{
			"contact_id": id,
			"error":      err.Error(),
		}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to read webhook response"})
	}

	// Parse the response data
	var webhookData map[string]interface{}
	if err := json.Unmarshal(body, &webhookData); err != nil {
		h.logWarn("MESSAGING", "SyncContact: Failed to parse webhook response", h.reqFields(c, map[string]interface{}{
			"contact_id": id,
			"error":      err.Error(),
		}))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid webhook response format"})
	}

	// Apply field mapping if configured
	updatedContact := applyFieldMapping(contact, webhookData, webhook.FieldMapping)

	// Update sync timestamp
	now := time.Now()
	updatedContact.LastSyncAt = &now

	// Save the updated contact
	if err := h.DB.Save(&updatedContact).Error; err != nil {
		h.logError("MESSAGING", "SyncContact: Failed to save contact", h.reqFields(c, map[string]interface{}{
			"contact_id": id,
			"error":      err.Error(),
		}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update contact"})
	}

	// Update webhook's last sync timestamp
	h.DB.Model(&webhook).Updates(map[string]interface{}{
		"last_sync_at":     now,
		"last_sync_status": "success",
	})

	h.logInfo("MESSAGING", "SyncContact: Contact synced successfully", h.reqFields(c, map[string]interface{}{
		"contact_id": id,
		"source":     contact.ExternalSource,
	}))

	return c.JSON(updatedContact)
}

// replaceURLTemplate substitutes {{external_id}} placeholder in the URL
func replaceURLTemplate(templateURL, externalID string) string {
	templateURL = strings.ReplaceAll(templateURL, "{{external_id}}", url.PathEscape(externalID))
	return templateURL
}

// applyWebhookHeaders parses and applies custom headers to the request
func applyWebhookHeaders(req *http.Request, headersJSON string) {
	var headers map[string]string
	if err := json.Unmarshal([]byte(headersJSON), &headers); err != nil {
		return
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
}

// applyFieldMapping maps webhook data to contact fields based on field mapping config
func applyFieldMapping(contact models.Contact, data map[string]interface{}, fieldMappingJSON string) models.Contact {
	// If no field mapping, try auto-mapping based on common field names
	if fieldMappingJSON == "" {
		contact = autoMapFields(contact, data)
		return contact
	}

	// Parse field mapping configuration
	var fieldMapping map[string]string
	if err := json.Unmarshal([]byte(fieldMappingJSON), &fieldMapping); err != nil {
		// Fall back to auto-mapping on parse error
		return autoMapFields(contact, data)
	}

	// Apply configured mappings
	for contactField, dataKey := range fieldMapping {
		if value, exists := data[dataKey]; exists {
			contact = setContactField(contact, contactField, value)
		}
	}

	return contact
}

// autoMapFields attempts to map common field names automatically
func autoMapFields(contact models.Contact, data map[string]interface{}) models.Contact {
	// Map common field names from various CRM/webhook systems
	fieldMappings := map[string][]string{
		"FirstName":   {"first_name", "firstName", "given_name", "givenName", "name"},
		"LastName":    {"last_name", "lastName", "family_name", "familyName", "surname"},
		"DisplayName": {"display_name", "displayName", "full_name", "fullName", "name"},
		"Company":     {"company", "company_name", "companyName", "organization", "org"},
		"Title":       {"title", "job_title", "jobTitle", "position"},
		"Email":       {"email", "email_address", "emailAddress"},
		"Phone":       {"phone", "phone_number", "phoneNumber", "telephone"},
		"MobilePhone": {"mobile_phone", "mobilePhone", "cell_phone", "cellPhone", "mobile"},
		"Address1":    {"address1", "address_1", "street_address", "streetAddress", "address"},
		"City":        {"city", "town"},
		"State":       {"state", "province", "region"},
		"PostalCode":  {"postal_code", "postalCode", "zip", "zip_code", "zipCode"},
		"Country":     {"country"},
	}

	for contactField, dataKeys := range fieldMappings {
		for _, dataKey := range dataKeys {
			if value, exists := data[dataKey]; exists {
				contact = setContactField(contact, contactField, value)
				break
			}
		}
	}

	return contact
}

// setContactField sets a field on the contact by name
func setContactField(contact models.Contact, fieldName string, value interface{}) models.Contact {
	strValue := fmt.Sprintf("%v", value)

	switch fieldName {
	case "FirstName":
		contact.FirstName = strValue
	case "LastName":
		contact.LastName = strValue
	case "DisplayName":
		contact.DisplayName = strValue
	case "Company":
		contact.Company = strValue
	case "Title":
		contact.Title = strValue
	case "Email":
		contact.Email = strValue
	case "Phone":
		contact.Phone = strValue
	case "PhoneAlt":
		contact.PhoneAlt = strValue
	case "MobilePhone":
		contact.MobilePhone = strValue
	case "Address1":
		contact.Address1 = strValue
	case "Address2":
		contact.Address2 = strValue
	case "City":
		contact.City = strValue
	case "State":
		contact.State = strValue
	case "PostalCode":
		contact.PostalCode = strValue
	case "Country":
		contact.Country = strValue
	case "Notes":
		contact.Notes = strValue
	case "PreferredChannel":
		contact.PreferredChannel = strValue
	case "PreferredLanguage":
		contact.PreferredLanguage = strValue
	case "Timezone":
		contact.Timezone = strValue
	case "Status":
		contact.Status = strValue
	}

	return contact
}

func (h *Handler) GetContactByPhone(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	phone := strings.TrimSpace(c.Query("phone"))
	if phone == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "phone is required"})
	}

	var contact models.Contact
	if err := h.DB.Where("tenant_id = ? AND (phone = ? OR mobile_phone = ? OR phone_alt = ?)",
		tenantID, phone, phone, phone).First(&contact).Error; err != nil {
		h.logWarn("MESSAGING", "GetContactByPhone: Contact not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Contact not found"})
	}

	return c.JSON(contact)
}

// =====================
// Chat System
// =====================

func (h *Handler) ListChatThreads(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	channel := c.Query("channel", "")
	status := c.Query("status", "open")

	query := h.DB.Where("tenant_id = ?", tenantID)
	// Texting threads only on numbers the viewer may see.
	if v := h.inboxViewer(c); !v.Admin {
		_, numbers := messaging.VisibleNumbers(h.DB, v, tenantID)
		if len(numbers) == 0 {
			numbers = []string{""}
		}
		query = query.Where("channel NOT IN ? OR local_number IN ?", []string{models.ChannelSMS, models.ChannelMMS}, numbers)
	}
	if channel != "" {
		query = query.Where("channel = ?", channel)
	}
	if status != "" {
		query = query.Where("status = ?", status)
	}

	var threads []models.ChatThread
	query.Order("last_message_at DESC").Limit(50).Find(&threads)
	return c.JSON(threads)
}

// CreateChatThread starts an internal thread. Texting threads start with
// a text (or an inbound one), so they can't be made here, and nothing
// else in the body is taken on trust.
func (h *Handler) CreateChatThread(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var in struct {
		Subject string `json:"subject"`
		Channel string `json:"channel"`
	}
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	switch in.Channel {
	case "", models.ChannelInternal:
	default:
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Only internal threads can be started here"})
	}
	thread := models.ChatThread{TenantID: tenantID, Channel: models.ChannelInternal, Subject: strings.TrimSpace(in.Subject), Status: "open"}

	if err := h.DB.Create(&thread).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	return c.Status(http.StatusCreated).JSON(thread)
}

func (h *Handler) GetChatThread(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var thread models.ChatThread
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).
		Preload("Messages", func(db *gorm.DB) *gorm.DB {
			return db.Order("created_at DESC").Limit(100)
		}).
		Preload("Messages.Attachments").
		First(&thread).Error; err != nil {
		h.logWarn("MESSAGING", "GetChatThread: Thread not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Thread not found"})
	}
	if !h.canSeeThread(c, &thread) {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Thread not found"})
	}

	return c.JSON(thread)
}

// canSeeThread: texting threads by their number's members; other
// threads as before.
func (h *Handler) canSeeThread(c *fiber.Ctx, t *models.ChatThread) bool {
	if t.Channel != models.ChannelSMS && t.Channel != models.ChannelMMS {
		return true
	}
	return messaging.CanSee(h.DB, h.inboxViewer(c), t.TenantID, t.LocalNumber)
}

func (h *Handler) SendChatMessage(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	threadIDu64, _ := strconv.ParseUint(c.Params("id"), 10, 64)
	threadID := uint(threadIDu64)

	// Verify thread exists
	var thread models.ChatThread
	if err := h.DB.Where("id = ? AND tenant_id = ?", threadID, tenantID).First(&thread).Error; err != nil {
		h.logWarn("MESSAGING", "SendChatMessage: Thread not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Thread not found"})
	}
	if !h.canSeeThread(c, &thread) {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Thread not found"})
	}

	var in struct {
		Body string `json:"body" form:"body"`
	}
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	in.Body = strings.TrimSpace(in.Body)
	media, err := readMedia(c)
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	// A reply in a texting thread goes out as a text.
	if (thread.Channel == models.ChannelSMS || thread.Channel == models.ChannelMMS) && thread.RemoteNumber != "" {
		if h.MsgManager == nil {
			return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "Messaging isn't set up"})
		}
		msg, answered := h.sendText(c, tenantID, &thread, in.Body, media)
		if msg == nil {
			return answered
		}
		return c.Status(http.StatusCreated).JSON(msg)
	}

	if in.Body == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Enter a message"})
	}
	if len(media) > 0 {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Attachments go in texting threads"})
	}
	msg := models.ChatMessage{TenantID: tenantID, ThreadID: threadID, ContentType: "text", Body: in.Body}
	if ext := h.inboxViewer(c).ExtensionID; ext != 0 {
		msg.SenderType, msg.SenderID = "extension", ext
	} else {
		msg.SenderType, msg.SenderID = "user", middleware.GetUserID(c)
	}
	if err := h.DB.Create(&msg).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Could not save the message"})
	}
	h.DB.Model(&thread).Update("last_message_at", msg.CreatedAt)
	return c.Status(http.StatusCreated).JSON(msg)
}

// ListOptOuts lists the people who texted STOP to the tenant's numbers.
// GET /api/messaging/opt-outs?number=
func (h *Handler) ListOptOuts(c *fiber.Ctx) error {
	q := h.DB.Where("tenant_id = ?", middleware.GetTenantID(c))
	if n := strings.TrimSpace(c.Query("number")); n != "" {
		q = q.Where("number IN ?", messaging.NumberCandidates(n))
	}
	var rows []models.MessagingOptOut
	q.Order("created_at DESC").Limit(500).Find(&rows)
	return c.JSON(fiber.Map{"data": rows})
}

// DeleteOptOut lets texts to a person through again; only for when they
// asked by some other means. DELETE /api/messaging/opt-outs/:id
func (h *Handler) DeleteOptOut(c *fiber.Ctx) error {
	res := h.DB.Where("id = ? AND tenant_id = ?", c.Params("id"), middleware.GetTenantID(c)).Delete(&models.MessagingOptOut{})
	if res.RowsAffected == 0 {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Opt-out not found"})
	}
	return c.SendStatus(http.StatusNoContent)
}

// GetMessagingSettings: GET /api/messaging/settings
func (h *Handler) GetMessagingSettings(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	var stored models.MessagingSettings
	s := models.DefaultMessagingSettings()
	if h.DB.Where("tenant_id = ?", tenantID).First(&stored).Error == nil {
		s = stored
	}
	return c.JSON(fiber.Map{"data": s, "defaults": models.DefaultMessagingSettings(), "usage": messaging.UsageOf(h.DB, tenantID, time.Now())})
}

// UpdateMessagingSettings: PUT /api/messaging/settings. An empty reply
// uses the default wording.
func (h *Handler) UpdateMessagingSettings(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	var in models.MessagingSettings
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	for _, r := range []*string{&in.StopReply, &in.StartReply, &in.HelpReply} {
		*r = strings.TrimSpace(*r)
		if len([]rune(*r)) > 320 {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Keep each reply to 320 characters (two texts)"})
		}
	}
	var s models.MessagingSettings
	h.DB.Where("tenant_id = ?", tenantID).First(&s)
	s.TenantID, s.AutoReplies, s.StopReply, s.StartReply, s.HelpReply = tenantID, in.AutoReplies, in.StopReply, in.StartReply, in.HelpReply
	if err := h.DB.Save(&s).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Could not save the settings"})
	}
	return c.JSON(fiber.Map{"data": s})
}

func (h *Handler) ListChatRooms(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var rooms []models.ChatRoom
	h.DB.Where("tenant_id = ? AND archived = false", tenantID).Find(&rooms)

	return c.JSON(rooms)
}

func (h *Handler) CreateChatRoom(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	claims := middleware.GetClaims(c)

	var room models.ChatRoom
	if err := c.BodyParser(&room); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	room.TenantID = tenantID
	if claims != nil {
		room.CreatedByID = claims.UserID
	}

	if err := h.DB.Create(&room).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	return c.Status(http.StatusCreated).JSON(room)
}

func (h *Handler) JoinChatRoom(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	roomIDu64, _ := strconv.ParseUint(c.Params("id"), 10, 64)
	roomID := uint(roomIDu64)
	claims := middleware.GetClaims(c)

	var room models.ChatRoom
	if err := h.DB.Where("id = ? AND tenant_id = ?", roomID, tenantID).First(&room).Error; err != nil {
		h.logWarn("MESSAGING", "JoinChatRoom: Room not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Room not found"})
	}

	// Check if already member
	var existing models.ChatRoomMember
	if err := h.DB.Where("room_id = ? AND extension_id = ?", roomID, claims.UserID).First(&existing).Error; err == nil {
		return c.JSON(fiber.Map{"message": "Already a member"})
	}

	member := models.ChatRoomMember{
		RoomID:      roomID,
		ExtensionID: claims.UserID,
		Role:        "member",
	}
	h.DB.Create(&member)

	return c.Status(http.StatusCreated).JSON(member)
}

func (h *Handler) ListChatQueues(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var queues []models.ChatQueue
	h.DB.Where("tenant_id = ?", tenantID).Preload("Agents").Find(&queues)

	return c.JSON(queues)
}

func (h *Handler) CreateChatQueue(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var queue models.ChatQueue
	if err := c.BodyParser(&queue); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	queue.TenantID = tenantID

	if err := h.DB.Create(&queue).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	return c.Status(http.StatusCreated).JSON(queue)
}
