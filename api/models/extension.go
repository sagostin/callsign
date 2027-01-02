package models

import (
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

// Extension represents a phone extension/user in the system
type Extension struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	// Tenant association
	TenantID uint   `json:"tenant_id" gorm:"index;not null"`
	Tenant   Tenant `json:"-" gorm:"foreignKey:TenantID"`

	// Basic extension info
	Extension   string `json:"extension" gorm:"index;not null"` // e.g., "1001"
	NumberAlias string `json:"number_alias"`                    // Alternative number
	Password    string `json:"-" gorm:"not null"`               // SIP password for physical devices (never expose)
	WebPassword string `json:"-"`                               // Bcrypt-hashed login password for web/app portal
	Enabled     bool   `json:"enabled" gorm:"default:true"`

	// User context (domain for call routing)
	UserContext string `json:"user_context"` // Usually the tenant domain
	Domain      string `json:"domain"`       // SIP domain

	// Caller ID
	EffectiveCallerIDName   string `json:"effective_caller_id_name"`
	EffectiveCallerIDNumber string `json:"effective_caller_id_number"`
	OutboundCallerIDName    string `json:"outbound_caller_id_name"`
	OutboundCallerIDNumber  string `json:"outbound_caller_id_number"`
	EmergencyCallerIDName   string `json:"emergency_caller_id_name"`
	EmergencyCallerIDNumber string `json:"emergency_caller_id_number"`

	// Call settings
	CallTimeout *int   `json:"call_timeout"` // nil inherits call_handling.ring_timeout
	TollAllow   string `json:"toll_allow"`   // e.g., "domestic,local,emergency"
	// ClassOfServiceID names the calls this extension may make; when set it
	// decides toll_allow over the profile's class and TollAllow.
	ClassOfServiceID *uint `json:"class_of_service_id" gorm:"index"`

	// Tags are labels the tenant chooses (room, lobby, sales). API keys
	// and settings can target them; CallSign gives no tag a meaning.
	Tags []string `json:"tags" gorm:"serializer:json;type:text"`

	// Call forwarding
	ForwardAllEnabled     bool   `json:"forward_all_enabled" gorm:"default:false"`
	ForwardAllDestination string `json:"forward_all_destination"`
	// These three are nil to follow the tenant's default (see forwarding.go).
	ForwardBusyEnabled                  *bool  `json:"forward_busy_enabled"`
	ForwardBusyDestination              string `json:"forward_busy_destination"`
	ForwardNoAnswerEnabled              *bool  `json:"forward_no_answer_enabled"`
	ForwardNoAnswerDestination          string `json:"forward_no_answer_destination"`
	ForwardUserNotRegisteredEnabled     *bool  `json:"forward_user_not_registered_enabled"`
	ForwardUserNotRegisteredDestination string `json:"forward_user_not_registered_destination"`

	// Do Not Disturb
	DoNotDisturb bool `json:"do_not_disturb" gorm:"default:false"`

	// The status its user picked in the portal, their note with it and when
	// they end (user_status.go).
	UserStatus  string     `json:"user_status"`
	StatusNote  string     `json:"status_note"`
	StatusUntil *time.Time `json:"status_until" gorm:"index"`
	// SavedStatuses are those they keep to pick again. Theirs alone.
	SavedStatuses SavedStatuses `json:"-" gorm:"type:jsonb;default:'[]'"`

	// FaxLine marks an extension that is a fax machine (on an ATA port):
	// its calls to outside numbers go through the fax module, which
	// bridges them to the carrier with T.38 gatewaying.
	FaxLine bool `json:"fax_line" gorm:"default:false"`

	// Voicemail
	VoicemailEnabled  bool   `json:"voicemail_enabled" gorm:"default:true"`
	VoicemailPassword string `json:"-"` // Voicemail PIN
	VoicemailMailTo   string `json:"voicemail_mail_to"`
	VoicemailFile     string `json:"voicemail_file"` // Greeting file

	// Follow Me
	FollowMeEnabled     bool   `json:"follow_me_enabled" gorm:"default:false"`
	FollowMeDestination string `json:"follow_me_destination"` // first number of the list, for older readers
	// FollowMeDestinations is the numbers follow me rings, each with a delay
	// and ring time (models/follow_me.go).
	FollowMeDestinations FollowMeTargets `json:"follow_me_destinations" gorm:"type:jsonb;default:'[]'"`

	// Ring Strategy (for registered devices)
	RingStrategy      string `json:"ring_strategy" gorm:"default:simultaneous"` // "simultaneous" or "sequential"
	RingDeviceOrder   string `json:"ring_device_order"`                         // JSON array of device order with timeouts
	NoAnswerAction    string `json:"no_answer_action" gorm:"default:voicemail"` // "voicemail", "forward", "hangup", "queue"
	NoAnswerForwardTo string `json:"no_answer_forward_to"`                      // Number to forward to if no answer

	// Recording
	// Automatic recording of the calls it receives and makes: the
	// extension's own recording.automatic. Both nil inherits the tenant's.
	RecordInbound  *bool `json:"record_inbound"`
	RecordOutbound *bool `json:"record_outbound"`
	// TranscribeRecordings is the extension's own transcription.recording_auto;
	// nil inherits the tenant's.
	TranscribeRecordings *bool `json:"transcribe_recordings"`
	// TranscribeLive is the extension's own transcription.live_auto; nil
	// inherits the tenant's.
	TranscribeLive *bool `json:"transcribe_live"`

	// How many calls it may be on at once, and how many phones may sign in
	// with its password. Nil is the profile's, 0 no limit
	// (extension_limits.go).
	MaxCalls  *int `json:"max_calls"`
	MaxPhones *int `json:"max_phones"`

	// Account code for billing
	AccountCode string `json:"account_code"`

	// E911 Location — assigns the extension to a physical location
	// Inherits emergency caller ID from the location's linked system number
	LocationID *uint     `json:"location_id" gorm:"index"`
	Location   *Location `json:"location,omitempty" gorm:"foreignKey:LocationID"`

	// SiteID is the office it belongs to (site.go), nil for none.
	SiteID *uint `json:"site_id" gorm:"index"`

	// MWI (Message Waiting Indicator) account
	MWIAccount string `json:"mwi_account"`

	// Hold music per extension
	HoldMusic string `json:"hold_music"`

	// Language is the sound pack this extension hears (fr/ca/june), "" to
	// inherit.
	Language string `json:"language"`

	// SIP/NAT settings
	SIPForceContact string `json:"sip_force_contact"` // NDLB-connectile-dysfunction, etc.
	SIPForceExpires int    `json:"sip_force_expires"` // Force re-registration interval

	// AllowedAddresses are where its phones may be: "" for its profile's
	// (allowed_addresses.go).
	AllowedAddresses string `json:"allowed_addresses"`

	// DeviceConfigs are settings it adds to devices it's on, by type
	// (device_additions.go). They're for those who manage devices.
	DeviceConfigs []DeviceConfig `json:"-" gorm:"serializer:json;type:text"`

	// Call groups
	// RingTone is a ring tone name (ring_tone.go) sent with calls to this
	// extension that don't come with one from a number or ring group.
	RingTone    string `json:"ring_tone"`
	CallGroup   string `json:"call_group"`   // Group for pickup
	PickupGroup string `json:"pickup_group"` // Group to pickup from

	// Directory
	DirectoryFirstName    string `json:"directory_first_name"`
	DirectoryLastName     string `json:"directory_last_name"`
	DirectoryVisible      bool   `json:"directory_visible" gorm:"default:true"`
	DirectoryExtenVisible bool   `json:"directory_exten_visible" gorm:"default:true"`

	// Extension profile (for permissions and settings)
	ProfileID *uint `json:"profile_id" gorm:"index"`

	// Associated user (optional)
	UserID *uint `json:"user_id" gorm:"index"`
	User   *User `json:"user,omitempty" gorm:"foreignKey:UserID"`

	// Device association (legacy, unused for routing: devices reach an
	// extension through their lines; see endpoints.go)
	DeviceUUID string `json:"device_uuid"`

	// SoftphoneEnabled lets this extension sign in to softphones and apps when
	// the tenant's softphone module is on. Nil means yes.
	SoftphoneEnabled *bool `json:"softphone_enabled"`

	// PortalDisabled stops this extension signing in to the user portal.
	// Its profile's "Portal access" permission decides instead when it
	// has a profile (see EffectivePermissionsOf).
	PortalDisabled bool `json:"portal_disabled" gorm:"default:false"`

	// MonitorCalls lets this extension listen to, whisper on and barge
	// into other extensions' calls. Its profile decides instead when it
	// has one.
	MonitorCalls bool `json:"monitor_calls" gorm:"default:false"`
}

