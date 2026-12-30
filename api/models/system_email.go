package models

import "time"

// SystemEmailSettings is the email server a system admin sets on Global
// Settings (one row, id 1). Without a row, or with Enabled off, the server's
// SMTP_* environment variables apply.
type SystemEmailSettings struct {
	ID          uint      `json:"-" gorm:"primaryKey"`
	UpdatedAt   time.Time `json:"updated_at"`
	Enabled     bool      `json:"enabled"`
	Host        string    `json:"host" gorm:"size:255"`
	Port        string    `json:"port" gorm:"size:8"`
	Username    string    `json:"username" gorm:"size:255"`
	Password    string    `json:"-" gorm:"type:text"` // sealed (SealSecret)
	FromAddress string    `json:"from_address" gorm:"size:255"`
	FromName    string    `json:"from_name" gorm:"size:128"`
	Encryption  string    `json:"encryption" gorm:"size:8"` // tls, ssl or none
}
