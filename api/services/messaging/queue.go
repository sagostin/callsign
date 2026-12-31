package messaging

import (
	"callsign/models"
	"callsign/services/events"
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// QueueWorker processes outbound messages from the message queue
type QueueWorker struct {
	db        *gorm.DB
	mu        sync.RWMutex
	providers map[uint]SMSProvider // connector ID -> adapter
	// MediaLink makes the public URL a carrier fetches a stored
	// attachment from. Nil: stored attachments can't be sent.
	MediaLink func(attachmentID uint) (string, error)
	lastPurge time.Time
	cancel    context.CancelFunc
	stopped   chan struct{}
}

// NewQueueWorker creates a new queue worker
func NewQueueWorker(db *gorm.DB, providers map[uint]SMSProvider) *QueueWorker {
	if providers == nil {
		providers = map[uint]SMSProvider{}
	}
	return &QueueWorker{
		db:        db,
		providers: providers,
		stopped:   make(chan struct{}),
	}
}

// Start begins processing the message queue
func (w *QueueWorker) Start() {
	ctx, cancel := context.WithCancel(context.Background())
	w.cancel = cancel

	go func() {
		defer close(w.stopped)
		log.Info("Message queue worker started")

		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				log.Info("Message queue worker stopping")
				return
			case <-ticker.C:
				w.processBatch(ctx)
			}
		}
	}()
}

// Stop gracefully stops the queue worker
func (w *QueueWorker) Stop() {
	if w.cancel != nil {
		w.cancel()
		<-w.stopped
	}
}

// SetProviders replaces the adapters (after a connector changes).
func (w *QueueWorker) SetProviders(p map[uint]SMSProvider) {
	w.mu.Lock()
	w.providers = p
	w.mu.Unlock()
}

// Provider is the adapter for a connector.
func (w *QueueWorker) Provider(id uint) (SMSProvider, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p, ok := w.providers[id]
	return p, ok
}

// lease is how long a worker holds an item it's sending.
const lease = 2 * time.Minute

// processBatch claims due items and sends them. Each item is claimed
// with a conditional update (as the fax worker does), so with several
// API replicas only one sends it. An item whose worker died mid-send is
// claimed again once its lease runs out.
func (w *QueueWorker) processBatch(ctx context.Context) {
	now := time.Now()
	w.failAbandoned(now)
	w.purgeEvents(now)
	var items []models.MessageQueueItem
	result := models.Here(w.db, "tenant_id").Where(dueItems, models.MsgStatusPending, models.MsgStatusRetry, now, models.MsgStatusProcessing, now).
		Order("id ASC").Limit(10).Find(&items)
	if result.Error != nil {
		log.Errorf("Queue worker: failed to fetch items: %v", result.Error)
		return
	}
	for _, item := range items {
		select {
		case <-ctx.Done():
			return
		default:
		}
		if w.claim(&item, now) {
			w.processItem(ctx, item)
		}
	}
}

// dueItems: waiting, due for a retry, or abandoned mid-send (lease run
// out with no carrier ID recorded), with attempts left, and first in
// its conversation: no earlier item from the same number to the same
// number through the same connector is still waiting, retrying or being
// sent. A head that fails for good lets the next one go.
const dueItems = `attempts < max_attempts AND (status = ? OR (status = ? AND (next_retry_at IS NULL OR next_retry_at <= ?)) OR
	(status = ? AND claimed_until < ? AND (provider_message_id IS NULL OR provider_message_id = '')))
	AND NOT EXISTS (SELECT 1 FROM message_queue_items e WHERE e.provider_id = message_queue_items.provider_id
		AND e.from_number = message_queue_items.from_number AND e.to_number = message_queue_items.to_number
		AND e.id < message_queue_items.id AND e.deleted_at IS NULL AND e.status IN ('pending', 'retry', 'processing'))`

