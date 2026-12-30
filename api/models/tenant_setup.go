package models

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // validate time zones even where the host has no zoneinfo

	"gorm.io/gorm"
)

// New-tenant setup (FEATURE_PARITY_PLAN.md section 4). A system admin fills
// in one TenantSetupSpec; PlanTenantSetup checks all of it and works out
// exactly what will be created, and ApplyTenantSetup creates it in one
// transaction, so a failure leaves nothing half-made. The wizard shows the
// plan as its review step.

// Setup templates.
const (
	SetupTemplateBlank       = "blank"
	SetupTemplateSmallOffice = "small_office"
)

// TenantSetupSpec is what the new-tenant wizard sends.
type TenantSetupSpec struct {
	Name        string `json:"name"`
	Domain      string `json:"domain"`
	Description string `json:"description"`
	Timezone    string `json:"timezone"`
	ProfileID   *uint  `json:"profile_id"`
	// Modules overrides the plan per module: true/false; missing or null
	// follows the plan.
	Modules    map[ModuleKey]*bool `json:"modules"`
	Extensions struct {
		Start     string `json:"start"`
		Count     int    `json:"count"`
		Voicemail bool   `json:"voicemail"`
	} `json:"extensions"`
	Template string `json:"template"`
	// Numbers are inbound DIDs, routed to the template's main destination.
	Numbers []string `json:"numbers"`
	Admin   *struct {
		Username string `json:"username"`
		Email    string `json:"email"`
		Password string `json:"password"`
	} `json:"admin"`
}

// SetupError is a problem with one field of the spec.
type SetupError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

// TenantSetupPlan is what applying a spec creates.
type TenantSetupPlan struct {
	Spec       TenantSetupSpec `json:"-"`
	Name       string          `json:"name"`
	Domain     string          `json:"domain"`
	Timezone   string          `json:"timezone"`
	PlanName   string          `json:"plan_name,omitempty"`
	Modules    []ModuleStatus  `json:"modules"`
	Extensions []string        `json:"extensions"`
	Mailboxes  bool            `json:"mailboxes"` // one per extension
	// Small office template.
	RingGroup      string `json:"ring_group,omitempty"`
	GeneralMailbox string `json:"general_mailbox,omitempty"`
	BusinessHours  string `json:"business_hours,omitempty"`
	HoursNumber    string `json:"hours_number,omitempty"` // the time condition's extension
	// Numbers, normalized, and where they go.
	Numbers         []string `json:"numbers"`
	MainDestination string   `json:"main_destination"`
	AdminUsername   string   `json:"admin_username,omitempty"`
}

var (
	setupDomainRe  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)
	setupNumericRe = regexp.MustCompile(`^[0-9]{2,7}$`)
	setupEmailRe   = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
)

// Maximum extensions the wizard creates in one go.
const setupMaxExtensions = 500

// NormalizeDID turns a dialled form of a phone number into E.164: digits
// only, 10 digits get +1 (NANP), otherwise a leading +.
func NormalizeDID(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	d := b.String()
	switch {
	case d == "":
		return ""
	case len(d) == 10:
		return "+1" + d
	default:
		return "+" + d
	}
}

const passwordAlphabet = "abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// RandomPassword returns a random alphanumeric secret from crypto/rand.
func RandomPassword(n int) string {
	b := make([]byte, n)
	max := big.NewInt(int64(len(passwordAlphabet)))
	for i := range b {
		v, err := rand.Int(rand.Reader, max)
		if err != nil {
			panic("crypto/rand failed: " + err.Error())
		}
		b[i] = passwordAlphabet[v.Int64()]
	}
	return string(b)
}

// firstFree returns the first number from start (counting up) that isn't in
// taken.
func firstFree(start int, taken map[string]bool) string {
	for n := start; ; n++ {
		s := strconv.Itoa(n)
		if !taken[s] {
			taken[s] = true
			return s
		}
	}
}

