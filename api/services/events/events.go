// Package events delivers a tenant's events to its systems: code that
// raises an event writes it to the outbox (Publish), and a worker fans
// it out to matching subscriptions and posts it through each one's
// connector, signed, with retries, dead letters and redelivery.
package events

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"callsign/models"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// Event types.
const (
	MessageReceived      = "message.received"
	MessageSent          = "message.sent"
	MessageStatus        = "message.status"
	MessageOptOut        = "message.opt_out"
	CDRCreated           = "cdr.created"
	VoicemailReceived    = "voicemail.received"
	VoicemailTranscribed = "voicemail.transcribed"
	RecordingTranscribed = "recording.transcribed"
	VoicemailSummarized  = "voicemail.summarized"
	RecordingSummarized  = "recording.summarized"
	TestPing             = "test.ping"
	ScheduleCreated      = "schedule.created"
	ScheduleCancelled    = "schedule.cancelled"
	ScheduleCompleted    = "schedule.call_completed"
	ScheduleFailed       = "schedule.call_failed"
	ExtensionUpdated     = "extension.updated"
	CallStarted          = "call.started"
	CallRinging          = "call.ringing"
	CallAnswered         = "call.answered"
	CallHeld             = "call.held"
	CallResumed          = "call.resumed"
	CallTransferred      = "call.transferred"
	CallEnded            = "call.ended"
	CallEmergency        = "call.emergency"
	CallLimitReached     = "call.limit_reached"
	CallUpdated          = "call.updated"
	ExtensionReset       = "extension.reset"
)

// Catalogue lists the event types tenants can subscribe to, by family
// (the part before the dot; "message.*" takes them all).
var Catalogue = []struct {
	Type        string `json:"type"`
	Family      string `json:"family"`
	Description string `json:"description"`
}{
	{MessageReceived, "message", "A text or picture message arrived on one of your numbers."},
	{MessageSent, "message", "The carrier accepted a message you sent."},
	{MessageStatus, "message", "A sent message was delivered, or failed."},
	{MessageOptOut, "message", "Someone texted STOP (or START) to one of your numbers."},
	{CallStarted, "call", "A call started: who's calling whom, and which way (inbound, outbound or internal)."},
	{CallRinging, "call", "An extension, or an outside number, started ringing for a call."},
	{CallAnswered, "call", "A call was answered: by an extension, an outside number, or the phone system (voicemail, an IVR, a queue)."},
	{CallHeld, "call", "A call was put on hold."},
	{CallResumed, "call", "A call was taken off hold."},
	{CallTransferred, "call", "Someone on a call transferred it: who, and where to."},
	{CallEnded, "call", "A call ended, with how long it lasted and how it ended. Its call record follows as cdr.created."},
	{CallEmergency, "call", "Someone dialled an emergency number: who, where they are, and the number to call back."},
	{CallLimitReached, "call", "An extension, or the company, reached a limit on outside calls: which limit, and whether calls are refused now."},
	{CallUpdated, "call", "Someone changed the note or result of a call that had ended: its call record, with both."},
	{CDRCreated, "cdr", "A call ended: its call record, for billing and reports, with the note and result written during it."},
	{VoicemailReceived, "voicemail", "A caller left a voicemail message."},
	{VoicemailTranscribed, "voicemail", "A voicemail message was turned into text."},
	{RecordingTranscribed, "recording", "A call recording was turned into text, each side of the call named."},
	{VoicemailSummarized, "voicemail", "A voicemail message got an AI summary: who called, why, and how urgent."},
	{RecordingSummarized, "recording", "A call recording got an AI summary: what was said and agreed, with action items."},
	{ScheduleCreated, "schedule", "A wake-up, reminder or check-in call was set, from the portal, the API or a phone."},
	{ScheduleCancelled, "schedule", "A scheduled call was cancelled."},
	{ScheduleCompleted, "schedule", "A scheduled call was answered, confirmed or snoozed."},
	{ScheduleFailed, "schedule", "A scheduled call went unanswered after its last try, or couldn't ring."},
	{ExtensionUpdated, "extension", "An extension was renamed through the API."},
	{ExtensionReset, "extension", "An extension was reset (voicemail, PIN, forwarding, class of service...), listing what changed."},
}

