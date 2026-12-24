package messaging

import (
	"callsign/config"
	"callsign/models"
	"callsign/services/email"
	"callsign/services/events"
	"callsign/services/websocket"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// Manager orchestrates all messaging operations
type Manager struct {
	DB         *gorm.DB
	Config     *config.Config
	Hub        *websocket.Hub
	Transcoder *Transcoder
	Queue      *QueueWorker
	// Email sends inbound texts to numbers set to email them (tenant
	// SMTP when the tenant has its own). Nil: no email.
	Email *email.Service
	// Inbox sends live inbox updates to those who may see them. Nil:
	// none.
	Inbox InboxNotifier
}

// NewManager creates a new messaging manager
func NewManager(db *gorm.DB, cfg *config.Config, hub *websocket.Hub) *Manager {
	// Build transcoding config from app config
	tcConfig := TranscodeConfig{
		MaxSizeKB:  cfg.MaxMMSSizeKB,
		MaxWidth:   1920,
		MaxHeight:  1920,
		FFmpegPath: cfg.FFmpegPath,
		TmpDir:     cfg.TranscodeTmpDir,
	}
	if tcConfig.MaxSizeKB == 0 {
		tcConfig.MaxSizeKB = 600
	}

	m := &Manager{
		DB:         db,
		Config:     cfg,
		Hub:        hub,
		Transcoder: NewTranscoder(tcConfig),
		Queue:      NewQueueWorker(db, nil),
	}
	m.Reload()
	return m
}

// Start initializes and starts background workers
func (m *Manager) Start() {
	m.Queue.Start()
	log.Info("Messaging manager started")
}

// Stop gracefully shuts down the messaging manager
func (m *Manager) Stop() {
	m.Queue.Stop()
	log.Info("Messaging manager stopped")
}

// Outbound is a message to send.
type Outbound struct {
	TenantID      uint
	From, To      string
	Body          string
	Media         []MediaItem
	MessageID     *uint // the Message (SMS) it sends, if any
	ChatMessageID *uint // or the ChatMessage
	// AutoReply: an automatic answer to a keyword (STOP, HELP), sent
	// despite an opt-out or the plan's limits.
	AutoReply bool
}

// Send queues a message from one of the tenant's SMS numbers. The
// provider comes from the number, never from the caller.
func (m *Manager) Send(o Outbound) error {
	dest, providerID, err := m.SenderNumber(o.TenantID, o.From)
	if err != nil {
		return err
	}
	to := E164(m.DB, o.TenantID, o.To)
	// Automatic replies (STOP confirmations, HELP) go whatever the
	// opt-out and the plan say: they answer the person's own text.
	if !o.AutoReply {
		if OptedOut(m.DB, o.TenantID, dest.DestinationNumber, to) {
			return ErrOptedOut
		}
		if err := checkLimits(m.DB, o.TenantID, time.Now()); err != nil {
			return err
		}
	}
	for i, item := range o.Media {
		if len(item.Data) > 0 && m.Transcoder.NeedsTranscoding(item.Data, item.ContentType) {
			result, err := m.Transcoder.Transcode(item.Data, item.ContentType)
			if err != nil {
				log.WithError(err).Warn("Media transcoding failed, sending original")
				continue
			}
			o.Media[i].Data = result.Data
			o.Media[i].ContentType = result.ContentType
		}
	}
	return m.Queue.enqueue(models.MessageQueueItem{TenantID: o.TenantID, ProviderID: providerID, FromNumber: dest.DestinationNumber, ToNumber: to,
		Body: o.Body, HasMedia: len(o.Media) > 0, MessageID: o.MessageID, ChatMessageID: o.ChatMessageID, AutoReply: o.AutoReply})
}

// CheckSend reports why a send from one of the tenant's numbers to a
// person would be refused: they opted out, or the plan's limit is
// reached. Send checks again; this lets callers refuse before storing
// anything.
func (m *Manager) CheckSend(tenantID uint, from, to string) error {
	if OptedOut(m.DB, tenantID, E164(m.DB, tenantID, from), E164(m.DB, tenantID, to)) {
		return ErrOptedOut
	}
	return checkLimits(m.DB, tenantID, time.Now())
}

// SendMessage queues a message (for callers without a stored message,
// such as the IVR). providerID is ignored: the number decides.
func (m *Manager) SendMessage(tenantID uint, from, to, body string, media []MediaItem, providerID uint) error {
	return m.Send(Outbound{TenantID: tenantID, From: from, To: to, Body: body, Media: media})
}

// ErrNoDestination: no SMS-enabled number matches an inbound message.
var ErrNoDestination = errors.New("no SMS-enabled number matches")

// HandleInbound stores a carrier's inbound message once: a retried
// webhook for a message already stored reports duplicate and changes
// nothing. If storing fails the receipt is dropped, so the carrier's
// retry can try again.
func (m *Manager) HandleInbound(conn *models.MessagingProvider, in *InboundMessage) (duplicate bool, err error) {
	provider := fmt.Sprintf("connector:%d", conn.ID)
	if in.MessageID != "" {
		receipt := models.InboundReceipt{Provider: provider, ExternalID: in.MessageID}
		if err := m.DB.Create(&receipt).Error; err != nil {
			var n int64
			m.DB.Model(&models.InboundReceipt{}).Where("provider = ? AND external_id = ?", provider, in.MessageID).Count(&n)
			if n > 0 {
				return true, nil
			}
			return false, err
		}
		defer func() {
			if err != nil {
				m.DB.Delete(&receipt)
			}
		}()
	}
	return false, m.routeInbound(conn, in.To, in.From, in.Body, in.MessageID, in.MediaURLs)
}

// E164 writes a number as E.164 in the tenant's country: formatting
// (spaces, dashes, brackets, dots) dropped, then the country's rules.
func E164(db *gorm.DB, tenantID uint, n string) string {
	n = strings.TrimSpace(n)
	clean := strings.Map(func(r rune) rune {
		if (r >= '0' && r <= '9') || r == '+' {
			return r
		}
		if r == ' ' || r == '-' || r == '(' || r == ')' || r == '.' {
			return -1
		}
		return r
	}, n)
	return models.TenantCountry(db, tenantID).ToE164(clean)
}

// NumberCandidates are the forms a stored number may have for an
// inbound number: as sent, E.164, digits only, and for North American
// numbers the 10 digits.
func NumberCandidates(n string) []string {
	n = strings.TrimSpace(n)
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, n)
	out := []string{n}
	add := func(s string) {
		for _, x := range out {
			if x == s {
				return
			}
		}
		out = append(out, s)
	}
	if digits != "" {
		add("+" + digits)
		add(digits)
		if len(digits) == 11 && digits[0] == '1' {
			add(digits[1:])
			add("+" + digits)
		}
		if len(digits) == 10 && !strings.HasPrefix(n, "+") {
			add("+1" + digits)
			add("1" + digits)
		}
	}
	return out
}

