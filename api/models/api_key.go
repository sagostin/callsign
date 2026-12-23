package models

import (
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"gorm.io/datatypes"
)

// APIKey lets another system call the public API (/api/v1) for a tenant.
// It holds a list of scopes and optional limits; the secret is shown once
// when the key is made and only its hash is kept.
type APIKey struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	TenantID uint   `json:"tenant_id" gorm:"index;not null"`
	Name     string `json:"name" gorm:"not null"`
	// Prefix is the token's public part ("csk_3f9a2b1c"), shown in lists
	// and used to find the key.
	Prefix     string `json:"prefix" gorm:"uniqueIndex;size:32;not null"`
	SecretHash string `json:"-" gorm:"size:64;not null"` // hex sha256 of the whole token

	Scopes      pq.StringArray `json:"scopes" gorm:"type:text[]"`
	Constraints datatypes.JSON `json:"constraints"`                    // APIKeyConstraints
	AllowedIPs  pq.StringArray `json:"allowed_ips" gorm:"type:text[]"` // CIDRs or addresses; empty is any

	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	LastUsedIP string     `json:"last_used_ip,omitempty"`
	CreatedBy  uint       `json:"created_by"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

// APIKeyConstraints limit which things a key's scopes reach.
type APIKeyConstraints struct {
	// FaxBoxes limits the fax scopes to these boxes (none: every box).
	FaxBoxes []uint `json:"fax_boxes,omitempty"`
}

// APIIdempotency remembers a POST made with an Idempotency-Key, so a
// retried request gets the first answer instead of acting twice.
type APIIdempotency struct {
	ID          uint      `gorm:"primaryKey"`
	CreatedAt   time.Time `gorm:"index"`
	APIKeyID    uint      `gorm:"uniqueIndex:idx_api_idem;not null"`
	Key         string    `gorm:"uniqueIndex:idx_api_idem;size:255;not null"`
	RequestHash string    `gorm:"size:64"`
	Status      int       // 0 while the first request is still running
	ContentType string
	Body        []byte
}
