package models

import "time"

// PersonalContact is a contact one extension keeps for itself in the user
// portal. Only that extension sees it. The tenant's shared contacts
// (Contact) are a separate list the portal shows read-only.
type PersonalContact struct {
	ID          uint      `json:"id" gorm:"primaryKey"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	TenantID    uint      `json:"-" gorm:"index;not null"`
	ExtensionID uint      `json:"-" gorm:"index;not null"`
	Name        string    `json:"name" gorm:"size:128;not null"`
	Phone       string    `json:"phone" gorm:"size:64"`
	Email       string    `json:"email" gorm:"size:255"`
	Company     string    `json:"company" gorm:"size:128"`
	Notes       string    `json:"notes" gorm:"type:text"`
}