// failAbandoned fails items whose worker died mid-send on their last
// attempt: nothing would claim them again.
func (w *QueueWorker) failAbandoned(now time.Time) {
	var items []models.MessageQueueItem
	w.db.Where("status = ? AND claimed_until < ? AND attempts >= max_attempts AND (provider_message_id IS NULL OR provider_message_id = '')",
		models.MsgStatusProcessing, now).Limit(50).Find(&items)
	for i := range items {
		res := w.db.Model(&models.MessageQueueItem{}).Where("id = ? AND status = ? AND claimed_until < ?", items[i].ID, models.MsgStatusProcessing, now).
			Updates(map[string]interface{}{"status": models.MsgStatusFailed, "last_error": "The send was interrupted", "processed_at": now, "claimed_until": nil})
		if res.RowsAffected == 1 {
			w.updateSourceMessageStatus(&items[i], models.MsgStatusFailed, "", "The send was interrupted")
			recordEvent(w.db, itemEvent(&items[i], models.MsgEventAttempt, models.MsgStatusFailed, "The send was interrupted", true))
			publishOutbound(w.db, &items[i], events.MessageStatus, models.MsgStatusFailed, "The send was interrupted")
		}
	}
}

// claim takes an item for this worker; false when another took it first.
func (w *QueueWorker) claim(item *models.MessageQueueItem, now time.Time) bool {
	until := now.Add(lease)
	res := w.db.Model(&models.MessageQueueItem{}).
		Where("id = ? AND status = ? AND attempts = ? AND (claimed_until IS NULL OR claimed_until < ?)", item.ID, item.Status, item.Attempts, now).
		Updates(map[string]interface{}{"status": models.MsgStatusProcessing, "attempts": item.Attempts + 1, "claimed_until": until})
	if res.RowsAffected != 1 {
		return false
	}
	item.Status, item.Attempts, item.ClaimedUntil = models.MsgStatusProcessing, item.Attempts+1, &until
	return true
}

// processItem sends a single claimed message via its provider.
func (w *QueueWorker) processItem(ctx context.Context, item models.MessageQueueItem) {
	logger := log.WithFields(log.Fields{
		"queue_item_id": item.ID,
		"from":          item.FromNumber,
		"to":            item.ToNumber,
		"provider_id":   item.ProviderID,
		"attempt":       item.Attempts,
	})

	provider, ok := w.Provider(item.ProviderID)
	if !ok {
		logger.Error("Provider not found for queue item")
		recordEvent(w.db, itemEvent(&item, models.MsgEventAttempt, models.MsgStatusFailed, "The connector is disabled or not set up", true))
		w.failItem(&item, "The connector is disabled or not set up")
		return
	}

	req := SendRequest{From: item.FromNumber, To: item.ToNumber, Body: item.Body, Ref: item.UUID.String(), TenantID: item.TenantID}
	if item.HasMedia {
		media, err := w.loadMedia(&item)
		if err == nil && len(media) == 0 {
			err = errAttachmentsGone
		}
		if errors.Is(err, ErrNoPublicURL) || errors.Is(err, errAttachmentsGone) {
			// Retrying won't help: sending the text without its pictures
			// would be wrong, so it fails with the reason.
			why := "Can't send the pictures: " + err.Error()
			recordEvent(w.db, itemEvent(&item, models.MsgEventAttempt, models.MsgStatusFailed, why, true))
			w.failItem(&item, why)
			return
		}
		if err != nil {
			logger.WithError(err).Error("Failed to load media for queue item")
			w.retryOrFail(&item, fmt.Sprintf("media load error: %v", err))
			return
		}
		for _, md := range media {
			req.MediaURLs = append(req.MediaURLs, md.URL)
		}
		req.Media = media // links with their type and name, no data
	}

	sendCtx, cancel := context.WithTimeout(ctx, lease/2)
	defer cancel()
	var resp *SendResponse
	var err error
	started := time.Now()
	if item.HasMedia && len(req.MediaURLs) > 0 {
		resp, err = provider.SendMMS(sendCtx, req)
	} else {
		resp, err = provider.SendSMS(sendCtx, req)
	}
	LogConnectorRequest(w.db, sendLog(&item, resp, err), started)
	if err != nil {
		if IsPermanent(err) {
			logger.WithError(err).Warn("Carrier refused the message")
			recordEvent(w.db, itemEvent(&item, models.MsgEventAttempt, models.MsgStatusFailed, err.Error(), true))
			w.failItem(&item, err.Error())
		} else {
			logger.WithError(err).Error("Failed to send message")
			next := models.MsgStatusRetry
			if item.Attempts >= item.MaxAttempts {
				next = models.MsgStatusFailed
			}
			recordEvent(w.db, itemEvent(&item, models.MsgEventAttempt, next, err.Error(), true))
			w.retryOrFail(&item, err.Error())
		}
		return
	}

	now := time.Now()
	w.db.Model(&item).Updates(map[string]interface{}{
		"status":              models.MsgStatusSent,
		"provider_message_id": resp.MessageID,
		"processed_at":        &now,
		"claimed_until":       nil,
	})
	item.Status, item.ProviderMessageID = models.MsgStatusSent, resp.MessageID
	w.updateSourceMessageStatus(&item, models.MsgStatusSent, resp.MessageID)
	recordEvent(w.db, itemEvent(&item, models.MsgEventAttempt, models.MsgStatusSent, "carrier ID "+resp.MessageID, true))
	publishOutbound(w.db, &item, events.MessageSent, models.MsgStatusSent, "")

	// Delivery reports that arrived before this point.
	var early []models.MessageStatusPending
	w.db.Where("provider_message_id = ? AND connector_id = ?", resp.MessageID, item.ProviderID).Order("id").Find(&early)
	for _, e := range early {
		ApplyStatus(w.db, nil, &item, e.Status, e.ErrorCode, e.ErrorMessage)
	}
	if len(early) > 0 {
		w.db.Where("provider_message_id = ? AND connector_id = ?", resp.MessageID, item.ProviderID).Delete(&models.MessageStatusPending{})
	}

	logger.WithField("provider_message_id", resp.MessageID).Info("Message sent successfully")
}