// BeforeCreate generates UUID
func (e *Extension) BeforeCreate(tx *gorm.DB) error {
	e.UUID = uuid.New()
	return nil
}

// GetDialString returns the FreeSWITCH dial string for this extension
func (e *Extension) GetDialString() string {
	return "${sofia_contact(" + e.Extension + "@" + e.Domain + ")}"
}

// SetWebPassword hashes and sets the extension's web login password
func (e *Extension) SetWebPassword(password string) error {
	hashed, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	e.WebPassword = string(hashed)
	return nil
}

// CheckWebPassword verifies a password against the stored bcrypt hash
func (e *Extension) CheckWebPassword(password string) bool {
	if e.WebPassword == "" {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(e.WebPassword), []byte(password)) == nil
}

// ExtensionSetting stores additional key-value settings for an extension
type ExtensionSetting struct {
	ID            uint      `json:"id" gorm:"primaryKey"`
	ExtensionUUID uuid.UUID `json:"extension_uuid" gorm:"type:uuid;index"`
	SettingName   string    `json:"setting_name"`
	SettingValue  string    `json:"setting_value"`
	Enabled       bool      `json:"enabled" gorm:"default:true"`
}

// RecordsReceived and RecordsMade read the extension's own recording flags.
// EffectivePermissionsOf has the ones that apply.
func (e *Extension) RecordsReceived() bool { return e.RecordInbound != nil && *e.RecordInbound }
func (e *Extension) RecordsMade() bool     { return e.RecordOutbound != nil && *e.RecordOutbound }

// SetRecording sets the extension's own automatic recording, from a
// recording.automatic value; nil inherits.
func (e *Extension) SetRecording(v *string) {
	e.RecordInbound, e.RecordOutbound = nil, nil
	if v != nil {
		in, out := recordFlags(*v)
		e.RecordInbound, e.RecordOutbound = &in, &out
	}
}
