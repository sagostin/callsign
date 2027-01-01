package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// DeviceType represents the type of device
type DeviceType string

const (
	DeviceTypeProvisioned DeviceType = "provisioned" // Auto-provisioned via HTTP
	DeviceTypeGenericSIP  DeviceType = "generic_sip" // Manual SIP registration
	DeviceTypeSoftphone   DeviceType = "softphone"   // WebRTC/mobile app
	DeviceTypeMobileApp   DeviceType = "mobile_app"  // Mobile application (iOS/Android)
	DeviceTypeDesktopApp  DeviceType = "desktop_app" // Desktop application (Electron/native)
	DeviceTypeWebClient   DeviceType = "web_client"  // Browser WebRTC client
)

// DeviceManufacturer represents a configurable device manufacturer grouping
type DeviceManufacturer struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	// Identity
	Code        string `json:"code" gorm:"uniqueIndex;not null"` // e.g., "yealink", "poly", "generic"
	Name        string `json:"name" gorm:"not null"`             // Display name: "Yealink", "Poly"
	Description string `json:"description"`

	// Branding
	LogoURL string `json:"logo_url"` // URL to manufacturer logo
	Color   string `json:"color"`    // Brand color for UI

	// Device detection patterns
	UserAgentPattern string `json:"user_agent_pattern"` // Regex to detect devices
	MACPrefix        string `json:"mac_prefix"`         // Common MAC prefixes (comma-separated)

	// Sorting/display
	SortOrder int  `json:"sort_order" gorm:"default:100"`
	IsDefault bool `json:"is_default" gorm:"default:false"` // Show by default
	Enabled   bool `json:"enabled" gorm:"default:true"`
}

// BeforeCreate generates UUID
func (m *DeviceManufacturer) BeforeCreate(tx *gorm.DB) error {
	m.UUID = uuid.New()
	return nil
}

// Device represents a provisioned SIP endpoint
type Device struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	// Ownership
	TenantID uint   `json:"tenant_id" gorm:"index;not null"`
	Tenant   Tenant `json:"-" gorm:"foreignKey:TenantID"`

	// Device Identity
	// MAC address (normalized, no colons). Unique among devices that
	// aren't deleted: MigrateDeviceMACIndex makes the index, so a deleted
	// phone can be added again.
	MAC  string `json:"mac" gorm:"not null"`
	Name string `json:"name"` // Friendly name

	// Device Type
	DeviceType   DeviceType `json:"device_type" gorm:"default:'provisioned'"`
	Manufacturer string     `json:"manufacturer"` // Yealink, Poly, Grandstream, etc.
	Model        string     `json:"model"`        // T54W, VVX450, etc.

	// Template (for provisioned devices)
	TemplateID *uint           `json:"template_id"`
	Template   *DeviceTemplate `json:"template,omitempty" gorm:"foreignKey:TemplateID"`

	// Profile (tenant-level device grouping with shared settings)
	ProfileID *uint          `json:"profile_id" gorm:"index"`
	Profile   *DeviceProfile `json:"profile,omitempty" gorm:"foreignKey:ProfileID"`

	// FirmwareID is a version chosen for this phone alone (a trial), by a
	// system admin.
	FirmwareID *uint `json:"firmware_id"`

	// User Assignment - Devices are assigned to USERS, not extensions directly
	UserID *uint `json:"user_id" gorm:"index"`
	User   *User `json:"user,omitempty" gorm:"foreignKey:UserID"`

	// Lines/Accounts on this device
	Lines []DeviceLine `json:"lines,omitempty" gorm:"foreignKey:DeviceID"`

	// Device Registration (for directory)
	// Devices register with a prefix to differentiate from extensions
	RegistrationPrefix string `json:"registration_prefix" gorm:"default:'d_'"` // Prefix for device registration
	RegistrationUser   string `json:"registration_user"`                       // Auto-set: prefix + normalized MAC
	RegistrationPass   string `json:"-"`                                       // Device registration password

	// SIP Settings (for generic SIP devices)
	SIPServer    string `json:"sip_server"`
	SIPProxy     string `json:"sip_proxy"`
	SIPTransport string `json:"sip_transport" gorm:"default:'udp'"` // udp, tcp, tls
	SIPPort      int    `json:"sip_port" gorm:"default:5060"`

	// Generic Device Settings (media/codec)
	EarlyMedia        bool   `json:"early_media" gorm:"default:false"`        // Send 183 early media instead of 180
	SupportedCodecs   string `json:"supported_codecs"`                        // Comma-separated: PCMU,PCMA,G722,G729,opus
	T38Enabled        bool   `json:"t38_enabled" gorm:"default:false"`        // T.38 fax passthrough
	EncryptionEnabled bool   `json:"encryption_enabled" gorm:"default:false"` // Require SRTP/TLS

	// Provisioning
	ProvisionURL   string    `json:"provision_url"`   // Auto-generated provisioning URL
	ProvisionToken string    `json:"-"`               // Secret token for provisioning auth
	LastProvision  time.Time `json:"last_provision"`  // Last successful provision
	ProvisionCount int       `json:"provision_count"` // Number of times provisioned

	// Status (updated via FreeSWITCH events)
	Status         string    `json:"status" gorm:"default:'offline'"` // online, offline, ringing, busy
	Registered     bool      `json:"registered" gorm:"default:false"`
	RegistrationIP string    `json:"registration_ip"`
	UserAgent      string    `json:"user_agent"` // SIP User-Agent header
	LastSeen       time.Time `json:"last_seen"`

	// Location (for E911)
	LocationID *uint `json:"location_id"`

	// HotDesking lets anyone log in on this phone as their extension
	// (hot desking, *50 / *51). Meant for shared and common-area phones.
	HotDesking bool `json:"hot_desking" gorm:"default:false"`

	// Ports is how many ports a gateway has, each with an extension of its
	// own or none. 0 is a phone. A gateway's ports keep their numbers
	// whatever is on the others.
	Ports int `json:"ports" gorm:"default:0"`

	// ConfigAdditions go into the settings file once, PortAdditions for each
	// port or line (device_additions.go).
	ConfigAdditions string `json:"config_additions" gorm:"type:text"`
	PortAdditions   string `json:"port_additions" gorm:"type:text"`

	// Settings
	Enabled bool `json:"enabled" gorm:"default:true"`
}

