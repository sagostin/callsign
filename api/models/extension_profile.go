package models

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// ExtensionProfile defines permission sets and call handling rules for extensions
type ExtensionProfile struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	// Tenant association
	TenantID uint   `json:"tenant_id" gorm:"index;not null"`
	Tenant   Tenant `json:"-" gorm:"foreignKey:TenantID"`

	// Profile info
	Name  string `json:"name" gorm:"not null"`
	Color string `json:"color" gorm:"default:'#6366f1'"` // Hex color for UI

	// Permissions stored as JSON
	Permissions ExtensionPermissions `json:"permissions" gorm:"type:jsonb;default:'{}'"`

	// Call handling overrides
	CallHandling CallHandlingOverride `json:"call_handling" gorm:"type:jsonb;default:'{}'"`

	// ClassOfServiceID names the calls its extensions may make, unless an
	// extension has a class of its own. Nil leaves it to the extension.
	ClassOfServiceID *uint `json:"class_of_service_id" gorm:"index"`
	// Tags count as tags of its extensions in routing rules.
	Tags []string `json:"tags" gorm:"serializer:json;type:text"`

	// What its extensions show outside, where they are and the account their
	// calls go on, for those that don't say themselves (WithProfile).
	OutboundCallerIDName    string `json:"outbound_caller_id_name"`
	OutboundCallerIDNumber  string `json:"outbound_caller_id_number"`
	EmergencyCallerIDNumber string `json:"emergency_caller_id_number"`
	LocationID              *uint  `json:"location_id" gorm:"index"`
	AccountCode             string `json:"account_code"`

	// The ring their phones play, and whose calls they may pick up, for those
	// that don't say themselves (WithProfile). See Extension.
	RingTone    string `json:"ring_tone"`
	CallGroup   string `json:"call_group"`
	PickupGroup string `json:"pickup_group"`
	// Calls at once and phones signed in, likewise. Nil isn't set.
	MaxCalls  *int `json:"max_calls"`
	MaxPhones *int `json:"max_phones"`
	// Where their phones may be, likewise (allowed_addresses.go).
	AllowedAddresses string `json:"allowed_addresses"`

	// Settings are values of inherited settings by "module.key", under the
	// extension's own and over the tenant's (profile_settings.go).
	Settings map[string]interface{} `json:"settings" gorm:"serializer:json;type:text"`

	// Extension count is computed, not stored
}

// ExtensionPermissions defines what an extension can do
type ExtensionPermissions struct {
	// OldOutbound and OldInternational are the switches profiles had before
	// they named a class of service. They count until ConvertProfileCalls
	// has turned them into one.
	OldOutbound      *bool `json:"outbound,omitempty"`
	OldInternational *bool `json:"international,omitempty"`

	Portal bool `json:"portal"`
	// Recording: whether its extensions' calls are recorded, both ways,
	// whatever they or the tenant set. Unset leaves it to them.
	Recording *bool `json:"recording,omitempty"`
	// Voicemail: whether its extensions have voicemail, whatever they set.
	// Unset leaves it to them.
	Voicemail *bool `json:"voicemail,omitempty"`
	// Monitor: may listen to, whisper on and barge into other extensions'
	// calls (*33, *34, *35). Off unless given.
	Monitor bool `json:"monitor"`
	// ForwardOutside: forwarding, follow me and call rules may send calls
	// to numbers outside the PBX (still within the extension's call
	// classes). Unset means yes.
	ForwardOutside *bool `json:"forward_outside,omitempty"`
	// DisabledFeatureCodes: feature codes (by ID) the profile's extensions
	// may not use. Every other code is allowed.
	DisabledFeatureCodes []uint `json:"disabled_feature_codes,omitempty"`
}

// CallHandlingOverride is what a profile decides about its extensions' call
// handling, besides its rules (see call_locks.go).
type CallHandlingOverride struct {
	// RingTimeout: how long the profile's extensions ring before no-answer
	// handling, unless the extension sets its own. Nil: the tenant's.
	RingTimeout *int `json:"ring_timeout,omitempty"`
	// LockRingTime: the extension's own ring time doesn't count.
	LockRingTime bool `json:"lock_ring_time,omitempty"`
	// Locked are the points of a call at which the extension's own rules and
	// settings are passed over.
	Locked []RuleEvent `json:"locked,omitempty"`
	// UsersEdit: users may change their call handling in the portal and with
	// star codes. Unset means yes.
	UsersEdit *bool `json:"users_edit,omitempty"`
}

// GORM Value/Scan for ExtensionPermissions
func (p ExtensionPermissions) Value() (driver.Value, error) {
	return json.Marshal(p)
}

func (p *ExtensionPermissions) Scan(value interface{}) error {
	if value == nil {
		*p = ExtensionPermissions{}
		return nil
	}
	b, err := jsonBytes(value)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, p)
}

// GORM Value/Scan for CallHandlingOverride
func (c CallHandlingOverride) Value() (driver.Value, error) {
	return json.Marshal(c)
}

func (c *CallHandlingOverride) Scan(value interface{}) error {
	if value == nil {
		*c = CallHandlingOverride{}
		return nil
	}
	b, err := jsonBytes(value)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, c)
}

// BeforeCreate generates UUID
func (ep *ExtensionProfile) BeforeCreate(tx *gorm.DB) error {
	ep.UUID = uuid.New()
	return nil
}

// jsonBytes reads a JSON column, which drivers return as bytes or text.
func jsonBytes(value interface{}) ([]byte, error) {
	switch v := value.(type) {
	case []byte:
		return v, nil
	case string:
		return []byte(v), nil
	}
	return nil, errors.New("type assertion to []byte failed")
}