// RouteInboundSMS processes an inbound SMS and routes it to the correct thread
func (m *Manager) RouteInboundSMS(toNumber, fromNumber, body string, mediaURLs []string) error {
	return m.routeInbound(nil, toNumber, fromNumber, body, "", mediaURLs)
}

// ErrWrongTenant: a tenant connector received a message for another
// tenant's number.
var ErrWrongTenant = errors.New("the number belongs to another tenant")

func (m *Manager) routeInbound(conn *models.MessagingProvider, toNumber, fromNumber, body, externalID string, mediaURLs []string) error {
	// Find the Destination (DID) being messaged, however it was stored
	var dest models.Destination
	if err := m.DB.Where("destination_number IN ? AND sms_enabled = true", NumberCandidates(toNumber)).First(&dest).Error; err != nil {
		return fmt.Errorf("%w: %s", ErrNoDestination, toNumber)
	}

	tenantID := dest.TenantID
	if conn != nil && conn.TenantID != nil && *conn.TenantID != tenantID {
		return fmt.Errorf("%w: %s", ErrWrongTenant, toNumber)
	}
	// The sender as E.164 in the tenant's country, so one person is one
	// conversation however the carrier wrote the number.
	fromNumber = E164(m.DB, tenantID, fromNumber)
	m.handleKeyword(conn, tenantID, toNumber, fromNumber, body)

	// Resolve contact from phone number
	var contact models.Contact
	cands := NumberCandidates(fromNumber)
	contactFound := m.DB.Where("tenant_id = ? AND (phone IN ? OR mobile_phone IN ? OR phone_alt IN ?)",
		tenantID, cands, cands, cands).First(&contact).Error == nil

	senderName := fromNumber
	var contactID *uint
	if contactFound {
		senderName = contact.FullName()
		contactID = &contact.ID
	}

	ref := &models.MessageEvent{TenantID: tenantID, ConnectorID: connID(conn)}
	var err error
	switch {
	case m.integrationsOnly(&dest, tenantID, toNumber):
		// Handed to the tenant's integrations only: CallSign keeps no
		// conversation.
		publishInbound(m.DB, tenantID, uuid.New().String(), externalID, fromNumber, toNumber, body, len(mediaURLs), nil, time.Now())
	case dest.SMSMode == "shared":
		err = m.routeSharedSMS(ref, connID(conn), tenantID, toNumber, fromNumber, body, externalID, senderName, contactID, mediaURLs)
	case dest.SMSMode == "dedicated":
		err = m.routeDedicatedSMS(ref, connID(conn), tenantID, &dest, fromNumber, body, externalID, senderName, contactID, mediaURLs)
	default:
		return fmt.Errorf("SMS mode '%s' not supported for destination %s", dest.SMSMode, toNumber)
	}
	if err == nil && strings.TrimSpace(dest.SMSEmailTo) != "" {
		m.emailInbound(ref, dest.SMSEmailTo, fromNumber, senderName, E164(m.DB, tenantID, toNumber), body, mediaURLs)
	}
	return err
}