// BeforeCreate generates UUID, provision token, and registration credentials
func (d *Device) BeforeCreate(tx *gorm.DB) error {
	d.UUID = uuid.New()
	if d.ProvisionToken == "" {
		d.ProvisionToken = uuid.New().String()
	}

	// Set registration user: prefix + MAC
	if d.RegistrationPrefix == "" {
		d.RegistrationPrefix = "d_"
	}
	if d.RegistrationUser == "" && d.MAC != "" {
		d.RegistrationUser = d.RegistrationPrefix + NormalizeMAC(d.MAC)
	}

	// Generate registration password if not set
	if d.RegistrationPass == "" {
		d.RegistrationPass = uuid.New().String()[:16] // 16-char random password
	}

	return nil
}

// GetRegistrationUser returns the SIP registration username for this device
func (d *Device) GetRegistrationUser() string {
	if d.RegistrationUser != "" {
		return d.RegistrationUser
	}
	return d.RegistrationPrefix + NormalizeMAC(d.MAC)
}

// NormalizeMAC removes colons and converts to lowercase
func NormalizeMAC(mac string) string {
	result := ""
	for _, c := range mac {
		if c != ':' && c != '-' && c != '.' {
			result += string(c)
		}
	}
	return result
}

// DeviceLine represents a line/account on a device
type DeviceLine struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	// Parent device
	DeviceID uint `json:"device_id" gorm:"index;not null"`

	// Line number on the device (1, 2, 3, etc.)
	LineNumber int `json:"line_number" gorm:"default:1"`

	// Extension assignment (optional - can be unassigned)
	ExtensionID *uint      `json:"extension_id" gorm:"index"`
	Extension   *Extension `json:"extension,omitempty" gorm:"foreignKey:ExtensionID"`

	// Line label (displayed on phone)
	Label string `json:"label"`

	// Override credentials (for shared lines, BLF, etc.)
	// If empty, uses extension credentials
	UserID   string `json:"user_id_override"`   // SIP user ID override
	AuthUser string `json:"auth_user_override"` // SIP auth username override
	Password string `json:"-"`                  // SIP password override (encrypted)

	// Line type
	LineType string `json:"line_type" gorm:"default:'line'"` // line, blf, speed_dial, shared

	// For BLF/speed dial
	BLFExtension string `json:"blf_extension"` // Extension to monitor
	SpeedDial    string `json:"speed_dial"`    // Number to dial

	// HotDesk marks the line someone logged in with (*50). It is line 1
	// while they're logged in and is removed when they log out.
	HotDesk bool `json:"hot_desk" gorm:"default:false"`

	// ConfigAdditions go into the settings file for this line alone
	// (device_additions.go).
	ConfigAdditions string `json:"config_additions" gorm:"type:text"`

	Enabled bool `json:"enabled" gorm:"default:true"`
}

