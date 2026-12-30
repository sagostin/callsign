package models

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"gorm.io/gorm"
)

// ClassOfService is a named set of the calls an extension may make: its
// toll_allow. Extensions and their profiles point at one (e.g. "internal_only" when a room is
// empty, "local" once a guest checks in), so changing what a group may
// call is one edit, and the reset action can switch a phone by key.
type ClassOfService struct {
	ID          uint      `json:"id" gorm:"primaryKey"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	TenantID    uint      `json:"tenant_id" gorm:"uniqueIndex:idx_cos_key;not null"`
	Key         string    `json:"key" gorm:"uniqueIndex:idx_cos_key;size:40;not null"`
	Name        string    `json:"name" gorm:"size:80;not null"`
	Description string    `json:"description" gorm:"size:255"`
	// TollAllow: "" every call, "none" internal and emergency only, or the
	// call classes allowed (local,domestic,international, a route's class).
	TollAllow string `json:"toll_allow"`
	// Tags count as tags of its extensions in routing rules.
	Tags []string `json:"tags" gorm:"serializer:json;type:text"`
}

// TableName keeps a readable table name.
func (ClassOfService) TableName() string { return "classes_of_service" }

var cosKeyRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)

// Validate cleans and checks a class of service.
func (c *ClassOfService) Validate() error {
	c.Key = strings.ToLower(strings.TrimSpace(c.Key))
	c.Name = strings.TrimSpace(c.Name)
	c.Description = strings.TrimSpace(c.Description)
	c.TollAllow = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(c.TollAllow), " ", ""))
	switch {
	case !cosKeyRE.MatchString(c.Key):
		return fmt.Errorf("Key: up to 40 lowercase letters, digits, - or _")
	case c.Name == "" || len(c.Name) > 80:
		return fmt.Errorf("Name: 1 to 80 characters")
	case len(c.Description) > 255:
		return fmt.Errorf("Description: up to 255 characters")
	case !ValidTollAllow(c.TollAllow):
		return fmt.Errorf("Calls allowed: call class names separated by commas, such as local,domestic")
	}
	tags, err := NormalizeTags(c.Tags)
	if err != nil {
		return err
	}
	c.Tags = tags
	return nil
}

// ClassOfServiceByKey finds a tenant's class of service.
func ClassOfServiceByKey(db *gorm.DB, tenantID uint, key string) (*ClassOfService, error) {
	var c ClassOfService
	err := db.Where("tenant_id = ? AND key = ?", tenantID, strings.ToLower(strings.TrimSpace(key))).First(&c).Error
	return &c, err
}

// CallClassChoices are the classes a class of service can list: the ones
// the number decides, then those the outbound routes carry.
func CallClassChoices(db *gorm.DB, tenantID uint) []string {
	out := []string{"local", "domestic", TollInternational}
	seen := map[string]bool{"local": true, "domestic": true, TollInternational: true, TollEmergency: true, "": true}
	var classes []string
	db.Model(&DefaultOutboundRoute{}).Where("enabled = ? AND (tenant_id IS NULL OR tenant_id = ?)", true, tenantID).Distinct().Pluck("toll_allow", &classes)
	for _, c := range classes {
		for _, one := range strings.Split(c, ",") {
			one = strings.ToLower(strings.TrimSpace(one))
			if !seen[one] && ValidTollAllow(one) && one != TollNone {
				seen[one] = true
				out = append(out, one)
			}
		}
	}
	return out
}