// routeSharedSMS routes an inbound SMS to a group chat thread visible to all tenant users
func (m *Manager) routeSharedSMS(ref *models.MessageEvent, connectorID, tenantID uint, toNumber, fromNumber, body, externalID, senderName string, contactID *uint, mediaURLs []string) error {
	// Find or create a group SMS thread for this conversation
	var thread models.ChatThread
	err := m.DB.Where(
		"tenant_id = ? AND channel = 'sms' AND is_group_sms = true AND group_sms_number = ? AND remote_number = ?",
		tenantID, toNumber, fromNumber,
	).First(&thread).Error

	if err == gorm.ErrRecordNotFound {
		thread = models.ChatThread{
			TenantID:       tenantID,
			Channel:        models.ChannelSMS,
			LocalNumber:    toNumber,
			RemoteNumber:   fromNumber,
			IsGroupSMS:     true,
			GroupSMSNumber: toNumber,
			ContactID:      contactID,
			Status:         "open",
		}
		if err := m.DB.Create(&thread).Error; err != nil {
			return fmt.Errorf("failed to create group SMS thread: %w", err)
		}
	} else if err != nil {
		return fmt.Errorf("failed to find thread: %w", err)
	}

	// Create the chat message
	msg := models.ChatMessage{
		ExternalID:  externalID,
		TenantID:    tenantID,
		ThreadID:    thread.ID,
		SenderType:  "contact",
		SenderName:  senderName,
		ContentType: "text",
		Body:        body,
		Status:      "delivered",
	}
	if contactID != nil {
		msg.SenderID = *contactID
	}

	if err := m.DB.Create(&msg).Error; err != nil {
		return fmt.Errorf("failed to create message: %w", err)
	}
	recordEvent(m.DB, models.MessageEvent{TenantID: tenantID, ChatMessageID: &msg.ID, ConnectorID: connectorID,
		Kind: models.MsgEventReceived, Status: "received", Detail: receivedDetail(fromNumber, externalID)})
	ref.ChatMessageID = &msg.ID
	publishInbound(m.DB, tenantID, msg.UUID.String(), externalID, fromNumber, toNumber, body, len(mediaURLs),
		map[string]interface{}{"thread_id": thread.ID}, msg.CreatedAt)

	// Store media attachments
	m.storeMediaAttachments(tenantID, msg.ID, mediaURLs)

	// Update thread
	now := time.Now()
	m.DB.Model(&thread).Updates(map[string]interface{}{
		"last_message_at": &now,
		"status":          "open",
	})

	// Live update, to the tenant's admins and the number's members.
	m.notifyInbox(tenantID, toNumber, "new_message", map[string]interface{}{
		"thread_id":    thread.ID,
		"message_id":   msg.ID,
		"sender_name":  senderName,
		"sender_type":  "contact",
		"body":         body,
		"channel":      "sms",
		"is_group_sms": true,
		"from":         fromNumber,
		"to":           toNumber,
	})

	return nil
}

