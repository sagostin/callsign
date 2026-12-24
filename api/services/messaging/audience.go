package messaging

import (
	"callsign/models"

	"gorm.io/gorm"
)

// Who may see a texting number's threads (docs/SHARED_INBOX_DESIGN.md
// §2.1): the tenant's admins, and the number's members. A shared number's
// members are its assignments; a personal (dedicated) number has one, its
// owner.

// Viewer is someone looking at the inbox.
type Viewer struct {
	Admin       bool // the tenant's admins see every number
	ExtensionID uint // otherwise: the extension they are
}

// InboxNotifier sends live inbox updates to the admins of a tenant and to
// the given extensions, and to no one else.
type InboxNotifier interface {
	NotifyInbox(tenantID uint, members []uint, kind string, data map[string]interface{})
}

// NumberMembers lists the extensions on a texting number.
func NumberMembers(db *gorm.DB, tenantID, destinationID uint) []uint {
	var ids []uint
	db.Model(&models.SMSNumberAssignment{}).Where("tenant_id = ? AND destination_id = ? AND enabled = ?", tenantID, destinationID, true).
		Order("extension_id").Pluck("extension_id", &ids)
	return ids
}

// NumberAudience finds the tenant's texting number however it's written,
// and its members. The destination is nil when it isn't one of the
// tenant's numbers.
func NumberAudience(db *gorm.DB, tenantID uint, localNumber string) (*models.Destination, []uint) {
	var dest models.Destination
	if db.Where("tenant_id = ? AND destination_number IN ?", tenantID, NumberCandidates(localNumber)).First(&dest).Error != nil {
		return nil, nil
	}
	return &dest, NumberMembers(db, tenantID, dest.ID)
}

// CanSee reports whether the viewer may read and answer threads on the
// tenant's number.
func CanSee(db *gorm.DB, v Viewer, tenantID uint, localNumber string) bool {
	if v.Admin {
		return true
	}
	if v.ExtensionID == 0 {
		return false
	}
	_, members := NumberAudience(db, tenantID, localNumber)
	for _, id := range members {
		if id == v.ExtensionID {
			return true
		}
	}
	return false
}

// VisibleNumbers lists the local numbers a viewer may see, in every form
// threads may have stored them, for filtering a list. all is true for
// admins, who see everything.
func VisibleNumbers(db *gorm.DB, v Viewer, tenantID uint) (all bool, numbers []string) {
	if v.Admin {
		return true, nil
	}
	if v.ExtensionID == 0 {
		return false, nil
	}
	var dests []string
	db.Model(&models.Destination{}).
		Joins("JOIN sms_number_assignments a ON a.destination_id = destinations.id AND a.enabled = ? AND a.deleted_at IS NULL", true).
		Where("destinations.tenant_id = ? AND a.tenant_id = ? AND a.extension_id = ?", tenantID, tenantID, v.ExtensionID).
		Pluck("destinations.destination_number", &dests)
	for _, d := range dests {
		numbers = append(numbers, NumberCandidates(d)...)
	}
	return false, numbers
}

// NotifyInbox sends a live update about a thread on a number to whoever
// may see it.
func (m *Manager) NotifyInbox(tenantID uint, localNumber, kind string, data map[string]interface{}) {
	m.notifyInbox(tenantID, localNumber, kind, data)
}

// notifyInbox sends a live update about a thread on a number to whoever
// may see it.
func (m *Manager) notifyInbox(tenantID uint, localNumber, kind string, data map[string]interface{}) {
	if m.Inbox == nil {
		return
	}
	_, members := NumberAudience(m.DB, tenantID, localNumber)
	m.Inbox.NotifyInbox(tenantID, members, kind, data)
}