// PlanTenantSetup checks a spec and works out what applying it creates.
// Every problem is returned, keyed by field, so the wizard can show them on
// the right step.
func PlanTenantSetup(db *gorm.DB, spec TenantSetupSpec) (*TenantSetupPlan, []SetupError) {
	var errs []SetupError
	add := func(field, format string, a ...interface{}) {
		errs = append(errs, SetupError{Field: field, Message: fmt.Sprintf(format, a...)})
	}
	spec.Name = strings.TrimSpace(spec.Name)
	spec.Domain = strings.ToLower(strings.TrimSpace(spec.Domain))
	spec.Timezone = strings.TrimSpace(spec.Timezone)
	if spec.Template == "" {
		spec.Template = SetupTemplateBlank
	}
	plan := &TenantSetupPlan{Name: spec.Name, Domain: spec.Domain, Timezone: spec.Timezone}

	// Basics
	if spec.Name == "" {
		add("name", "Enter a name")
	}
	if msg := TenantDomainProblem(db, spec.Domain, 0); msg != "" {
		add("domain", "%s", msg)
	}
	if spec.Timezone == "" {
		add("timezone", "Choose a time zone")
	} else if _, err := time.LoadLocation(spec.Timezone); err != nil {
		add("timezone", "Unknown time zone %q", spec.Timezone)
	}

	// Plan and modules
	var profile *TenantProfile
	if spec.ProfileID != nil {
		var p TenantProfile
		if err := db.First(&p, *spec.ProfileID).Error; err != nil {
			add("profile_id", "That plan doesn't exist")
		} else {
			profile = &p
			plan.PlanName = p.Name
		}
	}
	planValues := map[ModuleKey]*bool{}
	if profile != nil {
		planValues, _ = ProfileModules(db, profile.ID)
	}
	for key := range spec.Modules {
		if _, ok := LookupModule(key); !ok {
			add("modules", "Unknown module %q", key)
		}
	}
	for _, def := range Modules() {
		st := resolveModule(def, planValues[def.Key], spec.Modules[def.Key])
		if v := spec.Modules[def.Key]; v != nil && *v && !st.AllowedByPlan {
			add("modules", "%s isn't included in the plan", def.Label)
		}
		plan.Modules = append(plan.Modules, st)
	}
	moduleOn := func(k ModuleKey) bool {
		for _, m := range plan.Modules {
			if m.Key == k {
				return m.Enabled
			}
		}
		return true
	}
	vmOn := moduleOn(ModuleVoicemail)

	// Extensions
	ex := spec.Extensions
	taken := map[string]bool{}
	if ex.Count < 0 || ex.Count > setupMaxExtensions {
		add("extensions.count", "Create between 0 and %d extensions", setupMaxExtensions)
	} else if ex.Count > 0 {
		if !setupNumericRe.MatchString(ex.Start) || ex.Start[0] == '0' {
			add("extensions.start", "Extensions start at a number of 2 to 7 digits, not starting with 0")
		} else {
			start, _ := strconv.Atoi(ex.Start)
			last := start + ex.Count - 1
			if len(strconv.Itoa(last)) != len(ex.Start) {
				add("extensions.count", "%d extensions from %s would run past %d digits", ex.Count, ex.Start, len(ex.Start))
			}
			for n := start; n <= last; n++ {
				s := strconv.Itoa(n)
				plan.Extensions = append(plan.Extensions, s)
				taken[s] = true
			}
		}
	}
	if profile != nil {
		if max := profile.MaxExtensions; max >= 0 && ex.Count > max {
			add("extensions.count", "The plan allows %d extensions", max)
		}
	}
	plan.Mailboxes = ex.Voicemail && vmOn && ex.Count > 0

	// Template
	switch spec.Template {
	case SetupTemplateBlank:
		if len(plan.Extensions) > 0 {
			plan.MainDestination = "Extension " + plan.Extensions[0]
		}
	case SetupTemplateSmallOffice:
		if ex.Count == 0 {
			add("extensions.count", "The small office template needs at least one extension")
		}
		plan.RingGroup = firstFree(6000, taken)
		if vmOn {
			plan.GeneralMailbox = firstFree(9000, taken)
		}
		plan.BusinessHours = "Mon–Fri 09:00–17:00"
		plan.HoursNumber = firstFree(6100, taken)
		plan.MainDestination = "Business hours: reception ring group " + plan.RingGroup + ", otherwise "
		if plan.GeneralMailbox != "" {
			plan.MainDestination += "general mailbox " + plan.GeneralMailbox
		} else {
			plan.MainDestination += "hang up"
		}
		if profile != nil && profile.MaxRingGroups == 0 {
			add("template", "The plan allows no ring groups")
		}
	default:
		add("template", "Unknown template %q", spec.Template)
	}
	if profile != nil && profile.MaxVoicemailBoxes >= 0 {
		boxes := 0
		if plan.Mailboxes {
			boxes += ex.Count
		}
		if plan.GeneralMailbox != "" {
			boxes++
		}
		if boxes > profile.MaxVoicemailBoxes {
			add("extensions.voicemail", "That makes %d mailboxes; the plan allows %d", boxes, profile.MaxVoicemailBoxes)
		}
	}

	// Numbers
	seen := map[string]bool{}
	for _, raw := range spec.Numbers {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		n := NormalizeDID(raw)
		if len(n) < 8 || len(n) > 16 {
			add("numbers", "%q isn't a phone number", raw)
			continue
		}
		if seen[n] {
			continue
		}
		seen[n] = true
		var owned int64
		db.Model(&Destination{}).Where("destination_number = ?", n).Count(&owned)
		if owned > 0 {
			add("numbers", "%s already belongs to a tenant", n)
			continue
		}
		plan.Numbers = append(plan.Numbers, n)
	}
	if len(plan.Numbers) > 0 && plan.MainDestination == "" {
		add("numbers", "Numbers need somewhere to ring: create at least one extension")
	}

	// Admin
	if a := spec.Admin; a != nil && (a.Username != "" || a.Email != "" || a.Password != "") {
		a.Username, a.Email = strings.TrimSpace(a.Username), strings.TrimSpace(a.Email)
		if a.Username == "" {
			add("admin.username", "Enter a username")
		} else {
			var n int64
			db.Model(&User{}).Where("username = ?", a.Username).Count(&n)
			if n > 0 {
				add("admin.username", "That username is taken")
			}
		}
		if !setupEmailRe.MatchString(a.Email) {
			add("admin.email", "Enter an email address")
		} else {
			var n int64
			db.Model(&User{}).Where("email = ?", a.Email).Count(&n)
			if n > 0 {
				add("admin.email", "A user with that email already exists")
			}
		}
		if len(a.Password) < 8 {
			add("admin.password", "Use at least 8 characters")
		}
		if profile != nil && profile.MaxUsers == 0 {
			add("admin.username", "The plan allows no users")
		}
		plan.AdminUsername = a.Username
	} else {
		spec.Admin = nil
	}

	plan.Spec = spec
	return plan, errs
}

