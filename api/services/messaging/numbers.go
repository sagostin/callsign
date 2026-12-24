package messaging

import (
	"errors"
	"fmt"
	"strings"

	"callsign/models"

	"gorm.io/gorm"
)

// MessagingNumber is the system's number inventory: which connector
// owns a number and which tenant it's given to. Routing never reads it.
// Giving a number to a tenant writes the SMS fields of that tenant's
// DID (creating an SMS-only DID when the tenant has none), and routing
// reads only the DID.

// SystemE164 writes an inventory number as E.164. With no tenant
// country to go by, numbers must start with + (or be 10 or 11 North
// American digits).
func SystemE164(n string) (string, error) {
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, n)
	switch {
	case strings.HasPrefix(strings.TrimSpace(n), "+") && len(digits) >= 8 && len(digits) <= 15:
		return "+" + digits, nil
	case len(digits) == 10 && digits[0] >= '2':
		return "+1" + digits, nil
	case len(digits) == 11 && digits[0] == '1' && digits[1] >= '2':
		return "+" + digits, nil
	}
	return "", fmt.Errorf("%s isn't a full number: write it with + and the country code", strings.TrimSpace(n))
}

// ErrNumberTaken: another tenant already has the number.
var ErrNumberTaken = errors.New("another tenant already has this number")

// tenantDID finds the tenant's DID for a number in any stored form.
func tenantDID(tx *gorm.DB, tenantID uint, number string) (*models.Destination, error) {
	var d models.Destination
	err := tx.Where("tenant_id = ? AND destination_number IN ?", tenantID, NumberCandidates(number)).First(&d).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &d, err
}

// CheckNumber reports whether an inventory number can be given to its
// tenant: no other tenant may have it as a DID.
func CheckNumber(db *gorm.DB, n *models.MessagingNumber) error {
	if n.TenantID == nil {
		return nil
	}
	var count int64
	db.Model(&models.Destination{}).Where("tenant_id <> ? AND destination_number IN ?", *n.TenantID, NumberCandidates(n.PhoneNumber)).Count(&count)
	if count > 0 {
		return ErrNumberTaken
	}
	return nil
}

// SyncNumber writes an inventory change onto tenants' DIDs. before is
// the number as it was (nil when new), after as it is now (nil when
// deleted). A tenant that loses the number has SMS turned off on its
// DID, if the DID still uses the number's connector.
func SyncNumber(tx *gorm.DB, before, after *models.MessagingNumber) error {
	if before != nil && before.TenantID != nil {
		moved := after == nil || after.TenantID == nil || *after.TenantID != *before.TenantID ||
			after.PhoneNumber != before.PhoneNumber
		if moved {
			d, err := tenantDID(tx, *before.TenantID, before.PhoneNumber)
			if err != nil {
				return err
			}
			if d != nil && d.SMSProviderID != nil && *d.SMSProviderID == before.ProviderID {
				if err := tx.Model(d).Updates(map[string]interface{}{
					"sms_enabled": false, "sms_mode": "disabled", "sms_provider_id": nil,
				}).Error; err != nil {
					return err
				}
			}
		}
	}
	if after == nil || after.TenantID == nil {
		return nil
	}
	on := after.Enabled && after.SMSEnabled
	d, err := tenantDID(tx, *after.TenantID, after.PhoneNumber)
	if err != nil {
		return err
	}
	if d == nil {
		if !on {
			return nil
		}
		// An SMS-only DID: off for calls until the tenant routes it.
		pid := after.ProviderID
		desc := strings.TrimSpace(after.FriendlyName)
		if desc == "" {
			desc = strings.TrimSpace(after.Description)
		}
		if desc == "" {
			desc = "Messaging number"
		}
		d = &models.Destination{
			TenantID: *after.TenantID, DestinationNumber: after.PhoneNumber, Description: desc,
			SMSEnabled: true, SMSMode: "shared", SMSProviderID: &pid,
		}
		if err := tx.Create(d).Error; err != nil {
			return err
		}
		return tx.Model(d).Update("enabled", false).Error // the column defaults to true
	}
	updates := map[string]interface{}{"sms_enabled": on, "sms_provider_id": after.ProviderID}
	if on && (d.SMSMode == "" || d.SMSMode == "disabled") {
		updates["sms_mode"] = "shared"
	}
	if !on {
		updates["sms_mode"] = "disabled"
	}
	return tx.Model(d).Updates(updates).Error
}