// retryOrFail either schedules a retry or marks as permanently failed
func (w *QueueWorker) retryOrFail(item *models.MessageQueueItem, errMsg string) {
	if item.Attempts >= item.MaxAttempts {
		w.failItem(item, errMsg)
		return
	}

	// Exponential backoff: 30s, 2m, 10m
	delays := []time.Duration{30 * time.Second, 2 * time.Minute, 10 * time.Minute}
	delay := delays[len(delays)-1]
	if item.Attempts >= 1 && item.Attempts-1 < len(delays) {
		delay = delays[item.Attempts-1]
	}
	// Apply jitter
	jitter := time.Duration(float64(delay) * 0.1 * math.Abs(float64(time.Now().UnixNano()%100)/100.0))
	nextRetry := time.Now().Add(delay + jitter)

	w.db.Model(item).Updates(map[string]interface{}{
		"status":        models.MsgStatusRetry,
		"last_error":    errMsg,
		"next_retry_at": &nextRetry,
		"claimed_until": nil,
	})
}

// failItem permanently marks an item as failed
func (w *QueueWorker) failItem(item *models.MessageQueueItem, errMsg string) {
	now := time.Now()
	w.db.Model(item).Updates(map[string]interface{}{
		"status":        models.MsgStatusFailed,
		"last_error":    errMsg,
		"processed_at":  &now,
		"claimed_until": nil,
	})

	w.updateSourceMessageStatus(item, models.MsgStatusFailed, "", errMsg)
	publishOutbound(w.db, item, events.MessageStatus, models.MsgStatusFailed, errMsg)
}

