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
	// FetchMediaNow fetches inbound media before returning, not in the
	// background (tests).
	FetchMediaNow bool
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
	m.Queue.MediaLink = m.MediaLink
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
	// AutoReply: an automatic answer to a keyword (STOP, HELP), or an
	// emergency alert (which checks the opt-out itself), sent
	// despite an opt-out or the plan's limits.
	AutoReply bool
	// Emergency: an alert that someone dialled an emergency number, sent
	// even with texting turned off.
	Emergency bool
}

// ErrTextingOff: the tenant has the texting module turned off.
var ErrTextingOff = errors.New("texting is turned off for this tenant")

// Send queues a message from one of the tenant's SMS numbers. The
// provider comes from the number, never from the caller.
func (m *Manager) Send(o Outbound) error {
	if !o.Emergency && !models.ModuleEnabled(m.DB, o.TenantID, models.ModuleTexting) {
		return ErrTextingOff
	}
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
// person would be refused: texting is off, they opted out, or the plan's limit is
// reached. Send checks again; this lets callers refuse before storing
// anything.
func (m *Manager) CheckSend(tenantID uint, from, to string) error {
	if !models.ModuleEnabled(m.DB, tenantID, models.ModuleTexting) {
		return ErrTextingOff
	}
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
	if len(in.Recipients) > 1 {
		in.To = m.ourRecipient(conn, in.Recipients, in.To)
	}
	if err := m.routeInbound(conn, in.To, in.From, in.Body, in.MessageID, in.MediaURLs); err != nil {
		return false, err
	}
	if len(in.Recipients) > 1 {
		m.noteGroupText(in)
	}
	return false, nil
}

// InboundTenant is whose number a text came in on, 0 if it's nobody's.
func (m *Manager) InboundTenant(conn *models.MessagingProvider, in *InboundMessage) uint {
	to := in.To
	if len(in.Recipients) > 1 {
		to = m.ourRecipient(conn, in.Recipients, in.To)
	}
	var dest models.Destination
	m.DB.Select("tenant_id").Where("destination_number IN ? AND sms_enabled = true", NumberCandidates(to)).Limit(1).Find(&dest)
	return dest.TenantID
}

// ourRecipient picks, from a group text's recipients, the number of
// ours it reached (the connector's tenant's, for a tenant connector).
func (m *Manager) ourRecipient(conn *models.MessagingProvider, recipients []string, fallback string) string {
	for _, r := range recipients {
		q := m.DB.Model(&models.Destination{}).Where("destination_number IN ? AND sms_enabled = true", NumberCandidates(r))
		if conn != nil && conn.TenantID != nil {
			q = q.Where("tenant_id = ?", *conn.TenantID)
		}
		var n int64
		if q.Count(&n); n > 0 {
			return r
		}
	}
	return fallback
}

// noteGroupText adds a note to the thread a group text went to: group
// texts aren't supported, so replies reach only the sender.
func (m *Manager) noteGroupText(in *InboundMessage) {
	var dest models.Destination
	if m.DB.Where("destination_number IN ? AND sms_enabled = true", NumberCandidates(in.To)).First(&dest).Error != nil {
		return
	}
	from := E164(m.DB, dest.TenantID, in.From)
	var thread models.ChatThread
	if m.DB.Where("tenant_id = ? AND channel = ? AND local_number = ? AND remote_number = ?", dest.TenantID, models.ChannelSMS, dest.DestinationNumber, from).
		First(&thread).Error != nil {
		return
	}
	var others []string
	for _, r := range in.Recipients {
		if n := E164(m.DB, dest.TenantID, r); n != dest.DestinationNumber && n != from {
			others = append(others, n)
		}
	}
	body := fmt.Sprintf("That was a group text, also sent to %s. Group texts aren't supported yet: replies go only to %s.", strings.Join(others, ", "), from)
	m.DB.Create(&models.ChatMessage{TenantID: dest.TenantID, ThreadID: thread.ID, SenderType: "system", Body: body, Status: "delivered"})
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
	// With texting off a text is only kept (and a STOP honoured), so it
	// isn't lost: the inbox has it once texting is on again.
	quiet := !models.ModuleEnabled(m.DB, tenantID, models.ModuleTexting)
	m.handleKeyword(conn, tenantID, toNumber, fromNumber, body, quiet)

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
	case !quiet && m.integrationsOnly(&dest, tenantID, toNumber):
		// Handed to the tenant's integrations only: CallSign keeps no
		// conversation.
		publishInbound(m.DB, tenantID, uuid.New().String(), externalID, fromNumber, toNumber, body, len(mediaURLs), nil, time.Now())
	case dest.SMSMode == "shared" || dest.SMSMode == "dedicated":
		err = m.routeToThread(ref, connID(conn), tenantID, &dest, toNumber, fromNumber, body, externalID, senderName, contactID, mediaURLs, quiet)
	default:
		return fmt.Errorf("SMS mode '%s' not supported for destination %s", dest.SMSMode, toNumber)
	}
	if err == nil && !quiet && strings.TrimSpace(dest.SMSEmailTo) != "" {
		m.emailInbound(ref, dest.SMSEmailTo, fromNumber, senderName, E164(m.DB, tenantID, toNumber), body, mediaURLs)
	}
	return err
}

