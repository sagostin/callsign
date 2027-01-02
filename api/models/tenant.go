package models

import (
	"crypto/rand"
	"encoding/hex"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Tenant represents a tenant (organization/company) in the multi-tenant system
type Tenant struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	// Basic info
	Name        string `json:"name" gorm:"not null"`
	Domain      string `json:"domain" gorm:"uniqueIndex"`
	Description string `json:"description"`

	// Status
	Enabled bool `json:"enabled" gorm:"default:true"`

	// Server is the one its phones, calls and files are on, when several
	// share the load (home.go).
	Server string `json:"server" gorm:"size:255;not null;default:'';index"`

	// Service plan
	ProfileID *uint          `json:"profile_id"`
	Profile   *TenantProfile `json:"profile,omitempty" gorm:"foreignKey:ProfileID"`

	// Whitelabel settings
	WhitelabelEnabled bool   `json:"whitelabel_enabled" gorm:"default:false"`
	WhitelabelLogo    string `json:"whitelabel_logo"`
	WhitelabelName    string `json:"whitelabel_name"`
	WhitelabelPrimary string `json:"whitelabel_primary_color"`

	// SSL/TLS settings
	SSLEnabled   bool   `json:"ssl_enabled" gorm:"default:false"`
	SSLCert      string `json:"-"`
	SSLKey       string `json:"-"`
	SSLDomain    string `json:"ssl_domain"`
	SSLAutoRenew bool   `json:"ssl_auto_renew" gorm:"default:true"`

	// Provisioning settings
	// URL pattern: /provision/{tenant_uuid}/{provisioning_secret}/{mac}.cfg
	ProvisioningSecret  string `json:"provisioning_secret"`                      // Secret token in URL path
	ProvisioningEnabled bool   `json:"provisioning_enabled" gorm:"default:true"` // Enable/disable provisioning
	// CallCountries are the places outside its own country that the tenant
	// may call, as calling codes (+44, +1876). Empty is everywhere.
	CallCountries []string `json:"call_countries" gorm:"serializer:json;type:text"`

	// PhonebookOnPhones puts the shared contacts on the desk phones.
	PhonebookOnPhones bool `json:"phonebook_on_phones" gorm:"default:false"`

	// PasswordSignIn is "allowed" or "sso_only": with SSO only, the tenant's
	// admins sign in through its identity provider, apart from emergency
	// access admins (User.BreakGlass). Set through /tenant/sign-in-policy,
	// which checks someone can still get in.
	PasswordSignIn     string `json:"password_sign_in" gorm:"size:16;not null;default:'allowed'"`
	ProvisioningPrefix string `json:"provisioning_prefix" gorm:"default:'d_'"` // Device registration prefix

	// Settings stored as JSON
	Settings string `json:"settings" gorm:"type:jsonb;default:'{}'"`

	// RecordingAlert is how full, in percent, its admins were last told the
	// recording storage is (services/recordingstorage).
	RecordingAlert int `json:"-" gorm:"default:0"`

	// Associated users (not loaded by default)
	Users []User `json:"-" gorm:"foreignKey:TenantID"`
}

// BeforeCreate generates the UUID and, if none was given, the secret in
// the tenant's phone provisioning URL.
func (t *Tenant) BeforeCreate(tx *gorm.DB) error {
	t.UUID = uuid.New()
	t.Server = thisServer
	if t.ProvisioningSecret == "" {
		s, err := NewProvisioningSecret()
		if err != nil {
			return err
		}
		t.ProvisioningSecret = s
	}
	return nil
}

// NewProvisioningSecret returns 32 hex characters (128 bits): safe in a
// URL path segment and in every phone's provisioning-server field.
func NewProvisioningSecret() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// fillProvisioningSecrets gives tenants made before secrets were generated
// one. An empty secret matched no phone, so no phone loses its config.
func fillProvisioningSecrets(db *gorm.DB) error {
	return RunOnce(db, "tenant_provisioning_secret_v1", func(tx *gorm.DB) error {
		var ids []uint
		if err := tx.Model(&Tenant{}).Where("provisioning_secret IS NULL OR provisioning_secret = ''").Pluck("id", &ids).Error; err != nil {
			return err
		}
		for _, id := range ids {
			s, err := NewProvisioningSecret()
			if err != nil {
				return err
			}
			if err := tx.Model(&Tenant{}).Where("id = ?", id).Update("provisioning_secret", s).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// TenantProfile defines service plan limits for a tenant
type TenantProfile struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	// Profile info
	Name        string `json:"name" gorm:"uniqueIndex:idx_tenant_profiles_name_live,where:deleted_at IS NULL;not null"`
	Description string `json:"description"`

	// Limits
	MaxExtensions     int `json:"max_extensions" gorm:"default:-1"` // -1 = unlimited
	MaxDevices        int `json:"max_devices" gorm:"default:-1"`
	MaxQueues         int `json:"max_queues" gorm:"default:-1"`
	MaxConferences    int `json:"max_conferences" gorm:"default:-1"`
	MaxRingGroups     int `json:"max_ring_groups" gorm:"default:-1"`
	MaxIVRMenus       int `json:"max_ivr_menus" gorm:"default:-1"`
	MaxVoicemailBoxes int `json:"max_voicemail_boxes" gorm:"default:-1"`
	MaxFaxServers     int `json:"max_fax_servers" gorm:"default:-1"`
	MaxUsers          int `json:"max_users" gorm:"default:-1"`

	// MaxChannels is how many outside lines may be in use at once, in and
	// out (MaxLines).
	MaxChannels int `json:"max_channels" gorm:"default:-1"`

	// Texts sent (each queued text counts once, whatever its length),
	// per minute, per day and per calendar month in the tenant's time
	// zone. -1 = unlimited.
	MaxTextsMinute int `json:"max_texts_minute" gorm:"default:-1"`
	MaxTextsDay    int `json:"max_texts_day" gorm:"default:-1"`
	MaxTextsMonth  int `json:"max_texts_month" gorm:"default:-1"`

	// Call recording settings
	RecordingEnabled bool `json:"recording_enabled" gorm:"default:true"`
	RecordingStorage int  `json:"recording_storage_gb" gorm:"default:10"` // GB; 0 or less is no limit (RecordingStorageOf)

	// Feature flags
	FaxEnabled           bool `json:"fax_enabled" gorm:"default:true"`
	WebRTCEnabled        bool `json:"webrtc_enabled" gorm:"default:true"`
	ConferencingEnabled  bool `json:"conferencing_enabled" gorm:"default:true"`
	CallBroadcastEnabled bool `json:"call_broadcast_enabled" gorm:"default:false"`

	// Associated tenants
	Tenants []Tenant `json:"-" gorm:"foreignKey:ProfileID"`
}

// BeforeCreate generates UUID
func (tp *TenantProfile) BeforeCreate(tx *gorm.DB) error {
	tp.UUID = uuid.New()
	return nil
}

// CheckLimit reports whether a tenant on this profile, already holding
// currentCount of limitName, may create one more. Unknown names and
// negative limits are unlimited. Handlers should use CheckTenantLimit.
func (tp *TenantProfile) CheckLimit(limitName string, currentCount int) bool {
	d, ok := findLimitDef(LimitResource(limitName))
	if !ok {
		return true
	}
	limit := d.max(tp)
	return limit < 0 || currentCount < limit
}
