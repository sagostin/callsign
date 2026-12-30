package models

import (
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
)

// A tenant's admins can do everything in their tenant unless they have a
// permission group. A group says, for each area of the admin pages, whether
// its members see it (view) or change it (manage); an area it leaves out is
// closed to them. Which route belongs to which area is in
// router/admin_areas.go.
//
// Some things have no area, because they decide what others may do or send
// the tenant's data elsewhere: users and permission groups, sign-in policy
// and single sign-on, API keys, integrations, the email server and email
// wording, and the audit log. Only admins with full access have those.

// AdminArea is a part of the tenant admin pages a group can open.
type AdminArea string

// The areas.
const (
	AreaExtensions  AdminArea = "extensions"
	AreaVoicemail   AdminArea = "voicemail"
	AreaDevices     AdminArea = "devices"
	AreaNumbers     AdminArea = "numbers"
	AreaHours       AdminArea = "hours"
	AreaInbound     AdminArea = "inbound"
	AreaOutbound    AdminArea = "outbound"
	AreaLive        AdminArea = "live"
	AreaHistory     AdminArea = "history"
	AreaRecordings  AdminArea = "recordings"
	AreaMessages    AdminArea = "messages"
	AreaFax         AdminArea = "fax"
	AreaConferences AdminArea = "conferences"
	AreaBroadcasts  AdminArea = "broadcasts"
	AreaAudio       AdminArea = "audio"
	AreaSettings    AdminArea = "settings"
)

// Access levels. Manage includes view.
const (
	AccessView   = "view"
	AccessManage = "manage"
)

// AdminAreaInfo describes an area to the person making a group.
type AdminAreaInfo struct {
	Key         AdminArea `json:"key"`
	Label       string    `json:"label"`
	Description string    `json:"description"`
}

// AdminAreas are all areas, in the order the pages show them.
var AdminAreas = []AdminAreaInfo{
	{AreaLive, "Live calls", "The operator panel and wallboard. Managing includes transferring, hanging up, recording and listening in."},
	{AreaHistory, "Call history and reports", "Who called whom, and the reports."},
	{AreaRecordings, "Call recordings", "Everyone's recorded calls and their transcripts."},
	{AreaExtensions, "Extensions", "Extensions and their passwords, profiles, classes of service, feature codes, speed dials and paging."},
	{AreaVoicemail, "Voicemail", "Everyone's mailboxes and messages."},
	{AreaDevices, "Devices", "Desk phones, their profiles and templates, and who is signed in."},
	{AreaNumbers, "Numbers", "Phone numbers and where they ring, and blocked callers."},
	{AreaHours, "Hours and call flows", "Opening hours, holidays and the day and night switches."},
	{AreaInbound, "Menus, ring groups and queues", "Where calls go once they are answered."},
	{AreaOutbound, "Outbound calls and trunks", "Routing rules, account codes, number lists, trunks and dial plans."},
	{AreaMessages, "Texting and chat", "Every text conversation, texting numbers, chat and shared contacts."},
	{AreaFax, "Fax", "Fax boxes and every fax."},
	{AreaConferences, "Conferences", "Conference rooms, their PINs and who is in them."},
	{AreaBroadcasts, "Broadcasts and scheduled calls", "Call broadcasts and wake-up calls."},
	{AreaAudio, "Audio", "Greetings, announcements and music on hold."},
	{AreaSettings, "Tenant settings", "General settings, locations and emergency alerts, modules, defaults, AI providers and usage."},
}

// AreaLabel is an area's name in the pages.
func AreaLabel(a AdminArea) string {
	for _, i := range AdminAreas {
		if i.Key == a {
			return i.Label
		}
	}
	return string(a)
}

// PermissionAreas is the level a group gives in each area.
type PermissionAreas map[AdminArea]string

// PermissionGroup limits the admins in it to some areas.
type PermissionGroup struct {
	ID          uint            `json:"id" gorm:"primaryKey"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
	TenantID    uint            `json:"tenant_id" gorm:"uniqueIndex:idx_permission_group_name;not null"`
	Name        string          `json:"name" gorm:"uniqueIndex:idx_permission_group_name;size:80;not null"`
	Description string          `json:"description" gorm:"size:255"`
	Areas       PermissionAreas `json:"areas" gorm:"serializer:json;type:text"`
}

// Validate cleans and checks a group.
func (g *PermissionGroup) Validate() error {
	g.Name, g.Description = strings.TrimSpace(g.Name), strings.TrimSpace(g.Description)
	switch {
	case g.Name == "" || len(g.Name) > 80:
		return fmt.Errorf("Name: 1 to 80 characters")
	case len(g.Description) > 255:
		return fmt.Errorf("Description: up to 255 characters")
	}
	known := map[AdminArea]bool{}
	for _, i := range AdminAreas {
		known[i.Key] = true
	}
	areas := PermissionAreas{}
	for a, level := range g.Areas {
		if !known[a] {
			return fmt.Errorf("There is no area %q", a)
		}
		switch level {
		case AccessView, AccessManage:
			areas[a] = level
		case "", "none":
		default:
			return fmt.Errorf("%s: choose none, view or manage", AreaLabel(a))
		}
	}
	if len(areas) == 0 {
		return fmt.Errorf("Choose at least one area its members can see")
	}
	g.Areas = areas
	return nil
}

// AdminAccess is what an admin may do in the tenant they are working in.
type AdminAccess struct {
	Full  bool            `json:"full"`
	Group string          `json:"group,omitempty"`
	Areas PermissionAreas `json:"areas,omitempty"`
	// Extension is the admin's own extension number, if they have one.
	Extension string `json:"-"`
}

// Can reports whether the access includes level in area.
func (a *AdminAccess) Can(area AdminArea, level string) bool {
	if a == nil {
		return false
	}
	if a.Full {
		return true
	}
	has := a.Areas[area]
	return has == AccessManage || has == AccessView && level == AccessView
}

// AccessOfAdmin reads a tenant admin's access. It is read for each request,
// so a change to a group applies at once. Whatever can't be read (the
// account is gone, its group is another tenant's) gives no access.
func AccessOfAdmin(db *gorm.DB, userID, tenantID uint) *AdminAccess {
	var u User
	if db.Select("id", "role", "tenant_id", "extension", "permission_group_id").First(&u, userID).Error != nil {
		return &AdminAccess{}
	}
	return AccessOfUser(db, &u, tenantID)
}

// AccessOfUser is the access of an admin already loaded.
func AccessOfUser(db *gorm.DB, u *User, tenantID uint) *AdminAccess {
	switch {
	case u.Role == RoleSystemAdmin:
		return &AdminAccess{Full: true}
	case u.Role != RoleTenantAdmin || u.TenantID == nil || *u.TenantID != tenantID:
		return &AdminAccess{}
	case u.PermissionGroupID == nil:
		return &AdminAccess{Full: true, Extension: u.Extension}
	}
	var g PermissionGroup
	if db.Where("id = ? AND tenant_id = ?", *u.PermissionGroupID, tenantID).First(&g).Error != nil {
		return &AdminAccess{Extension: u.Extension}
	}
	return &AdminAccess{Group: g.Name, Areas: g.Areas, Extension: u.Extension}
}
