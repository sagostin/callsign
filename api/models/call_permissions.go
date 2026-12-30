package models

import (
	"fmt"
	"regexp"
	"strings"

	"gorm.io/gorm"
)

// Call classes. An outbound route may carry one (its TollAllow); an
// extension's toll_allow lists the classes it may call. Empty toll_allow
// means every class, so extensions nobody restricted keep working.
const (
	TollNone          = "none" // no outbound calls except emergency
	TollEmergency     = "emergency"
	TollInternational = "international"
	// TollNoInternational is what "International calls" off allows.
	TollNoInternational = "local,domestic,emergency"
)

// EmergencyNumbers are numbers no call restriction ever blocks, for tenants
// in every country. A country can have more (Country.IsEmergency).
var EmergencyNumbers = []string{"911", "933", "112", "999", "000", "110", "119", "111"}

// TollAllowFor turns the two switches profiles used to have into a
// toll_allow list.
func TollAllowFor(outbound, international bool) string {
	switch {
	case !outbound:
		return TollNone
	case !international:
		return TollNoInternational
	}
	return ""
}

// EffectivePermissions is what an extension may do, from its profile when
// it has one, otherwise from its own settings.
type EffectivePermissions struct {
	TollAllow      string   // "" = every class
	Tags           []string // its own, its class of service's and its profile's, for routing rules
	Location       uint     // where it is (Location.ID), 0 for the tenant's default
	Portal         bool
	RecordInbound  bool
	RecordOutbound bool
	// RecordingFixed: the extension's own recording switch doesn't count (a
	// locked plan or system value, or its profile, decides).
	RecordingFixed bool
	Monitor        bool   // may eavesdrop / whisper / barge
	ForwardOutside bool   // may forward calls outside the PBX
	Source         string // "profile" or "extension"
	// Profile-only: feature codes it may not use, and its ring time.
	DisabledFeatureCodes []uint
	RingTimeout          *int
	profileRecording     *bool
	profileClass         *uint
	profileTags          []string
}

// EffectivePermissionsOf resolves an extension's permissions. A class of
// service decides the calls it may make, over its own toll_allow: its own
// class, or else its profile's.
func EffectivePermissionsOf(db *gorm.DB, ext *Extension) EffectivePermissions {
	p := permissionsOf(db, ext)
	p.Tags = append([]string{}, ext.Tags...)
	if e := WithProfile(db, ext); e.LocationID != nil {
		p.Location = *e.LocationID
	}
	class := ext.ClassOfServiceID
	if class == nil {
		class = p.profileClass
	}
	if class != nil {
		var cos ClassOfService
		if db.Select("toll_allow", "tags").Where("id = ? AND tenant_id = ?", *class, ext.TenantID).First(&cos).Error == nil {
			p.TollAllow = cos.TollAllow
			p.Tags = addTags(p.Tags, cos.Tags)
		} else {
			p.TollAllow = TollNone // it was deleted: fail closed
		}
	}
	p.Tags = addTags(p.Tags, p.profileTags)
	d, _ := LookupSetting(ModuleRecording, SetRCAutomatic)
	rec := tenantLayers(db, ext.TenantID).WithExtension(ExtensionOverrides(ext)).Resolve(d, SettingScopeExtension)
	if v, _ := rec.Value.(string); rec.LockedBy != "" || p.profileRecording == nil {
		p.RecordInbound, p.RecordOutbound = recordFlags(v)
		p.RecordingFixed = rec.LockedBy != ""
	} else {
		p.RecordInbound, p.RecordOutbound, p.RecordingFixed = *p.profileRecording, *p.profileRecording, true
	}
	return p
}

func permissionsOf(db *gorm.DB, ext *Extension) EffectivePermissions {
	if ext.ProfileID != nil {
		var p ExtensionProfile
		if db.Select("id", "permissions", "call_handling", "class_of_service_id", "tags").First(&p, *ext.ProfileID).Error == nil {
			tollAllow := strings.TrimSpace(ext.TollAllow)
			if t := p.Permissions.oldTollAllow(); t != nil {
				tollAllow = *t
			}
			return EffectivePermissions{
				TollAllow:      tollAllow,
				Portal:         p.Permissions.Portal,
				Monitor:        p.Permissions.Monitor,
				ForwardOutside: p.Permissions.ForwardOutside == nil || *p.Permissions.ForwardOutside,
				Source:         "profile",

				DisabledFeatureCodes: p.Permissions.DisabledFeatureCodes,
				RingTimeout:          p.CallHandling.RingTimeout,
				profileRecording:     p.Permissions.Recording,
				profileClass:         p.ClassOfServiceID,
				profileTags:          p.Tags,
			}
		}
	}
	return EffectivePermissions{
		TollAllow:      strings.TrimSpace(ext.TollAllow),
		Portal:         !ext.PortalDisabled,
		Monitor:        ext.MonitorCalls,
		ForwardOutside: true,
		Source:         "extension",
	}
}

