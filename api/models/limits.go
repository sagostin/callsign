package models

import (
	"encoding/json"
	"errors"
	"fmt"

	"gorm.io/gorm"
)

// LimitResource names a resource capped by a tenant's profile (plan).
type LimitResource string

const (
	LimitExtensions     LimitResource = "extensions"
	LimitDevices        LimitResource = "devices"
	LimitQueues         LimitResource = "queues"
	LimitConferences    LimitResource = "conferences"
	LimitRingGroups     LimitResource = "ring_groups"
	LimitIVRMenus       LimitResource = "ivr_menus"
	LimitVoicemailBoxes LimitResource = "voicemail_boxes"
	LimitFaxServers     LimitResource = "fax_servers"
	LimitUsers          LimitResource = "users"
)

// limitDef ties a resource to its label, the model counted for it and the
// profile field holding its cap.
type limitDef struct {
	resource LimitResource
	singular string
	plural   string
	model    interface{}
	max      func(*TenantProfile) int
}

// limitDefs lists every limited resource in display order. Users are the
// tenant's login accounts (User rows with this tenant_id: tenant admins and
// regular users; system admins have no tenant and never count). Fax servers
// are FaxBox rows (the tenant's virtual fax machines).
var limitDefs = []limitDef{
	{LimitExtensions, "extension", "extensions", &Extension{}, func(p *TenantProfile) int { return p.MaxExtensions }},
	{LimitDevices, "device", "devices", &Device{}, func(p *TenantProfile) int { return p.MaxDevices }},
	{LimitQueues, "queue", "queues", &Queue{}, func(p *TenantProfile) int { return p.MaxQueues }},
	{LimitConferences, "conference", "conferences", &Conference{}, func(p *TenantProfile) int { return p.MaxConferences }},
	{LimitRingGroups, "ring group", "ring groups", &RingGroup{}, func(p *TenantProfile) int { return p.MaxRingGroups }},
	{LimitIVRMenus, "IVR menu", "IVR menus", &IVRMenu{}, func(p *TenantProfile) int { return p.MaxIVRMenus }},
	{LimitVoicemailBoxes, "voicemail box", "voicemail boxes", &VoicemailBox{}, func(p *TenantProfile) int { return p.MaxVoicemailBoxes }},
	{LimitFaxServers, "fax server", "fax servers", &FaxBox{}, func(p *TenantProfile) int { return p.MaxFaxServers }},
	{LimitUsers, "user", "users", &User{}, func(p *TenantProfile) int { return p.MaxUsers }},
}

// limit is the tenant's cap: its own where it can have one, else its plan's.
// -1 is no limit.
func (d limitDef) limit(db *gorm.DB, tenantID uint, plan *TenantProfile) int {
	if d.resource == LimitExtensions {
		if n := tenantOverride(db, tenantID, "max_extensions"); n != 0 {
			return normalizeLimit(n)
		}
	}
	if plan == nil {
		return -1
	}
	return normalizeLimit(d.max(plan))
}

// tenantOverride is a limit a system admin set on the tenant itself, in its
// settings: 0 when there's none (the plan's applies), below 0 for no limit.
func tenantOverride(db *gorm.DB, tenantID uint, key string) int {
	var t Tenant
	if db.Select("id", "settings").Limit(1).Find(&t, tenantID).Error != nil {
		return 0
	}
	return settingsLimit(t.Settings, key)
}

// settingsLimit is tenantOverride from the tenant's settings.
func settingsLimit(settings, key string) int {
	var s map[string]interface{}
	_ = json.Unmarshal([]byte(settings), &s)
	n, _ := s[key].(float64)
	return int(n)
}

func findLimitDef(r LimitResource) (limitDef, bool) {
	for _, d := range limitDefs {
		if d.resource == r {
			return d, true
		}
	}
	return limitDef{}, false
}

// LimitUsage is one resource's usage against the tenant's plan.
// Limit is -1 when unlimited (or the tenant has no profile).
type LimitUsage struct {
	Resource LimitResource `json:"resource"`
	Label    string        `json:"label"`
	Used     int           `json:"used"`
	Limit    int           `json:"limit"`
	// Text says it in words, for what isn't a count.
	Text string `json:"text,omitempty"`
}

// LimitError reports that creating more of a resource would exceed the plan.
type LimitError struct {
	Resource LimitResource
	Limit    int
	Used     int
}

func (e *LimitError) Error() string {
	d, ok := findLimitDef(e.Resource)
	name := string(e.Resource)
	if ok {
		name = d.plural
		if e.Limit == 1 {
			name = d.singular
		}
	}
	return fmt.Sprintf("Your plan allows %d %s", e.Limit, name)
}

// AsLimitError unwraps err to a *LimitError if it is (or wraps) one.
func AsLimitError(err error) (*LimitError, bool) {
	var le *LimitError
	if errors.As(err, &le) {
		return le, true
	}
	return nil, false
}