// routeDedicatedSMS routes an inbound SMS to the specific extension that owns the number
func (m *Manager) routeDedicatedSMS(ref *models.MessageEvent, connectorID, tenantID uint, dest *models.Destination, fromNumber, body, externalID, senderName string, contactID *uint, mediaURLs []string) error {
	// Find the extension assignment for this number
	var assignment models.SMSNumberAssignment
	if err := m.DB.Where("destination_id = ? AND tenant_id = ? AND enabled = true",
		dest.ID, tenantID).First(&assignment).Error; err != nil {
		return fmt.Errorf("no SMS assignment found for destination %d: %w", dest.ID, err)
	}

	// Find or create a private conversation for this extension + remote number
	var conv models.Conversation
	err := m.DB.Where(
		"tenant_id = ? AND extension_id = ? AND local_number = ? AND remote_number = ?",
		tenantID, assignment.ExtensionID, dest.DestinationNumber, fromNumber,
	).First(&conv).Error

	if err == gorm.ErrRecordNotFound {
		conv = models.Conversation{
			TenantID:     tenantID,
			ExtensionID:  assignment.ExtensionID,
			LocalNumber:  dest.DestinationNumber,
			RemoteNumber: fromNumber,
			Status:       "active",
			LastMessage:  time.Now(),
		}
		if err := m.DB.Create(&conv).Error; err != nil {
			return fmt.Errorf("failed to create conversation: %w", err)
		}
	}

	// Create the SMS message
	smsMsg := models.Message{
		ExternalID:     externalID,
		TenantID:       tenantID,
		ExtensionID:    assignment.ExtensionID,
		ConversationID: &conv.ID,
		Type:           "sms",
		Direction:      "inbound",
		From:           fromNumber,
		To:             dest.DestinationNumber,
		Body:           body,
		Status:         "delivered",
	}
	if err := m.DB.Create(&smsMsg).Error; err != nil {
		return fmt.Errorf("failed to create SMS message: %w", err)
	}
	recordEvent(m.DB, models.MessageEvent{TenantID: tenantID, MessageID: &smsMsg.ID, ConnectorID: connectorID,
		Kind: models.MsgEventReceived, Status: "received", Detail: receivedDetail(fromNumber, externalID)})
	ref.MessageID = &smsMsg.ID
	publishInbound(m.DB, tenantID, smsMsg.UUID.String(), externalID, fromNumber, dest.DestinationNumber, body, len(mediaURLs),
		map[string]interface{}{"conversation_id": conv.ID, "extension_id": assignment.ExtensionID}, smsMsg.CreatedAt)

	// Update conversation
	m.DB.Model(&conv).Updates(map[string]interface{}{
		"last_message": time.Now(),
		"unread_count": gorm.Expr("unread_count + 1"),
	})

	// Live update, to the tenant's admins and the number's owner.
	m.notifyInbox(tenantID, dest.DestinationNumber, "new_message", map[string]interface{}{
		"conversation_id": conv.ID,
		"message_id":      smsMsg.ID,
		"extension_id":    assignment.ExtensionID,
		"from":            fromNumber,
		"to":              dest.DestinationNumber,
		"body":            body,
		"sender_name":     senderName,
		"direction":       "inbound",
	})

	return nil
}