// MonitorExtensions are the tenant's extensions that may listen in on calls,
// as permissionsOf decides for one.
func MonitorExtensions(db *gorm.DB, tenantID uint) ([]Extension, error) {
	var profiles []ExtensionProfile
	if err := db.Select("id", "permissions").Where("tenant_id = ?", tenantID).Find(&profiles).Error; err != nil {
		return nil, err
	}
	monitor := map[uint]bool{}
	for _, p := range profiles {
		monitor[p.ID] = p.Permissions.Monitor
	}
	var all, out []Extension
	if err := db.Where("tenant_id = ? AND enabled = ?", tenantID, true).Order("extension").Find(&all).Error; err != nil {
		return nil, err
	}
	for _, e := range all {
		may := e.MonitorCalls
		if e.ProfileID != nil {
			if m, ok := monitor[*e.ProfileID]; ok {
				may = m
			}
		}
		if may {
			out = append(out, e)
		}
	}
	return out, nil
}

// WithEffectiveRecording returns a copy of ext whose record flags are the
// effective ones, for code that reads them off the extension.
func WithEffectiveRecording(db *gorm.DB, ext *Extension) *Extension {
	if ext == nil {
		return ext
	}
	p := EffectivePermissionsOf(db, ext)
	c := *ext
	c.RecordInbound, c.RecordOutbound = &p.RecordInbound, &p.RecordOutbound
	return &c
}

// ValidTollAllow reports whether s is a list of call class names.
func ValidTollAllow(s string) bool {
	return tollAllowRE.MatchString(strings.TrimSpace(s))
}

var tollAllowRE = regexp.MustCompile(`^$|^[a-z_]+(\s*,\s*[a-z_]+)*$`)

// numberDecidedClasses are decided by the number dialled and the tenant's
// country (the call class guard, NumberBarred), not by the route: one
// system route carries national calls for one tenant and international
// calls for another.
var numberDecidedClasses = map[string]bool{"local": true, "domestic": true, TollInternational: true}

// RouteOwnClass is the class a route itself carries (premium, say), ""
// when the number decides it (local, domestic, international).
func RouteOwnClass(routeClass string) string { return routeClassFor(routeClass) }

// routeClassFor is the class a route itself restricts by, "" when the
// number decides.
func routeClassFor(routeClass string) string {
	routeClass = strings.ToLower(strings.TrimSpace(routeClass))
	if numberDecidedClasses[routeClass] {
		return ""
	}
	return routeClass
}

// TollAllowed reports whether a caller with these classes may use a route
// of this class. Emergency routes are always allowed; a route without a
// class, or with one the number decides (local, domestic, international),
// is open to anyone allowed outbound calls at all.
func TollAllowed(callerClasses, routeClass string, emergency bool) bool {
	callerClasses = strings.ToLower(strings.TrimSpace(callerClasses))
	routeClass = routeClassFor(routeClass)
	if emergency || routeClass == TollEmergency || callerClasses == "" {
		return true
	}
	if callerClasses == TollNone {
		return false
	}
	if routeClass == "" {
		return true
	}
	for _, c := range strings.Split(callerClasses, ",") {
		if c = strings.TrimSpace(c); c == routeClass || c == "all" {
			return true
		}
	}
	return false
}

// RouteIsEmergency reports whether a route's number pattern matches an
// emergency number, so no restriction blocks it even if it has no class.
func RouteIsEmergency(pattern string) bool {
	re, err := regexp.Compile(pattern)
	if err != nil || pattern == "" {
		return false
	}
	for _, n := range EmergencyNumbers {
		if re.MatchString(n) {
			return true
		}
	}
	return false
}

// TollAllowCondition is the regex a route's ${toll_allow} condition uses
// in the XML dialplan, or "" when the route needs none. It mirrors
// TollAllowed; an empty toll_allow (calls the PBX itself places) passes.
func TollAllowCondition(routeClass string, emergency bool) string {
	routeClass = routeClassFor(routeClass)
	if emergency || routeClass == TollEmergency {
		return ""
	}
	if routeClass == "" {
		return `^(?!none$)`
	}
	return `^$|(^|,)\s*(all|` + regexp.QuoteMeta(routeClass) + `)\s*(,|$)`
}

var (
	externalNumberRE     = regexp.MustCompile(OutsideNumberExpression)
	internationalClassRE = regexp.MustCompile(`(^|,)\s*(all|international)\s*(,|$)`)
)

