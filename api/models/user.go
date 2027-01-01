package models

import (
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

// UserRole defines the role types for users
type UserRole string

const (
	RoleSystemAdmin UserRole = "system_admin"
	RoleTenantAdmin UserRole = "tenant_admin"
	RoleUser        UserRole = "user"
)

// User represents a system user
type User struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	// Authentication
	Username string `json:"username" gorm:"uniqueIndex:idx_users_username_live,where:deleted_at IS NULL;not null"`
	Email    string `json:"email" gorm:"uniqueIndex:idx_users_email_live,where:deleted_at IS NULL;not null"`
	Password string `json:"-" gorm:"not null"` // Never expose password in JSON

	// Role and permissions
	Role UserRole `json:"role" gorm:"type:varchar(50);default:'user'"`
	// PermissionGroupID limits a tenant admin to the areas of a group; null
	// is full access.
	PermissionGroupID *uint `json:"permission_group_id" gorm:"index"`

	// Tenant association (null for system admins)
	TenantID *uint   `json:"tenant_id" gorm:"index"`
	Tenant   *Tenant `json:"tenant,omitempty" gorm:"foreignKey:TenantID"`

	// Enabled off stops the account signing in, and ends its sessions,
	// without deleting it.
	Enabled bool `json:"enabled" gorm:"default:true;not null"`

	// BreakGlass marks an emergency access admin, who may still sign in with
	// a password when the tenant signs in with SSO only.
	BreakGlass bool `json:"break_glass" gorm:"not null;default:false"`

	// API access
	APIKey    string     `json:"-" gorm:"uniqueIndex"`
	LastLogin *time.Time `json:"last_login"`

	// Profile
	FirstName   string `json:"first_name"`
	LastName    string `json:"last_name"`
	PhoneNumber string `json:"phone_number"`
	Extension   string `json:"extension"`    // Associated extension number
	ExtensionID *uint  `json:"extension_id"` // Link to Extension model
}

// BeforeCreate generates UUID and hashes password before creating user
func (u *User) BeforeCreate(tx *gorm.DB) error {
	u.UUID = uuid.New()

	// Generate API key
	u.APIKey = uuid.New().String()

	return nil
}

// PasswordProblem says what's wrong with a password someone chose, for an
// account or the user portal ("" when it's fine).
func PasswordProblem(password string) string {
	switch {
	case len(password) < 8:
		return "Password must be at least 8 characters"
	case len(password) > 72: // what bcrypt takes, in bytes
		return "Password is too long: use at most 72 characters"
	}
	return ""
}

// SetPassword hashes and sets the user's password
func (u *User) SetPassword(password string) error {
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	u.Password = string(hashedPassword)
	return nil
}

// CheckPassword verifies a password against the stored hash
func (u *User) CheckPassword(password string) bool {
	err := bcrypt.CompareHashAndPassword([]byte(u.Password), []byte(password))
	return err == nil
}

// IsSystemAdmin checks if the user has system admin privileges
func (u *User) IsSystemAdmin() bool {
	return u.Role == RoleSystemAdmin
}

// IsTenantAdmin checks if the user has tenant admin privileges
func (u *User) IsTenantAdmin() bool {
	return u.Role == RoleTenantAdmin || u.Role == RoleSystemAdmin
}

// CanAccessTenant checks if a user can access a specific tenant
func (u *User) CanAccessTenant(tenantID uint) bool {
	if u.IsSystemAdmin() {
		return true
	}
	return u.TenantID != nil && *u.TenantID == tenantID
}