// GetEffectiveCredentials returns the credentials for this line
// Uses extension credentials if no override is set
func (l *DeviceLine) GetEffectiveCredentials() (userID, authUser, password string) {
	if l.UserID != "" {
		userID = l.UserID
	} else if l.Extension != nil {
		userID = l.Extension.Extension
	}

	if l.AuthUser != "" {
		authUser = l.AuthUser
	} else {
		authUser = userID
	}

	if l.Password != "" {
		password = l.Password
	} else if l.Extension != nil {
		password = l.Extension.Password
	}

	return
}

// DeviceTemplate represents a provisioning template for devices
type DeviceTemplate struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	// Scope - NULL TenantID = system/global template
	TenantID *uint `json:"tenant_id" gorm:"index"`

	// Template Info
	Name        string `json:"name" gorm:"not null"`
	Description string `json:"description"`

	// Device Type
	Manufacturer string `json:"manufacturer" gorm:"index"` // Yealink, Poly, Grandstream
	Model        string `json:"model"`                     // T54W, VVX450, etc.
	Family       string `json:"family"`                    // T5x, VVX4xx (for compatibility)

	// Template Content
	ConfigTemplate string `json:"config_template" gorm:"type:text"` // Template with variables
	ConfigType     string `json:"config_type" gorm:"default:'xml'"` // xml, cfg, json

	// Inheritance
	ParentID *uint           `json:"parent_id"`
	Parent   *DeviceTemplate `json:"parent,omitempty" gorm:"foreignKey:ParentID"`

	// Firmware
	FirmwareID *uint     `json:"firmware_id"`
	Firmware   *Firmware `json:"firmware,omitempty" gorm:"foreignKey:FirmwareID"`

	// Security/Verification
	UserAgentPattern string `json:"user_agent_pattern"` // Regex to match User-Agent header
	MACPattern       string `json:"mac_pattern"`        // Regex to match MAC address (e.g., ^001565 for Yealink)
	RequireHTTPS     bool   `json:"require_https" gorm:"default:false"`
	IPWhitelist      string `json:"ip_whitelist"` // Comma-separated IP/CIDR list

	// Usage count
	DeviceCount int64 `json:"device_count" gorm:"-"` // Computed field

	// ProfileSettings are the device profile fields this template passes on
	// to its phones, and ProfileZones the time zones it can name when that
	// isn't all of them. Computed.
	ProfileSettings []string `json:"profile_settings" gorm:"-"`
	ProfileZones    []string `json:"profile_zones,omitempty" gorm:"-"`

	// Status
	IsSystem bool `json:"is_system" gorm:"default:false"` // System template (read-only for tenants)
	Enabled  bool `json:"enabled" gorm:"default:true"`

	// Seeded origin. SourceKey names the DeviceTemplateSource this template
	// came from (directly, or by cloning a seeded template). SourceHash is
	// the SHA-256 of ConfigTemplate as it was seeded: when the content still
	// hashes to it the template is untouched and a newer seed may replace it.
	SourceKey     string `json:"source_key" gorm:"index"`
	SourceVersion int    `json:"source_version" gorm:"default:0"`
	SourceHash    string `json:"-"`

	// Computed for the API
	Modified        bool `json:"modified" gorm:"-"`         // content differs from the seeded original
	UpdateAvailable bool `json:"update_available" gorm:"-"` // a newer seed exists but was not applied (edited copy)
}

// BeforeCreate generates UUID
func (t *DeviceTemplate) BeforeCreate(tx *gorm.DB) error {
	t.UUID = uuid.New()
	return nil
}

// Firmware represents device firmware files
type Firmware struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	// Device compatibility
	Manufacturer string `json:"manufacturer" gorm:"index;not null"` // Yealink, Poly
	Model        string `json:"model"`                              // Models, comma-separated (Firmware.Models)
	Family       string `json:"family"`                             // Model family

	// Version info
	Version     string    `json:"version" gorm:"not null"`
	ReleaseDate time.Time `json:"release_date"`

	// File info
	FilePath string `json:"file_path" gorm:"not null"`
	FileName string `json:"file_name"`
	FileSize int64  `json:"file_size"`
	Received int64  `json:"received" gorm:"default:0"` // bytes uploaded so far
	Checksum string `json:"checksum"`                  // SHA256; set when the whole file has arrived

	// Release notes
	ReleaseNotes string `json:"release_notes" gorm:"type:text"`

	// Status
	IsDefault bool `json:"is_default" gorm:"default:false"` // In use: sent to every phone of its models
	Enabled   bool `json:"enabled" gorm:"default:true"`
}

// BeforeCreate generates UUID
func (f *Firmware) BeforeCreate(tx *gorm.DB) error {
	f.UUID = uuid.New()
	return nil
}