// storeMediaAttachments downloads and stores media from URLs as ChatAttachments
func (m *Manager) storeMediaAttachments(tenantID, messageID uint, mediaURLs []string) {
	for _, url := range mediaURLs {
		attachment := models.ChatAttachment{
			MessageID:   messageID,
			TenantID:    tenantID,
			FileName:    "media",
			ContentType: "application/octet-stream",
			ExternalURL: url,
		}
		if err := m.DB.Create(&attachment).Error; err != nil {
			log.WithError(err).Error("Failed to store media attachment")
		}
	}
}

// pendingStatusTTL is how long an early delivery report waits for its
// send to record the carrier's message ID.
const pendingStatusTTL = time.Hour

// HandleStatusUpdate applies a delivery report from a connector.
// Statuses only move forward (a late "sent" never undoes "delivered");
// a report for a message whose send hasn't recorded the carrier's ID
// yet is held and applied when it does. Every report is kept in the
// message's events, applied or not.
func (m *Manager) HandleStatusUpdate(connectorID uint, status *StatusUpdate) error {
	if status.MessageID == "" || models.MsgStatusRank(status.Status) < 0 {
		return nil
	}
	var item models.MessageQueueItem
	if err := m.DB.Where("provider_message_id = ? AND provider_id = ?", status.MessageID, connectorID).First(&item).Error; err != nil {
		m.DB.Where("created_at < ?", time.Now().Add(-pendingStatusTTL)).Delete(&models.MessageStatusPending{})
		return m.DB.Create(&models.MessageStatusPending{
			ConnectorID: connectorID, ProviderMessageID: status.MessageID, Status: status.Status,
			ErrorCode: status.ErrorCode, ErrorMessage: status.ErrorMsg,
		}).Error
	}
	ApplyStatus(m.DB, m.Hub, &item, status.Status, status.ErrorCode, status.ErrorMsg)
	return nil
}

// ApplyStatus moves a sent message (its queue item and source message)
// to status, if that's forward.
func ApplyStatus(db *gorm.DB, hub *websocket.Hub, item *models.MessageQueueItem, status, errCode, errMsg string) bool {
	applied := models.MsgStatusAdvances(item.Status, status)
	if applied {
		res := db.Model(&models.MessageQueueItem{}).Where("id = ? AND status = ?", item.ID, item.Status).Update("status", status)
		applied = res.RowsAffected == 1 // else changed meanwhile: the other change wins
	}
	detail := strings.TrimSpace(strings.Trim(errCode+" "+errMsg, " "))
	if !applied {
		if detail != "" {
			detail += " · "
		}
		detail += "not applied: the message is already " + item.Status
	}
	recordEvent(db, itemEvent(item, models.MsgEventStatus, status, detail, applied))
	if !applied {
		return false
	}
	if models.MsgStatusRank(status) == 3 {
		publishOutbound(db, item, events.MessageStatus, status, strings.TrimSpace(errMsg))
	}
	item.Status = status
	now := time.Now()
	if item.MessageID != nil {
		updates := map[string]interface{}{"status": status}
		switch status {
		case models.MsgStatusDelivered:
			updates["delivered_at"] = &now
		case models.MsgStatusFailed, models.MsgStatusUndeliverable:
			updates["error_code"] = errCode
			updates["error_message"] = errMsg
		}
		db.Model(&models.Message{}).Where("id = ?", *item.MessageID).Updates(updates)
	}
	if item.ChatMessageID != nil {
		updates := map[string]interface{}{"status": status}
		switch status {
		case models.MsgStatusDelivered:
			updates["delivered_at"] = &now
		case models.MsgStatusFailed, models.MsgStatusUndeliverable:
			updates["failed_reason"] = errMsg
		}
		db.Model(&models.ChatMessage{}).Where("id = ?", *item.ChatMessageID).Updates(updates)
	}
	if hub != nil {
		hub.BroadcastToTenant(item.TenantID, websocket.EventSMS, "status_update", map[string]interface{}{
			"queue_item_id":       item.ID,
			"provider_message_id": item.ProviderMessageID,
			"status":              status,
			"error_code":          errCode,
		})
	}
	return true
}
