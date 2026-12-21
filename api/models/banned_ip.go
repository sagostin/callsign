package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// BannedIP stores IPs that have been banned for security reasons
type BannedIP struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	// IP address that was banned
	IP string `json:"ip" gorm:"index;not null"`

	// Source of the ban: "sentry" (automatic, enforced by the API's firewall
	// sentry), "manual" (admin, enforced by the sentry), or a fail2ban jail
	// name (enforced by fail2ban on the host, recorded here for display)
	Source string `json:"source" gorm:"index;default:'fail2ban'"`

	// Reason for the ban
	Reason string `json:"reason"`

	// Count of failures before ban
	Failures int `json:"failures"`

	// When the IP was banned
	BannedAt time.Time `json:"banned_at"`

	// When the ban expires (null = permanent)
	ExpiresAt *time.Time `json:"expires_at"`

	// Status: banned, unbanned
	Status string `json:"status" gorm:"index;default:'banned'"`

	// OffenseCount is this IP's ban number (1 = first ban); it selects the
	// next duration on the escalation ladder
	OffenseCount int `json:"offense_count"`

	// When and why the ban was lifted
	UnbannedAt  *time.Time `json:"unbanned_at"`
	UnbanReason string     `json:"unban_reason"`

	// Tenant-specific tracking (optional - for attacks targeting specific tenants)
	TenantID   *uint  `json:"tenant_id" gorm:"index"`
	Domain     string `json:"domain" gorm:"index"` // Domain being attacked
	Extension  string `json:"extension"`           // Extension/user being targeted
	UserAgent  string `json:"user_agent"`          // User-Agent from attacker
	TargetType string `json:"target_type"`         // "sip", "web", "api", "provisioning"
}

// BeforeCreate generates UUID
func (b *BannedIP) BeforeCreate(tx *gorm.DB) error {
	b.UUID = uuid.New()
	if b.BannedAt.IsZero() {
		b.BannedAt = time.Now()
	}
	return nil
}