// routeToThread files an inbound text in the thread for the number and
// the sender, one per outside person, for shared and personal numbers
// alike (docs/SHARED_INBOX_DESIGN.md §2.2). A personal number needs its
// owner first. quiet keeps the text without telling anyone.
func (m *Manager) routeToThread(ref *models.MessageEvent, connectorID, tenantID uint, dest *models.Destination, toNumber, fromNumber, body, externalID, senderName string, contactID *uint, mediaURLs []string, quiet bool) error {
	members := NumberMembers(m.DB, tenantID, dest.ID)
	personal := dest.SMSMode == "dedicated"
	if personal && len(members) == 0 {
		return fmt.Errorf("personal number %s has no owner yet", dest.DestinationNumber)
	}

	thread, err := m.textThread(tenantID, dest, fromNumber, contactID)
	if err != nil {
		return err
	}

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
	ctx := map[string]interface{}{"thread_id": thread.ID, "thread": ThreadRef(thread.UUID.String()), "sender_type": "contact"}
	if personal {
		ctx["extension_id"] = members[0]
	}
	if !quiet {
		publishInbound(m.DB, tenantID, msg.UUID.String(), externalID, fromNumber, toNumber, body, len(mediaURLs), ctx, msg.CreatedAt)
	}

	m.storeMediaAttachments(tenantID, msg.ID, mediaURLs)

	// A new text reopens the thread.
	now := time.Now()
	m.DB.Model(thread).Updates(map[string]interface{}{"last_message_at": &now, "status": "open", "resolved_at": nil})

	if quiet {
		return nil
	}
	m.notifyInbox(tenantID, dest.DestinationNumber, "new_message", map[string]interface{}{
		"thread_id":   thread.ID,
		"message_id":  msg.ID,
		"sender_name": senderName,
		"sender_type": "contact",
		"body":        body,
		"channel":     "sms",
		"shared":      !personal,
		"from":        fromNumber,
		"to":          dest.DestinationNumber,
	})
	return nil
}

// textThread finds the texting thread between one of the tenant's numbers
// and an outside person, however the number was written when it began, or
// starts one.
func (m *Manager) textThread(tenantID uint, dest *models.Destination, remote string, contactID *uint) (*models.ChatThread, error) {
	forms := NumberCandidates(dest.DestinationNumber)
	var thread models.ChatThread
	err := m.DB.Where("tenant_id = ? AND channel IN ? AND remote_number = ? AND (local_number IN ? OR group_sms_number IN ?)",
		tenantID, []string{models.ChannelSMS, models.ChannelMMS}, remote, forms, forms).Order("id").First(&thread).Error
	if err == nil {
		return &thread, nil
	}
	if err != gorm.ErrRecordNotFound {
		return nil, fmt.Errorf("failed to find thread: %w", err)
	}
	thread = models.ChatThread{
		TenantID:     tenantID,
		Channel:      models.ChannelSMS,
		LocalNumber:  dest.DestinationNumber,
		RemoteNumber: remote,
		ContactID:    contactID,
		Status:       "open",
	}
	if err := m.DB.Create(&thread).Error; err != nil {
		return nil, fmt.Errorf("failed to create thread: %w", err)
	}
	return &thread, nil
}

// TextThread is textThread for a send that starts a conversation.
func (m *Manager) TextThread(tenantID uint, dest *models.Destination, remote string) (*models.ChatThread, error) {
	return m.textThread(tenantID, dest, E164(m.DB, tenantID, remote), nil)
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