// Envelope is what receivers get.
type Envelope struct {
	ID         string      `json:"id"`
	Type       string      `json:"type"`
	Version    int         `json:"version"`
	OccurredAt time.Time   `json:"occurred_at"`
	Tenant     TenantRef   `json:"tenant"`
	Sequence   int         `json:"sequence"`
	Data       interface{} `json:"data"`
}

// TenantRef names the tenant in an envelope.
type TenantRef struct {
	ID     uint   `json:"id"`
	Domain string `json:"domain"`
}

// Options are an event's routing details.
type Options struct {
	// OrderKey keeps events with the same key in order per subscription
	// ("message:<uuid>"), and numbers them.
	OrderKey string
	// Numbers are the tenant's numbers the event concerns, for
	// subscriptions limited to some numbers.
	Numbers []string
	// Internal marks a call between the tenant's own extensions, which
	// subscriptions for external calls only leave out.
	Internal bool
}

// NewEventID makes an event ID.
func NewEventID() string {
	b := make([]byte, 12)
	rand.Read(b)
	return "evt_" + hex.EncodeToString(b)
}

// Publish writes an event to the outbox. It's cheap and never sends
// anything itself; a failure is logged, never passed on, since an
// event mustn't stop what raised it. Nothing is written when the tenant
// has no enabled subscription for the type.
func Publish(db *gorm.DB, tenantID uint, typ string, data interface{}, opt Options) {
	if !hasSubscribers(db, tenantID, typ, opt.Numbers, opt.Internal) {
		return
	}
	seq := 1
	if opt.OrderKey != "" {
		var last models.EventOutbox
		if db.Select("sequence").Where("order_key = ?", opt.OrderKey).Order("sequence DESC").First(&last).Error == nil {
			seq = last.Sequence + 1
		}
	}
	env, body, err := newEnvelope(db, tenantID, typ, seq, data)
	if err != nil {
		log.WithError(err).WithField("type", typ).Warn("Could not encode an event")
		return
	}
	row := models.EventOutbox{EventID: env.ID, TenantID: tenantID, Type: typ, OrderKey: opt.OrderKey,
		Sequence: seq, Numbers: opt.Numbers, Internal: opt.Internal, Envelope: string(body)}
	if err := db.Create(&row).Error; err != nil {
		log.WithError(err).WithField("type", typ).Warn("Could not queue an event")
	}
}

func newEnvelope(db *gorm.DB, tenantID uint, typ string, seq int, data interface{}) (Envelope, []byte, error) {
	var t models.Tenant
	db.Select("id", "domain").First(&t, tenantID)
	env := Envelope{ID: NewEventID(), Type: typ, Version: 1, OccurredAt: time.Now().UTC(),
		Tenant: TenantRef{ID: tenantID, Domain: t.Domain}, Sequence: seq, Data: data}
	body, err := json.Marshal(env)
	return env, body, err
}

// Wants reports whether any enabled subscription of the tenant would
// take an event of this type about these numbers.
func Wants(db *gorm.DB, tenantID uint, typ string, numbers []string) bool {
	return hasSubscribers(db, tenantID, typ, numbers, false)
}

// hasSubscribers is a quick check so tenants without integrations (or
// with none for this event) pay nothing for it.
func hasSubscribers(db *gorm.DB, tenantID uint, typ string, numbers []string, internal bool) bool {
	var subs []models.EventSubscription
	db.Select("id", "events", "numbers", "external_calls_only").Where("tenant_id = ? AND enabled = ?", tenantID, true).Find(&subs)
	for _, s := range subs {
		if Takes(s, typ, numbers, internal) {
			return true
		}
	}
	return false
}

// Takes reports whether a subscription takes an event: its type, the
// numbers it concerns, and whether it's an internal call.
func Takes(s models.EventSubscription, typ string, numbers []string, internal bool) bool {
	return Matches(s.Events, typ) && numbersMatch(s.Numbers, numbers) && !(internal && s.ExternalCallsOnly)
}

