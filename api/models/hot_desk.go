package models

import (
	"errors"

	"gorm.io/gorm"
)

// Hot desking: someone logs in on a shared phone (one with HotDesking on)
// as their extension, from the phone itself (*50, then their voicemail
// PIN). The phone gets a line for the extension, marked HotDesk, as line 1,
// so it rings for them and calls out as them. Logging out (*51) removes it.
// A person is logged in at one desk at a time.

// ErrHotDeskNotAllowed: the phone doesn't allow hot desking.
var ErrHotDeskNotAllowed = errors.New("hot desking is off for this device")

// FlushDirectory, when set (router.go), drops the API's cached directory
// entries for these users, so changes made outside the HTTP handlers
// (hot desking) apply at once. FreeSWITCH's own cache is flushed separately.
var FlushDirectory func(domain string, users []string)

// HotDeskDevice is the hot-desk phone a registration user belongs to.
func HotDeskDevice(db *gorm.DB, tenantID uint, authUser string) (*Device, error) {
	var d Device
	if authUser == "" || db.Where("tenant_id = ? AND registration_user = ? AND enabled = ?", tenantID, authUser, true).
		First(&d).Error != nil {
		return nil, gorm.ErrRecordNotFound
	}
	if !d.HotDesking {
		return &d, ErrHotDeskNotAllowed
	}
	return &d, nil
}

// HotDeskLogin puts ext on device as line 1 in place of whoever was
// logged in there, and logs ext out of any other desk. It returns the
// directory users whose ringing changed.
func HotDeskLogin(db *gorm.DB, device *Device, ext *Extension) ([]string, error) {
	if !device.HotDesking {
		return nil, ErrHotDeskNotAllowed
	}
	changed := []string{ext.Extension, device.RegistrationUser}
	err := db.Transaction(func(tx *gorm.DB) error {
		// Whoever was logged in here, and other desks ext was logged in at.
		var old []DeviceLine
		tx.Where("hot_desk = ? AND (device_id = ? OR extension_id = ?)", true, device.ID, ext.ID).Find(&old)
		for _, l := range old {
			u, err := removeLine(tx, l)
			if err != nil {
				return err
			}
			changed = append(changed, u...)
		}
		if err := tx.Model(&DeviceLine{}).Where("device_id = ?", device.ID).
			Update("line_number", gorm.Expr("line_number + 1")).Error; err != nil {
			return err
		}
		label := ext.Extension
		if ext.EffectiveCallerIDName != "" {
			label = ext.EffectiveCallerIDName
		}
		id := ext.ID
		return tx.Create(&DeviceLine{DeviceID: device.ID, LineNumber: 1, ExtensionID: &id,
			Label: label, LineType: "line", HotDesk: true, Enabled: true}).Error
	})
	return changed, err
}

// HotDeskLogout removes the hot-desk login from device. It returns the
// extension that was logged in ("" if none) and the directory users whose
// ringing changed.
func HotDeskLogout(db *gorm.DB, device *Device) (string, []string, error) {
	var line DeviceLine
	if db.Where("device_id = ? AND hot_desk = ?", device.ID, true).First(&line).Error != nil {
		return "", nil, nil
	}
	var changed []string
	err := db.Transaction(func(tx *gorm.DB) error {
		var err error
		changed, err = removeLine(tx, line)
		return err
	})
	ext := ""
	if line.ExtensionID != nil {
		var e Extension
		if db.Select("extension").First(&e, *line.ExtensionID).Error == nil {
			ext = e.Extension
		}
	}
	return ext, changed, err
}

// HotDeskUser is the extension logged in at a device, if any.
func HotDeskUser(db *gorm.DB, deviceID uint) *Extension {
	var line DeviceLine
	if db.Where("device_id = ? AND hot_desk = ?", deviceID, true).First(&line).Error != nil || line.ExtensionID == nil {
		return nil
	}
	var ext Extension
	if db.First(&ext, *line.ExtensionID).Error != nil {
		return nil
	}
	return &ext
}

// removeLine deletes a line and closes the gap in its device's line keys.
// It returns the line's extension and device registration user.
func removeLine(tx *gorm.DB, l DeviceLine) ([]string, error) {
	if err := tx.Delete(&DeviceLine{}, l.ID).Error; err != nil {
		return nil, err
	}
	if err := tx.Model(&DeviceLine{}).Where("device_id = ? AND line_number > ?", l.DeviceID, l.LineNumber).
		Update("line_number", gorm.Expr("line_number - 1")).Error; err != nil {
		return nil, err
	}
	var users []string
	if l.ExtensionID != nil {
		var e Extension
		if tx.Select("extension").First(&e, *l.ExtensionID).Error == nil {
			users = append(users, e.Extension)
		}
	}
	var d Device
	if tx.Select("registration_user").First(&d, l.DeviceID).Error == nil {
		users = append(users, d.RegistrationUser)
	}
	return users, nil
}