// updateSourceMessageStatus updates the original Message or ChatMessage status
func (w *QueueWorker) updateSourceMessageStatus(item *models.MessageQueueItem, status, providerMsgID string, why ...string) {
	errMsg := strings.Join(why, "")
	if item.MessageID != nil {
		updates := map[string]interface{}{"status": status}
		if providerMsgID != "" {
			updates["external_id"] = providerMsgID
		}
		if status == "sent" {
			now := time.Now()
			updates["sent_at"] = &now
		}
		if status == models.MsgStatusFailed {
			updates["error_message"] = errMsg
		}
		w.db.Model(&models.Message{}).Where("id = ?", *item.MessageID).Updates(updates)
	}

	if item.ChatMessageID != nil {
		updates := map[string]interface{}{"status": status}
		if providerMsgID != "" {
			updates["external_id"] = providerMsgID
		}
		if status == models.MsgStatusFailed {
			updates["failed_reason"] = errMsg
		}
		w.db.Model(&models.ChatMessage{}).Where("id = ?", *item.ChatMessageID).Updates(updates)
	}
}

var errAttachmentsGone = errors.New("its attachments are no longer stored")

// loadMedia lists a queue item's attachments as the links carriers fetch
// them from.
func (w *QueueWorker) loadMedia(item *models.MessageQueueItem) ([]MediaItem, error) {
	var urls []MediaItem

	if item.ChatMessageID != nil {
		var attachments []models.ChatAttachment
		if err := w.db.Where("message_id = ?", *item.ChatMessageID).Find(&attachments).Error; err != nil {
			return nil, err
		}
		for _, att := range attachments {
			switch {
			case att.DataBase64 != "": // stored here: a signed link to it
				if w.MediaLink == nil {
					return nil, ErrNoPublicURL
				}
				link, err := w.MediaLink(att.ID)
				if err != nil {
					return nil, err
				}
				urls = append(urls, MediaItem{URL: link, ContentType: att.ContentType, FileName: att.FileName, Size: int(att.FileSize)})
			case att.ExternalURL != "":
				urls = append(urls, MediaItem{URL: att.ExternalURL, ContentType: att.ContentType, FileName: att.FileName})
			}
		}
	}

	if item.MessageID != nil {
		var media []models.MessageMedia
		if err := w.db.Where("message_id = ?", *item.MessageID).Find(&media).Error; err != nil {
			return nil, err
		}
		for _, m := range media {
			if m.ExternalURL != "" {
				urls = append(urls, MediaItem{URL: m.ExternalURL, ContentType: m.ContentType, FileName: m.FileName})
			}
		}
	}

	return urls, nil
}

// Enqueue adds a new message to the outbound queue
func (w *QueueWorker) Enqueue(tenantID, providerID uint, from, to, body string, hasMedia bool, messageID, chatMessageID *uint) error {
	return w.enqueue(models.MessageQueueItem{TenantID: tenantID, ProviderID: providerID, FromNumber: from, ToNumber: to, Body: body,
		HasMedia: hasMedia, MessageID: messageID, ChatMessageID: chatMessageID})
}

func (w *QueueWorker) enqueue(o models.MessageQueueItem) error {
	tenantID, providerID, from, to, body, hasMedia, messageID, chatMessageID := o.TenantID, o.ProviderID, o.FromNumber, o.ToNumber, o.Body, o.HasMedia, o.MessageID, o.ChatMessageID
	item := models.MessageQueueItem{
		AutoReply:     o.AutoReply,
		TenantID:      tenantID,
		ProviderID:    providerID,
		FromNumber:    from,
		ToNumber:      to,
		Body:          body,
		HasMedia:      hasMedia,
		Status:        "pending",
		MaxAttempts:   3,
		MessageID:     messageID,
		ChatMessageID: chatMessageID,
	}

	if err := w.db.Create(&item).Error; err != nil {
		return fmt.Errorf("failed to enqueue message: %w", err)
	}
	recordEvent(w.db, itemEvent(&item, models.MsgEventAccepted, models.MsgStatusPending, "from "+from+" to "+to, true))

	log.WithFields(log.Fields{
		"queue_item_id": item.ID,
		"from":          from,
		"to":            to,
	}).Info("Message enqueued for delivery")

	return nil
}