// tenantProfile loads the tenant's profile; nil when it has none (or the
// profile was deleted), which means unlimited.
func tenantProfile(db *gorm.DB, tenantID uint) (*TenantProfile, error) {
	var tenant Tenant
	if err := db.Select("id", "profile_id").First(&tenant, tenantID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	if tenant.ProfileID == nil {
		return nil, nil
	}
	var p TenantProfile
	if err := db.First(&p, *tenant.ProfileID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &p, nil
}

// countTenantRows counts the tenant's non-deleted rows of model (GORM's
// soft-delete scope excludes deleted_at rows).
func countTenantRows(db *gorm.DB, model interface{}, tenantID uint) (int, error) {
	var n int64
	if err := db.Model(model).Where("tenant_id = ?", tenantID).Count(&n).Error; err != nil {
		return 0, err
	}
	return int(n), nil
}

// TenantUsage returns used vs. allowed for every limited resource.
func TenantUsage(db *gorm.DB, tenantID uint) ([]LimitUsage, error) {
	profile, err := tenantProfile(db, tenantID)
	if err != nil {
		return nil, err
	}
	out := make([]LimitUsage, 0, len(limitDefs))
	for _, d := range limitDefs {
		used, err := countTenantRows(db, d.model, tenantID)
		if err != nil {
			return nil, err
		}
		limit := d.limit(db, tenantID, profile)
		out = append(out, LimitUsage{Resource: d.resource, Label: d.plural, Used: used, Limit: limit})
	}
	s, err := RecordingStorageOf(db, tenantID)
	if err != nil {
		return nil, err
	}
	u := LimitUsage{Resource: LimitRecordingStorage, Label: "recording storage", Used: int(s.Used >> 20), Limit: -1, Text: s.String()}
	if s.Limit >= 0 {
		u.Limit = int(s.Limit >> 20)
	}
	return append(out, u), nil
}

// TenantSummary is a tenant's usage in the list of all of them. Limits are
// -1 for none.
type TenantSummary struct {
	Extensions     int              `json:"extensions"`
	ExtensionLimit int              `json:"extension_limit"`
	Recordings     RecordingStorage `json:"recordings"`
}

// TenantSummaries is the usage of each of the tenants (loaded with their
// profile), by id, counted for all of them at once. The limits are those
// CheckTenantLimit and RecordingStorageOf go by.
func TenantSummaries(db *gorm.DB, tenants []Tenant) (map[uint]TenantSummary, error) {
	var ext, rec []struct {
		TenantID uint
		N        int64
	}
	if err := db.Model(&Extension{}).Select("tenant_id, COUNT(*) AS n").Group("tenant_id").Scan(&ext).Error; err != nil {
		return nil, err
	}
	if err := db.Model(&CallRecording{}).Select("tenant_id, COALESCE(SUM(file_size), 0) AS n").Group("tenant_id").Scan(&rec).Error; err != nil {
		return nil, err
	}
	out := make(map[uint]TenantSummary, len(tenants))
	for _, t := range tenants {
		s := TenantSummary{ExtensionLimit: -1, Recordings: RecordingStorage{Limit: recordingLimit(t.Settings, t.Profile)}}
		if n := settingsLimit(t.Settings, "max_extensions"); n != 0 {
			s.ExtensionLimit = normalizeLimit(n)
		} else if t.Profile != nil {
			s.ExtensionLimit = normalizeLimit(t.Profile.MaxExtensions)
		}
		out[t.ID] = s
	}
	for _, r := range ext {
		if s, ok := out[r.TenantID]; ok {
			s.Extensions = int(r.N)
			out[r.TenantID] = s
		}
	}
	for _, r := range rec {
		if s, ok := out[r.TenantID]; ok {
			s.Recordings.Used = r.N
			out[r.TenantID] = s
		}
	}
	return out, nil
}

// CheckTenantLimit returns a *LimitError when adding more of resource would
// take the tenant past its plan. Tenants without a profile, and limits < 0,
// are unlimited.
func CheckTenantLimit(db *gorm.DB, tenantID uint, resource LimitResource, adding int) error {
	d, ok := findLimitDef(resource)
	if !ok {
		return fmt.Errorf("unknown limit resource %q", resource)
	}
	profile, err := tenantProfile(db, tenantID)
	if err != nil {
		return err
	}
	limit := d.limit(db, tenantID, profile)
	if limit < 0 {
		return nil
	}
	used, err := countTenantRows(db, d.model, tenantID)
	if err != nil {
		return err
	}
	if used+adding > limit {
		return &LimitError{Resource: resource, Limit: limit, Used: used}
	}
	return nil
}

func normalizeLimit(n int) int {
	if n < 0 {
		return -1
	}
	return n
}