// DeviceProfile represents a tenant-level device configuration profile
// Allows grouping devices with shared settings and overrides
type DeviceProfile struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	// Ownership
	TenantID uint   `json:"tenant_id" gorm:"index;not null"`
	Tenant   Tenant `json:"-" gorm:"foreignKey:TenantID"`

	// Profile Info
	Name        string `json:"name" gorm:"not null"`
	Description string `json:"description"`
	Color       string `json:"color" gorm:"default:'#3b82f6'"` // For UI display

	// Device matching
	Manufacturer string `json:"manufacturer"` // Limit to specific manufacturer
	Model        string `json:"model"`        // Limit to specific model

	// Base template override (overrides device's own template)
	TemplateID *uint           `json:"template_id"`
	Template   *DeviceTemplate `json:"template,omitempty" gorm:"foreignKey:TemplateID"`

	// Configuration overrides (JSON)
	// These settings override the template defaults
	ConfigOverrides string `json:"config_overrides" gorm:"type:text"` // JSON key-value pairs

	// ConfigAdditions go into the settings file once, PortAdditions for each
	// port or line (device_additions.go).
	ConfigAdditions string `json:"config_additions" gorm:"type:text"`
	PortAdditions   string `json:"port_additions" gorm:"type:text"`

	// Keys every phone in the profile gets, after its own lines and keys.
	Keys []DeviceKey `json:"keys" gorm:"serializer:json;type:text"`

	// Common settings
	Timezone      string `json:"timezone"`
	Language      string `json:"language" gorm:"default:'en'"`
	DateFormat    string `json:"date_format"`
	TimeFormat    string `json:"time_format"` // 12hour, 24hour
	RingtoneURL   string `json:"ringtone_url"`
	BackgroundURL string `json:"background_url"`

	// Network settings
	NTPServer    string `json:"ntp_server"`
	SyslogServer string `json:"syslog_server"`

	// Audio settings
	DefaultVolume    int  `json:"default_volume" gorm:"default:0"` // Ringer, 1 to 10; 0 leaves the phone's own
	VADEnabled       bool `json:"vad_enabled" gorm:"default:false"`
	EchoCancellation bool `json:"echo_cancellation" gorm:"default:true"`

	// SIP / Media settings (applied to generic devices in this profile)
	EarlyMedia        bool   `json:"early_media" gorm:"default:false"`        // Send 183 early media instead of 180
	SupportedCodecs   string `json:"supported_codecs"`                        // Comma-separated: PCMU,PCMA,G722,G729,opus
	T38Enabled        bool   `json:"t38_enabled" gorm:"default:false"`        // T.38 fax passthrough
	EncryptionEnabled bool   `json:"encryption_enabled" gorm:"default:false"` // Offer SRTP

	// Feature toggles
	DirectoryEnabled   bool `json:"directory_enabled" gorm:"default:true"`
	CallWaitingEnabled bool `json:"call_waiting_enabled" gorm:"default:true"`
	CallRecordEnabled  bool `json:"call_record_enabled" gorm:"default:false"`
	AutoAnswerEnabled  bool `json:"auto_answer_enabled" gorm:"default:false"`
	BLFEnabled         bool `json:"blf_enabled" gorm:"default:true"`

	// Firmware
	FirmwareID *uint     `json:"firmware_id"`
	Firmware   *Firmware `json:"firmware,omitempty" gorm:"foreignKey:FirmwareID"`

	// Usage stats
	DeviceCount int64 `json:"device_count" gorm:"-"` // Computed

	// Status
	IsDefault bool `json:"is_default" gorm:"default:false"` // Applied to new devices
	Enabled   bool `json:"enabled" gorm:"default:true"`
}

// BeforeCreate generates UUID
func (p *DeviceProfile) BeforeCreate(tx *gorm.DB) error {
	p.UUID = uuid.New()
	return nil
}

// MigrateDeviceMACIndex makes a device's MAC unique among devices that
// aren't deleted. The unique index used to cover deleted rows too, so a
// phone that was deleted could never be added again (the duplicate check
// skips deleted rows, and the insert then failed). Safe on every start.
func MigrateDeviceMACIndex(db *gorm.DB) error {
	m := db.Migrator()
	if m.HasIndex(&Device{}, "idx_devices_mac") {
		if err := m.DropIndex(&Device{}, "idx_devices_mac"); err != nil {
			return err
		}
	}
	return db.Exec("CREATE UNIQUE INDEX IF NOT EXISTS idx_devices_mac_live ON devices (mac) WHERE deleted_at IS NULL").Error
}
