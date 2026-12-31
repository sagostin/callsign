package models

import (
	"time"

	"gorm.io/gorm"
)

// TenantCopy is how far one server's copies of another's tenant files are,
// when several share the load.
type TenantCopy struct {
	ID       uint       `json:"-" gorm:"primaryKey"`
	TenantID uint       `json:"tenant_id" gorm:"uniqueIndex:idx_tenant_copy;not null"`
	Server   string     `json:"server" gorm:"uniqueIndex:idx_tenant_copy;size:255;not null"` // where the copies are
	From     string     `json:"from" gorm:"column:from_server;size:255;not null"`            // where the tenant lives
	CopiedAt *time.Time `json:"copied_at"`                                                   // when they were last complete
	Files    int        `json:"files"`
	Bytes    int64      `json:"bytes"`
	Problem  string     `json:"problem" gorm:"type:text"`
	// Disks are the marks of the folders they were copied from. A folder with
	// another one lost its files, and gets them back from the copies.
	Disks map[string]string `json:"-" gorm:"serializer:json;type:text"`
}

// CopyKeepers says for each server that shares the load which other one keeps
// copies of its tenants' files: the next that keeps any, by name. It stays the
// same while that one is down.
func CopyKeepers(db *gorm.DB) (map[string]string, error) {
	var all []Server
	if err := db.Where("address <> ''").Order("name").Find(&all).Error; err != nil {
		return nil, err
	}
	out := map[string]string{}
	for i, s := range all {
		for n := 1; n < len(all); n++ {
			if next := all[(i+n)%len(all)]; next.Copies {
				out[s.Name] = next.Name
				break
			}
		}
	}
	return out, nil
}
