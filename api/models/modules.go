package models

import (
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// A capability module is something a tenant either has or doesn't, such as
// voicemail. Unlike feature-code groups (tenant_provisioning.go), turning a
// module off is enforced everywhere the feature can be reached: the dialplan,
// call control, the ESL modules, the API and the UI. Every layer asks
// ModuleEnabled; nothing else decides.
//
// A module's state for a tenant resolves in this order:
//  1. The tenant's plan (TenantProfile) can exclude it. A plan that excludes a
//     module is a ceiling: the tenant can't turn it back on.
//  2. A tenant override (tenant admin or system admin).
//  3. The plan's own value, if it sets one.
//  4. The registry default.
//
// Only modules that are actually enforced belong in the registry, so a switch
// in the UI always means something.

// ModuleKey names a capability module.
type ModuleKey string

const (
	ModuleVoicemail ModuleKey = "voicemail"
	ModuleSoftphone ModuleKey = "softphone"
)

// ModuleDef describes one capability module.
type ModuleDef struct {
	Key         ModuleKey `json:"key"`
	Label       string    `json:"label"`
	Description string    `json:"description"`
	// Effects lists what turning the module off does, for the UI.
	Effects []string `json:"effects"`
	Default bool     `json:"default"`
	// FeatureCodeModule is the feature-code group whose codes belong to this
	// module; they stop working while the module is off.
	FeatureCodeModule FeatureCodeModule `json:"-"`
}

var moduleRegistry = []ModuleDef{
	{
		Key:         ModuleVoicemail,
		Label:       "Voicemail",
		Description: "Mailboxes, voicemail feature codes, voicemail as a call destination, voicemail-to-email and message lamps.",
		Effects: []string{
			"Unanswered, busy and DND calls are not sent to voicemail",
			"Voicemail feature codes (check, deposit) stop working",
			"Calls routed to a voicemail destination hear \"not available\"",
			"Voicemail pages and API return \"module disabled\"",
		},
		Default:           true,
		FeatureCodeModule: FCModuleVoicemail,
	},
	{
		Key:         ModuleSoftphone,
		Label:       "Softphones and apps",
		Description: "The web softphone and the desktop and mobile apps, signed in as an extension. Desk phones are not affected.",
		Effects: []string{
			"Softphones and apps can't sign in or register",
			"Calls to extensions no longer ring softphones and apps",
			"The Softphone page is hidden",
		},
		Default: true,
	},
}

// Modules returns the registry.
func Modules() []ModuleDef { return moduleRegistry }

// LookupModule returns a module definition.
func LookupModule(key ModuleKey) (ModuleDef, bool) {
	for _, m := range moduleRegistry {
		if m.Key == key {
			return m, true
		}
	}
	return ModuleDef{}, false
}

// ModuleForFeatureCodeAction returns the capability module that owns a
// feature-code action, if any.
func ModuleForFeatureCodeAction(action FeatureCodeAction) (ModuleKey, bool) {
	fcm := GetModuleForAction(action)
	if fcm == "" {
		return "", false
	}
	for _, m := range moduleRegistry {
		if m.FeatureCodeModule == fcm {
			return m.Key, true
		}
	}
	return "", false
}

// Module state scopes.
const (
	ModuleScopeProfile = "profile"
	ModuleScopeTenant  = "tenant"
)

// ModuleState is an explicit on/off for a module at one scope. No row means
// "inherit".
type ModuleState struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	UpdatedAt time.Time `json:"updated_at"`
	Scope     string    `json:"scope" gorm:"size:16;not null;uniqueIndex:idx_module_state"`
	ScopeID   uint      `json:"scope_id" gorm:"not null;uniqueIndex:idx_module_state"`
	Module    ModuleKey `json:"module" gorm:"size:64;not null;uniqueIndex:idx_module_state"`
	// Enabled has no gorm default on purpose: a default of true would turn an
	// explicit false into true on create.
	Enabled bool `json:"enabled" gorm:"not null"`
}

// TableName for ModuleState.
func (ModuleState) TableName() string { return "module_states" }

// Where a resolved module state came from.
const (
	ModuleSourceDefault = "default"
	ModuleSourceProfile = "profile"
	ModuleSourceTenant  = "tenant"
)

// ModuleStatus is a module's resolved state for one tenant.
type ModuleStatus struct {
	ModuleDef
	Enabled bool   `json:"enabled"`
	Source  string `json:"source"`
	// AllowedByPlan is false when the tenant's plan excludes the module; the
	// tenant can't turn it on.
	AllowedByPlan bool `json:"allowed_by_plan"`
	// Override is the tenant's own setting, nil when it inherits.
	Override *bool `json:"override"`
	// PlanValue is the plan's setting, nil when the plan doesn't set one.
	PlanValue *bool `json:"plan_value"`
}

// ErrModuleNotAllowed is returned when a tenant tries to turn on a module
// its plan excludes.
var ErrModuleNotAllowed = errors.New("module is not included in the tenant's plan")

// ErrUnknownModule is returned for a key not in the registry.
var ErrUnknownModule = errors.New("unknown module")