// NumberBarred applies the same rules as the dialplan's call class guard
// (freeswitch.callClassGuard) to a dialled number, after translation to
// E.164: outbound off bars any number of 7+ digits; a list without
// "international" bars numbers outside the tenant's country.
func NumberBarred(tollAllow, dest string, country Country) bool {
	t := strings.ToLower(strings.TrimSpace(tollAllow))
	switch {
	case t == "":
		return false
	case t == TollNone && externalNumberRE.MatchString(dest):
		return true
	case !internationalClassRE.MatchString(t) && country.IsInternational(dest):
		return true
	}
	return false
}

// OutboundRouteClass guesses a route's call class from its number
// pattern, for routes saved before classes existed.
func OutboundRouteClass(r *DefaultOutboundRoute) string {
	pattern := r.DialString
	if pattern == "" {
		pattern = "^" + regexp.QuoteMeta(r.DigitPrefix) + `\d*$`
	}
	switch {
	case r.DigitPrefix == "+" || strings.HasPrefix(r.DigitPrefix, "011") || strings.HasPrefix(r.DigitPrefix, "00"):
		return TollInternational
	case strings.HasPrefix(r.DigitPrefix, "+1"):
		return "domestic"
	case strings.HasPrefix(r.DigitPrefix, "+"):
		return TollInternational
	case r.DigitMax <= 3 && RouteIsEmergency(pattern):
		return TollEmergency
	case r.DigitPrefix == "1":
		return "domestic"
	}
	return "local"
}

// ClassifyOutboundRoutes gives every route without a call class one, once.
func ClassifyOutboundRoutes(db *gorm.DB) error {
	return RunOnce(db, "outbound_route_classes_v1", func(tx *gorm.DB) error {
		var routes []DefaultOutboundRoute
		if err := tx.Where("toll_allow = '' OR toll_allow IS NULL").Find(&routes).Error; err != nil {
			return err
		}
		for i := range routes {
			if err := tx.Model(&routes[i]).Update("toll_allow", OutboundRouteClass(&routes[i])).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// RoutePattern matches numbers of minLen..maxLen digits (prefix included,
// a leading + not counted) that start with prefix, capturing what the
// route sends: the number less its first strip characters (a leading +
// counts as one). The prefix is kept unless strip removes it: a 911 route
// sends 911, a +1 route +1….
func RoutePattern(prefix string, minLen, maxLen, strip int) string {
	if !strings.HasPrefix(prefix, "+") {
		return digitsRoutePattern(prefix, minLen, maxLen, strip)
	}
	inner := digitsRoutePattern(prefix[1:], minLen, maxLen, max(strip-1, 0))
	if strip == 0 {
		return `^(\+` + strings.TrimPrefix(inner, "^(")
	}
	return `^\+` + strings.TrimPrefix(inner, "^")
}

func digitsRoutePattern(prefix string, minLen, maxLen, strip int) string {
	lo, hi := max(minLen-len(prefix), 0), max(maxLen-len(prefix), 0)
	if strip <= len(prefix) {
		return fmt.Sprintf(`^%s(%s\d{%d,%d})$`, regexp.QuoteMeta(prefix[:strip]), regexp.QuoteMeta(prefix[strip:]), lo, hi)
	}
	k := strip - len(prefix)
	return fmt.Sprintf(`^%s\d{%d}(\d{%d,%d})$`, regexp.QuoteMeta(prefix), k, max(lo-k, 0), max(hi-k, 0))
}

// Pattern is the regex a route matches dialled (E.164-translated) numbers
// with; its first group is what the route sends before PrependDigits.
func (r *DefaultOutboundRoute) Pattern() string {
	if r.DialString != "" {
		return r.DialString
	}
	return RoutePattern(r.DigitPrefix, r.DigitMin, r.DigitMax, r.StripDigits)
}

// Send returns what the route sends to the carrier for a dialled number,
// and whether the route matches it at all. The dialplan bridges the same
// "PrependDigits$1".
func (r *DefaultOutboundRoute) Send(dest string) (string, bool) {
	pattern := r.Pattern()
	// Without a prefix, a tenant's rule or one with a number list is for any
	// number. For the provider's other routes that means those without a +.
	if r.DigitPrefix == "" && r.DialString == "" && strings.HasPrefix(dest, "+") && (r.TenantID != nil || r.NumberListID != nil) {
		pattern = RoutePattern("+", r.DigitMin, r.DigitMax, r.StripDigits)
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return "", false
	}
	m := re.FindStringSubmatch(dest)
	if m == nil {
		return "", false
	}
	sent := m[0]
	if len(m) > 1 {
		sent = m[1]
	}
	return r.PrependDigits + sent, true
}