// TenantSetupResult is what ApplyTenantSetup created.
type TenantSetupResult struct {
	Tenant          Tenant `json:"tenant"`
	Extensions      int    `json:"extensions"`
	Mailboxes       int    `json:"mailboxes"`
	RingGroupID     uint   `json:"ring_group_id,omitempty"`
	TimeConditionID uint   `json:"time_condition_id,omitempty"`
	Numbers         int    `json:"numbers"`
	AdminUserID     uint   `json:"admin_user_id,omitempty"`
}

// ApplyTenantSetup creates everything in the plan in one transaction.
func ApplyTenantSetup(db *gorm.DB, plan *TenantSetupPlan) (*TenantSetupResult, error) {
	spec := plan.Spec
	res := &TenantSetupResult{}
	err := db.Transaction(func(tx *gorm.DB) error {
		settings, _ := json.Marshal(map[string]string{"timezone": spec.Timezone})
		tenant := Tenant{
			Name: spec.Name, Domain: spec.Domain, Description: spec.Description,
			Enabled: true, ProfileID: spec.ProfileID, Settings: string(settings),
		}
		if err := tx.Create(&tenant).Error; err != nil {
			return fmt.Errorf("create tenant: %w", err)
		}
		if err := ProvisionTenant(tx, &tenant); err != nil {
			return fmt.Errorf("provision tenant: %w", err)
		}
		for key, v := range spec.Modules {
			if v == nil {
				continue
			}
			if err := SetTenantModule(tx, tenant.ID, key, v); err != nil {
				return fmt.Errorf("module %s: %w", key, err)
			}
		}

		// Extensions and their mailboxes
		var extIDs []uint
		for _, num := range plan.Extensions {
			ext := Extension{
				TenantID: tenant.ID, Extension: num, Password: RandomPassword(20),
				Enabled: true, Domain: tenant.Domain, UserContext: tenant.Domain,
				EffectiveCallerIDName: "Extension " + num, EffectiveCallerIDNumber: num,
				DirectoryFirstName: "Extension", DirectoryLastName: num, DirectoryVisible: true,
				VoicemailEnabled: plan.Mailboxes,
			}
			if err := tx.Create(&ext).Error; err != nil {
				return fmt.Errorf("extension %s: %w", num, err)
			}
			if !plan.Mailboxes {
				// default:true on the column turns false into true on create
				tx.Model(&ext).Update("voicemail_enabled", false)
			} else {
				box := VoicemailBox{TenantID: tenant.ID, ExtensionID: ext.ID, Extension: num, Enabled: true}
				if err := tx.Create(&box).Error; err != nil {
					return fmt.Errorf("mailbox %s: %w", num, err)
				}
				res.Mailboxes++
			}
			extIDs = append(extIDs, ext.ID)
			res.Extensions++
		}

		// Where numbers go
		mainType, mainTarget := "", ""
		if len(plan.Extensions) > 0 {
			mainType, mainTarget = DestExtension, plan.Extensions[0]
		}
		if spec.Template == SetupTemplateSmallOffice {
			closedType, closedTarget := DestHangup, ""
			if plan.GeneralMailbox != "" {
				box := VoicemailBox{TenantID: tenant.ID, Extension: plan.GeneralMailbox, Enabled: true}
				if err := tx.Create(&box).Error; err != nil {
					return fmt.Errorf("general mailbox: %w", err)
				}
				res.Mailboxes++
				closedType, closedTarget = DestVoicemail, plan.GeneralMailbox
			}
			rg := RingGroup{
				TenantID: tenant.ID, Name: "Reception", Extension: plan.RingGroup,
				Strategy: RingStrategySimultaneous, RingTimeout: 30, Enabled: true,
				TimeoutDestinationType: closedType, TimeoutDestination: closedTarget,
			}
			if err := tx.Create(&rg).Error; err != nil {
				return fmt.Errorf("ring group: %w", err)
			}
			for i, id := range extIDs {
				d := RingGroupDestination{
					RingGroupID: rg.ID, ExtensionID: id, TenantID: tenant.ID,
					DestinationType: DestExtension, Destination: plan.Extensions[i],
					Timeout: 30, Priority: 1,
				}
				if err := tx.Create(&d).Error; err != nil {
					return fmt.Errorf("ring group member: %w", err)
				}
			}
			res.RingGroupID = rg.ID
			tc := TimeCondition{
				TenantID: tenant.ID, Name: "Business hours", Extension: plan.HoursNumber, Timezone: spec.Timezone,
				Rules:         TimeRules{{Weekdays: []int{1, 2, 3, 4, 5}, StartTime: "09:00", EndTime: "17:00"}},
				MatchDestType: DestRingGroup, MatchDestValue: plan.RingGroup,
				NoMatchDestType: closedType, NoMatchDestValue: closedTarget, Enabled: true,
			}
			if err := tx.Create(&tc).Error; err != nil {
				return fmt.Errorf("business hours: %w", err)
			}
			res.TimeConditionID = tc.ID
			mainType, mainTarget = DestTimeCondition, plan.HoursNumber
		}
		for _, n := range plan.Numbers {
			d := Destination{
				TenantID: tenant.ID, DestinationNumber: n, Enabled: true,
				Description:     "Added when the tenant was created",
				DestinationType: mainType, DestinationTarget: mainTarget,
			}
			if err := tx.Create(&d).Error; err != nil {
				return fmt.Errorf("number %s: %w", n, err)
			}
			res.Numbers++
		}

		if a := spec.Admin; a != nil {
			tid := tenant.ID
			u := User{Username: a.Username, Email: a.Email, Role: RoleTenantAdmin, TenantID: &tid}
			if err := u.SetPassword(a.Password); err != nil {
				return fmt.Errorf("admin password: %w", err)
			}
			if err := tx.Create(&u).Error; err != nil {
				return fmt.Errorf("admin user: %w", err)
			}
			res.AdminUserID = u.ID
		}
		res.Tenant = tenant
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// TenantDomainProblem says why a tenant can't have this SIP domain, or ""
// if it can. exceptID is the tenant itself when it is changing.
func TenantDomainProblem(db *gorm.DB, domain string, exceptID uint) string {
	switch {
	case domain == "":
		return "Enter the tenant's SIP domain"
	case !setupDomainRe.MatchString(domain):
		return "Use a domain name such as acme.example.com"
	}
	var n int64
	db.Unscoped().Model(&Tenant{}).Where("domain = ? AND id <> ?", domain, exceptID).Count(&n)
	if n > 0 {
		return "Another tenant already uses " + domain
	}
	return ""
}
