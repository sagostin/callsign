package models

import (
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
)

// AccountCodeCheck has a tenant's own system decide on codes that aren't on
// its list (AccountCode), through one of its connectors. One per tenant.
type AccountCodeCheck struct {
	ID        uint      `json:"-" gorm:"primaryKey"`
	CreatedAt time.Time `json:"-"`
	UpdatedAt time.Time `json:"-"`
	TenantID  uint      `json:"-" gorm:"uniqueIndex;not null"`

	ConnectorID uint   `json:"connector_id" gorm:"index;not null"`
	Path        string `json:"path" gorm:"size:200"` // appended to the connector's URL
	Enabled     bool   `json:"enabled"`
}

// Clean checks and tidies the settings.
func (k *AccountCodeCheck) Clean(db *gorm.DB) error {
	k.Path = strings.TrimSpace(k.Path)
	if strings.Contains(k.Path, "://") || strings.ContainsAny(k.Path, " \r\n\t") || len(k.Path) > 200 {
		return errors.New("the path is the part after the connector's address, such as /codes/check")
	}
	var n int64
	db.Model(&Connector{}).Where("id = ? AND tenant_id = ?", k.ConnectorID, k.TenantID).Count(&n)
	if n == 0 {
		return errors.New("pick one of this tenant's connectors")
	}
	return nil
}

// CodeCheckOf is the tenant's outside check and its connector, whether or
// not they're on; nil when it has none.
func CodeCheckOf(db *gorm.DB, tenantID uint) (*AccountCodeCheck, *Connector) {
	var k AccountCodeCheck
	if db.Where("tenant_id = ?", tenantID).Limit(1).Find(&k).RowsAffected == 0 {
		return nil, nil
	}
	var c Connector
	if db.Where("id = ? AND tenant_id = ?", k.ConnectorID, tenantID).Limit(1).Find(&c).RowsAffected == 0 {
		return &k, nil
	}
	return &k, &c
}

// ActiveCodeCheck is CodeCheckOf when codes are checked there now.
func ActiveCodeCheck(db *gorm.DB, tenantID uint) (*AccountCodeCheck, *Connector) {
	k, c := CodeCheckOf(db, tenantID)
	if k == nil || c == nil || !k.Enabled || !c.Enabled {
		return nil, nil
	}
	return k, c
}