func resolveModule(def ModuleDef, plan, tenant *bool) ModuleStatus {
	st := ModuleStatus{ModuleDef: def, AllowedByPlan: true, Override: tenant, PlanValue: plan}
	switch {
	case plan != nil && !*plan:
		st.Enabled, st.Source, st.AllowedByPlan = false, ModuleSourceProfile, false
	case tenant != nil:
		st.Enabled, st.Source = *tenant, ModuleSourceTenant
	case plan != nil:
		st.Enabled, st.Source = *plan, ModuleSourceProfile
	default:
		st.Enabled, st.Source = def.Default, ModuleSourceDefault
	}
	return st
}

// loadModuleStates returns explicit states for a tenant and its plan.
func loadModuleStates(db *gorm.DB, tenantID uint) (plan, tenant map[ModuleKey]bool, err error) {
	plan, tenant = map[ModuleKey]bool{}, map[ModuleKey]bool{}
	var t Tenant
	if err := db.Select("id", "profile_id").First(&t, tenantID).Error; err != nil {
		return nil, nil, err
	}
	q := db.Where("scope = ? AND scope_id = ?", ModuleScopeTenant, tenantID)
	if t.ProfileID != nil {
		q = q.Or("scope = ? AND scope_id = ?", ModuleScopeProfile, *t.ProfileID)
	}
	var rows []ModuleState
	if err := q.Find(&rows).Error; err != nil {
		return nil, nil, err
	}
	for _, r := range rows {
		if r.Scope == ModuleScopeTenant {
			tenant[r.Module] = r.Enabled
		} else {
			plan[r.Module] = r.Enabled
		}
	}
	return plan, tenant, nil
}

func ptrIn(m map[ModuleKey]bool, k ModuleKey) *bool {
	if v, ok := m[k]; ok {
		return &v
	}
	return nil
}

// TenantModules returns every module's resolved state for a tenant.
func TenantModules(db *gorm.DB, tenantID uint) ([]ModuleStatus, error) {
	plan, tenant, err := loadModuleStates(db, tenantID)
	if err != nil {
		return nil, err
	}
	out := make([]ModuleStatus, 0, len(moduleRegistry))
	for _, def := range moduleRegistry {
		out = append(out, resolveModule(def, ptrIn(plan, def.Key), ptrIn(tenant, def.Key)))
	}
	return out, nil
}

// ModuleEnabled reports whether a tenant has a module. An unknown module is
// treated as enabled, so callers only gate what the registry knows about. If
// the state can't be read, the registry default is used.
func ModuleEnabled(db *gorm.DB, tenantID uint, key ModuleKey) bool {
	def, ok := LookupModule(key)
	if !ok {
		return true
	}
	plan, tenant, err := loadModuleStates(db, tenantID)
	if err != nil {
		return def.Default
	}
	return resolveModule(def, ptrIn(plan, key), ptrIn(tenant, key)).Enabled
}

// ModuleEnabledForDomain is ModuleEnabled for the tenant that owns domain.
// An unknown domain gets the registry default.
func ModuleEnabledForDomain(db *gorm.DB, domain string, key ModuleKey) bool {
	var t Tenant
	if err := db.Select("id").Where("domain = ?", domain).First(&t).Error; err != nil {
		def, ok := LookupModule(key)
		return !ok || def.Default
	}
	return ModuleEnabled(db, t.ID, key)
}

// setModuleState writes (enabled != nil) or clears (nil) one explicit state.
func setModuleState(db *gorm.DB, scope string, scopeID uint, key ModuleKey, enabled *bool) error {
	if _, ok := LookupModule(key); !ok {
		return ErrUnknownModule
	}
	if enabled == nil {
		return db.Where("scope = ? AND scope_id = ? AND module = ?", scope, scopeID, key).
			Delete(&ModuleState{}).Error
	}
	row := ModuleState{Scope: scope, ScopeID: scopeID, Module: key, Enabled: *enabled}
	return db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "scope"}, {Name: "scope_id"}, {Name: "module"}},
		DoUpdates: clause.AssignmentColumns([]string{"enabled", "updated_at"}),
	}).Create(&row).Error
}

// SetTenantModule sets a tenant's override; nil returns it to inheriting.
// Turning on a module the plan excludes fails with ErrModuleNotAllowed.
func SetTenantModule(db *gorm.DB, tenantID uint, key ModuleKey, enabled *bool) error {
	if enabled != nil && *enabled {
		plan, _, err := loadModuleStates(db, tenantID)
		if err != nil {
			return err
		}
		if v, ok := plan[key]; ok && !v {
			return ErrModuleNotAllowed
		}
	}
	return setModuleState(db, ModuleScopeTenant, tenantID, key, enabled)
}

// ProfileModules returns a plan's explicit module settings (nil = not set).
func ProfileModules(db *gorm.DB, profileID uint) (map[ModuleKey]*bool, error) {
	var rows []ModuleState
	if err := db.Where("scope = ? AND scope_id = ?", ModuleScopeProfile, profileID).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := map[ModuleKey]*bool{}
	for _, def := range moduleRegistry {
		out[def.Key] = nil
	}
	for _, r := range rows {
		v := r.Enabled
		out[r.Module] = &v
	}
	return out, nil
}

// SetProfileModule sets a plan's value for a module; nil clears it.
func SetProfileModule(db *gorm.DB, profileID uint, key ModuleKey, enabled *bool) error {
	return setModuleState(db, ModuleScopeProfile, profileID, key, enabled)
}