// Matches reports whether a subscription's event list takes typ: the
// type itself, its family ("message.*") or "*".
func Matches(events []string, typ string) bool {
	for _, e := range events {
		if e == typ || e == "*" {
			return true
		}
		if strings.HasSuffix(e, ".*") && strings.HasPrefix(typ, strings.TrimSuffix(e, "*")) {
			return true
		}
	}
	return false
}

// numbersMatch reports whether an event concerns one of a
// subscription's numbers (or the subscription takes all).
func numbersMatch(filter, numbers []string) bool {
	if len(filter) == 0 || len(numbers) == 0 {
		return true
	}
	for _, f := range filter {
		for _, n := range numbers {
			if f == n {
				return true
			}
		}
	}
	return false
}

// Queue sends an event to one connector, not through subscriptions, with
// the outbox's retries (a feature code's request). It returns the event
// ID.
func Queue(db *gorm.DB, tenantID, connectorID uint, path, typ string, data interface{}) (string, error) {
	env, body, err := newEnvelope(db, tenantID, typ, 1, data)
	if err != nil {
		return "", err
	}
	now := time.Now()
	err = db.Transaction(func(tx *gorm.DB) error {
		row := models.EventOutbox{EventID: env.ID, TenantID: tenantID, Type: typ, Sequence: 1, Envelope: string(body), FannedOut: true, Direct: true}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		// No next attempt time: due at once, whatever the worker's clock.
		return tx.Create(&models.EventDelivery{TenantID: tenantID, OutboxID: row.ID, ConnectorID: connectorID, Path: path,
			EventID: env.ID, EventType: typ, Status: models.DeliveryPending, GiveUpAt: now.Add(giveUpAfter)}).Error
	})
	return env.ID, err
}

// Call sends an event to a connector now and waits for the answer, up to
// timeout, for a caller who is waiting. The attempt is kept in the
// delivery log; it isn't retried.
func Call(db *gorm.DB, tenantID uint, c *models.Connector, path, typ string, data interface{}, timeout time.Duration) (Result, string) {
	return CallHiding(db, tenantID, c, path, typ, data, data, "", timeout)
}

// TypeCodeCheck is a question about an account code (services/codecheck).
const TypeCodeCheck = "account_code.check"

// Hidden stands in for a secret in what's kept.
const Hidden = "••••"

// CallHiding is Call for data with a secret in it. The delivery log keeps
// kept instead of data, and the answer without the secret.
func CallHiding(db *gorm.DB, tenantID uint, c *models.Connector, path, typ string, data, kept interface{}, secret string, timeout time.Duration) (Result, string) {
	env, body, err := newEnvelope(db, tenantID, typ, 1, data)
	if err != nil {
		return Result{Error: err.Error()}, ""
	}
	env.Data = kept
	keep, err := json.Marshal(env)
	if err != nil {
		return Result{Error: err.Error()}, ""
	}
	hide := func(s string) string {
		if secret == "" {
			return s
		}
		return strings.ReplaceAll(s, secret, Hidden)
	}
	now := time.Now()
	r := Post(c, Request{Path: path, Body: body, EventID: env.ID, EventType: typ, Attempt: 1, Timeout: timeout}, now)
	row := models.EventOutbox{EventID: env.ID, TenantID: tenantID, Type: typ, Sequence: 1, Envelope: string(keep), FannedOut: true, Direct: true}
	if db.Create(&row).Error == nil {
		d := models.EventDelivery{TenantID: tenantID, OutboxID: row.ID, ConnectorID: c.ID, Path: path, EventID: env.ID,
			EventType: typ, Status: models.DeliveryDead, Attempts: 1, GiveUpAt: now, LastAttemptAt: &now,
			LastHTTP: r.Status, LastError: hide(r.Error), LastResponse: hide(r.Response), LastMS: r.MS}
		if r.OK() {
			d.Status, d.DeliveredAt = models.DeliveryDelivered, &now
		}
		db.Create(&d)
	}
	return r, env.ID
}
