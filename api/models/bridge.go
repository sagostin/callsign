package models

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Bridge is an extension number of a tenant's that rings a SIP address
// outside the system: a door phone, another PBX, a hosted service.
// Addresses that need a sign-in are trunks (Gateway).
type Bridge struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	TenantID *uint   `json:"tenant_id" gorm:"index"`
	Tenant   *Tenant `json:"-" gorm:"foreignKey:TenantID"`

	Name        string `json:"name" gorm:"not null"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled" gorm:"default:true"`

	Extension string `json:"extension"` // the number that rings it

	// user@host or user@host:port. The backup is tried when the first
	// doesn't answer.
	Address       string `json:"address" gorm:"column:host;not null"`
	BackupAddress string `json:"backup_address" gorm:"column:backup_host"`
	Transport     string `json:"transport" gorm:"default:'udp'"` // udp, tcp

	RingSeconds int `json:"ring_seconds" gorm:"not null;default:30"` // for each address
}

func (b *Bridge) BeforeCreate(tx *gorm.DB) error {
	b.UUID = uuid.New()
	return nil
}

var (
	bridgeExtensionRE = regexp.MustCompile(`^\d{2,6}$`)
	// Nothing that could end the address and start another dial string,
	// a variable or an option.
	bridgeAddressRE = regexp.MustCompile(`^([A-Za-z0-9._+*-]{1,64})@([A-Za-z0-9](?:[A-Za-z0-9.-]{0,251}[A-Za-z0-9])?)(?::(\d{1,5}))?$`)
)

func validBridgeAddress(a string) bool {
	m := bridgeAddressRE.FindStringSubmatch(a)
	if m == nil {
		return false
	}
	if m[3] == "" {
		return true
	}
	port, _ := strconv.Atoi(m[3])
	return port > 0 && port < 65536
}

// Clean checks a bridge and puts it in the form it is stored in.
func (b *Bridge) Clean() error {
	b.Name = strings.TrimSpace(b.Name)
	b.Extension = strings.TrimSpace(b.Extension)
	if b.Name == "" {
		return errors.New("enter a name")
	}
	if !bridgeExtensionRE.MatchString(b.Extension) {
		return errors.New("the extension must be 2 to 6 digits")
	}
	for _, n := range EmergencyNumbers {
		if b.Extension == n {
			return fmt.Errorf("%s is an emergency number", n)
		}
	}
	clean := func(a string) string {
		a = strings.TrimSpace(a)
		if len(a) > 4 && strings.EqualFold(a[:4], "sip:") {
			a = a[4:]
		}
		return a
	}
	b.Address, b.BackupAddress = clean(b.Address), clean(b.BackupAddress)
	if !validBridgeAddress(b.Address) {
		return errors.New("enter a SIP address like door@sip.example.com or door@sip.example.com:5060")
	}
	if b.BackupAddress != "" && !validBridgeAddress(b.BackupAddress) {
		return errors.New("the backup must be a SIP address like door@sip.example.com")
	}
	if b.Transport == "" {
		b.Transport = "udp"
	}
	if b.Transport != "udp" && b.Transport != "tcp" {
		return fmt.Errorf("unknown transport %q", b.Transport)
	}
	if b.RingSeconds == 0 {
		b.RingSeconds = 30
	}
	if b.RingSeconds < 5 || b.RingSeconds > 120 {
		return errors.New("ring for 5 to 120 seconds")
	}
	return nil
}

// DialString is what FreeSWITCH bridges the call to, or "" for a row that
// couldn't be saved now.
func (b *Bridge) DialString() string {
	c := *b
	if c.Clean() != nil {
		return ""
	}
	leg := func(address string) string {
		s := fmt.Sprintf("[leg_timeout=%d]sofia/external/%s", c.RingSeconds, address)
		if c.Transport == "tcp" {
			s += ";transport=tcp"
		}
		return s
	}
	out := leg(c.Address)
	if c.BackupAddress != "" {
		out += "|" + leg(c.BackupAddress)
	}
	return out
}
