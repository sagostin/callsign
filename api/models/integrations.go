package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Connector is one outbound HTTP destination: a URL with its auth and
// signing secret. Event subscriptions (and later feature codes and the
// generic messaging connector) send through a connector instead of
// carrying their own URL.
type Connector struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	TenantID uint   `json:"tenant_id" gorm:"index;not null"`
	Name     string `json:"name" gorm:"not null"`
	Kind     string `json:"kind" gorm:"size:16;default:'http'"`
	URL      string `json:"url" gorm:"not null"`

	// Auth: none | bearer | basic | header. The secret is the token, the
	// password or the header's value, stored sealed (SealSecret).
	AuthType       string `json:"auth_type" gorm:"size:16;default:'none'"`
	AuthUsername   string `json:"auth_username,omitempty"`
	AuthHeaderName string `json:"auth_header_name,omitempty"`
	AuthSecretEnc  string `json:"-"`

	// Requests are signed with SigningSecret (CallSign-Signature). After a
	// rotation the previous secret also signs until PrevSecretUntil, so
	// receivers can switch over.
	SigningSecretEnc     string     `json:"-"`
	PrevSigningSecretEnc string     `json:"-"`
	PrevSecretUntil      *time.Time `json:"prev_secret_until,omitempty"`

	TimeoutMS int  `json:"timeout_ms" gorm:"default:5000"`
	Enabled   bool `json:"enabled" gorm:"default:true"`
}

// BeforeCreate generates the UUID.
func (c *Connector) BeforeCreate(tx *gorm.DB) error {
	if c.UUID == uuid.Nil {
		c.UUID = uuid.New()
	}
	return nil
}

// EventSubscription sends a tenant's events of some types to a
// connector.
type EventSubscription struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	TenantID    uint   `json:"tenant_id" gorm:"index;not null"`
	ConnectorID uint   `json:"connector_id" gorm:"index;not null"`
	Name        string `json:"name"`
	Path        string `json:"path"` // appended to the connector's URL

	// Events: types ("message.received") or a family ("message.*").
	Events []string `json:"events" gorm:"serializer:json;type:text"`
	// Numbers limits events to some of the tenant's numbers (E.164);
	// empty is all. Events with no number (none yet) always match.
	Numbers []string `json:"numbers" gorm:"serializer:json;type:text"`
	// ExternalCallsOnly leaves out call events about calls between the
	// tenant's own extensions.
	ExternalCallsOnly bool `json:"external_calls_only"`

	// Pull: nothing is sent; an API key with events:read reads the events
	// from GET /v1/events or its stream. ConnectorID is 0.
	Pull bool `json:"pull"`
	// LastReadAt is when the pull feed was last read (roughly).
	LastReadAt *time.Time `json:"last_read_at,omitempty"`

	Enabled bool `json:"enabled" gorm:"default:true"`

	// Health: after MaxConsecutiveDead dead deliveries in a row, or a 410
	// answer, the subscription turns itself off and says why.
	ConsecutiveDead int        `json:"consecutive_dead"`
	DisabledReason  string     `json:"disabled_reason,omitempty"`
	DisabledAt      *time.Time `json:"disabled_at,omitempty"`
}

// BeforeCreate generates the UUID.
func (s *EventSubscription) BeforeCreate(tx *gorm.DB) error {
	if s.UUID == uuid.Nil {
		s.UUID = uuid.New()
	}
	return nil
}

// EventOutbox holds an event until it's fanned out to subscriptions.
type EventOutbox struct {
	ID        uint      `gorm:"primaryKey"`
	CreatedAt time.Time `gorm:"index"`
	EventID   string    `gorm:"uniqueIndex;size:40;not null"` // evt_…, what receivers dedupe on
	TenantID  uint      `gorm:"index;not null"`
	Type      string    `gorm:"size:64;not null"`
	// OrderKey groups events that must arrive in order (one message's
	// events); Sequence numbers them.
	OrderKey  string   `gorm:"index;size:80"`
	Sequence  int      `gorm:"not null"`
	Numbers   []string `gorm:"serializer:json;type:text"` // for subscription filters
	Internal  bool     // a call between the tenant's own extensions
	Envelope  string   `gorm:"type:text;not null"` // the JSON sent
	FannedOut bool     `gorm:"index"`
	// Direct: sent to one connector (a feature code's request), not
	// published, so no feed reads it.
	Direct bool
}

// Delivery statuses.
const (
	DeliveryPending    = "pending"
	DeliveryRetry      = "retry"
	DeliveryDelivering = "delivering"
	DeliveryDelivered  = "delivered"
	DeliveryDead       = "dead"
)

// EventDelivery is one event going to one subscription.
type EventDelivery struct {
	ID             uint      `json:"id" gorm:"primaryKey"`
	CreatedAt      time.Time `json:"created_at" gorm:"index"`
	UpdatedAt      time.Time `json:"updated_at"`
	TenantID       uint      `json:"-" gorm:"index;not null"`
	OutboxID       uint      `json:"-" gorm:"index;not null"`
	SubscriptionID uint      `json:"subscription_id" gorm:"index;not null"`
	// A request sent straight to a connector (a feature code's), not
	// through a subscription: SubscriptionID is 0.
	ConnectorID uint   `json:"connector_id,omitempty" gorm:"index"`
	Path        string `json:"path,omitempty"`
	EventID     string `json:"event_id" gorm:"size:40"`
	EventType   string `json:"event_type" gorm:"size:64"`
	OrderKey    string `json:"-" gorm:"index;size:80"`

	Status        string     `json:"status" gorm:"size:16;index"`
	Attempts      int        `json:"attempts"`
	NextAttemptAt *time.Time `json:"next_attempt_at,omitempty" gorm:"index"`
	ClaimedUntil  *time.Time `json:"-"`
	GiveUpAt      time.Time  `json:"give_up_at"`

	LastAttemptAt *time.Time `json:"last_attempt_at,omitempty"`
	LastHTTP      int        `json:"last_http,omitempty"`
	LastError     string     `json:"last_error,omitempty"`
	LastResponse  string     `json:"last_response,omitempty"` // first 1 KB
	LastMS        int        `json:"last_ms,omitempty"`
	DeliveredAt   *time.Time `json:"delivered_at,omitempty"`
}

// migrateOutboxDirect marks the feature-code requests queued before
// Direct existed, so pull feeds don't show them.
func migrateOutboxDirect(db *gorm.DB) error {
	return RunOnce(db, "event_outbox_direct_v1", func(tx *gorm.DB) error {
		if !tx.Migrator().HasTable(&EventOutbox{}) {
			return nil
		}
		return tx.Model(&EventOutbox{}).Where("type = ?", "feature_code.request").Update("direct", true).Error
	})
}
