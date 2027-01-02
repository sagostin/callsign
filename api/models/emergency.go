package models

import (
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
)

// EmergencyTestNumber reads back the address on file. It isn't an emergency.
const EmergencyTestNumber = "933"

// IsEmergencyNumber reports whether n is an emergency number everywhere.
// Country.IsEmergency knows the country's own as well.
func IsEmergencyNumber(n string) bool {
	return slices.Contains(EmergencyNumbers, strings.TrimPrefix(n, "+"))
}

// ReachesEmergency reports whether a tenant's call to n goes to emergency
// services: n is an emergency number and none of the tenant's own (an
// extension 110).
func ReachesEmergency(db *gorm.DB, tenantID uint, n string) bool {
	return tenantEmergency(db, tenantID, n) && DialTargetLabel(db, tenantID, n) == ""
}

// EmergencyAlerts is who a tenant tells when someone dials an emergency
// number.
type EmergencyAlerts struct {
	ID        uint      `json:"-" gorm:"primaryKey"`
	TenantID  uint      `json:"-" gorm:"uniqueIndex;not null"`
	UpdatedAt time.Time `json:"updated_at"`

	Emails []string `json:"emails" gorm:"serializer:json"`
	Phones []string `json:"phones" gorm:"serializer:json"` // numbers to text
	// TextFrom is the tenant's number the texts come from.
	TextFrom string `json:"text_from"`
}

// Empty reports whether nobody is told.
func (a EmergencyAlerts) Empty() bool { return len(a.Emails) == 0 && len(a.Phones) == 0 }

// EmergencyAlertsOf is the tenant's alert settings, empty when it has none.
func EmergencyAlertsOf(db *gorm.DB, tenantID uint) EmergencyAlerts {
	a := EmergencyAlerts{TenantID: tenantID}
	db.Where("tenant_id = ?", tenantID).Limit(1).Find(&a)
	if a.Emails == nil {
		a.Emails = []string{}
	}
	if a.Phones == nil {
		a.Phones = []string{}
	}
	return a
}

// EmergencyCall records a call to an emergency number and who was told. It
// keeps the location as it was at the time.
type EmergencyCall struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	TenantID  uint      `json:"-" gorm:"index;not null"`
	CallID    string    `json:"call_id" gorm:"uniqueIndex;not null"`
	StartedAt time.Time `json:"started_at" gorm:"index"`

	Number       string `json:"number"` // what was dialled
	Extension    string `json:"extension"`
	CallerName   string `json:"caller_name"`
	Callback     string `json:"callback"`
	LocationName string `json:"location_name"`
	Address      string `json:"address"`

	Deliveries []EmergencyDelivery `json:"deliveries" gorm:"serializer:json"`
}

// Test reports whether the call was an address check.
func (e *EmergencyCall) Test() bool { return e.Number == EmergencyTestNumber }

// EmergencyDelivery is one alert to one person.
type EmergencyDelivery struct {
	Kind   string `json:"kind"` // email, text
	To     string `json:"to"`
	Status string `json:"status"` // sending, sent, queued (texts), failed
	Error  string `json:"error,omitempty"`
}

// ExtensionLocation is where an extension is: its own location, else its
// site's, else its profile's, else the tenant's default one, else nil. ext may be nil.
func ExtensionLocation(db *gorm.DB, tenantID uint, ext *Extension) *Location {
	find := func(q *gorm.DB) *Location {
		var loc Location
		if q.Where("tenant_id = ?", tenantID).Limit(1).Find(&loc).RowsAffected == 0 {
			return nil
		}
		return &loc
	}
	if ext = WithProfile(db, ext); ext != nil && ext.LocationID != nil {
		if loc := find(db.Where("id = ?", *ext.LocationID)); loc != nil {
			return loc
		}
	}
	return find(db.Where("is_default = ?", true))
}

// OneLine is the location's address on one line.
func (l *Location) OneLine() string {
	region := strings.TrimSpace(l.State + " " + l.ZipCode)
	var parts []string
	for _, p := range []string{l.Address1, l.Address2, l.City, region} {
		if p = strings.TrimSpace(p); p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, ", ")
}
