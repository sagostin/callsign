package models

import "time"

// BellSeen is up to when an admin has seen the alerts behind the bell, of a
// tenant or (with tenant 0) of the system. The alerts themselves aren't
// stored: they are read from what went wrong (handlers/bell.go).
type BellSeen struct {
	UserID   uint      `gorm:"primaryKey;autoIncrement:false"`
	TenantID uint      `gorm:"primaryKey;autoIncrement:false"`
	SeenAt   time.Time `gorm:"not null"`
}
