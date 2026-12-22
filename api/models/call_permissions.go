package models

import (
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

// EmergencyNumbers are numbers no call restriction ever blocks.
var EmergencyNumbers = []string{"911", "933", "112", "999", "000", "110", "119"}

// TollAllowFor turns the two permission switches into a toll_allow list.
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
	TollAllow      string // "" = every class
	Portal         bool
	RecordInbound  bool
	RecordOutbound bool
	Source         string // "profile" or "extension"
}

// EffectivePermissionsOf resolves an extension's permissions.
func EffectivePermissionsOf(db *gorm.DB, ext *Extension) EffectivePermissions {
	if ext.ProfileID != nil {
		var p ExtensionProfile
		if db.Select("id", "permissions").First(&p, *ext.ProfileID).Error == nil {
			return EffectivePermissions{
				TollAllow:      TollAllowFor(p.Permissions.Outbound, p.Permissions.International),
				Portal:         p.Permissions.Portal,
				RecordInbound:  p.Permissions.Recording,
				RecordOutbound: p.Permissions.Recording,
				Source:         "profile",
			}
		}
	}
	return EffectivePermissions{
		TollAllow:      strings.TrimSpace(ext.TollAllow),
		Portal:         !ext.PortalDisabled,
		RecordInbound:  ext.RecordInbound,
		RecordOutbound: ext.RecordOutbound,
		Source:         "extension",
	}
}

// WithEffectiveRecording returns a copy of ext whose record flags are the
// effective ones, for code that reads them off the extension.
func WithEffectiveRecording(db *gorm.DB, ext *Extension) *Extension {
	if ext == nil || ext.ProfileID == nil {
		return ext
	}
	p := EffectivePermissionsOf(db, ext)
	c := *ext
	c.RecordInbound, c.RecordOutbound = p.RecordInbound, p.RecordOutbound
	return &c
}

// ValidTollAllow reports whether s is a list of call class names.
func ValidTollAllow(s string) bool {
	return tollAllowRE.MatchString(strings.TrimSpace(s))
}

var tollAllowRE = regexp.MustCompile(`^$|^[a-z_]+(\s*,\s*[a-z_]+)*$`)

// TollAllowed reports whether a caller with these classes may use a route
// of this class. Emergency routes are always allowed; a route without a
// class is open to anyone allowed outbound calls at all.
func TollAllowed(callerClasses, routeClass string, emergency bool) bool {
	callerClasses = strings.ToLower(strings.TrimSpace(callerClasses))
	routeClass = strings.ToLower(strings.TrimSpace(routeClass))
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
	routeClass = strings.ToLower(strings.TrimSpace(routeClass))
	if emergency || routeClass == TollEmergency {
		return ""
	}
	if routeClass == "" {
		return `^(?!none$)`
	}
	return `^$|(^|,)\s*(all|` + regexp.QuoteMeta(routeClass) + `)\s*(,|$)`
}

var (
	externalNumberRE      = regexp.MustCompile(`^\+?\d{7,}$`)
	internationalNumberRE = regexp.MustCompile(`^(011|00|\+[02-9])`)
	internationalClassRE  = regexp.MustCompile(`(^|,)\s*(all|international)\s*(,|$)`)
)

// NumberBarred applies the same rules as the dialplan's call class guard
// (freeswitch.callClassGuard) to a dialled number: outbound off bars any
// number of 7+ digits; a list without "international" bars 011, 00 and
// non-+1 numbers.
func NumberBarred(tollAllow, dest string) bool {
	t := strings.ToLower(strings.TrimSpace(tollAllow))
	switch {
	case t == "":
		return false
	case t == TollNone && externalNumberRE.MatchString(dest):
		return true
	case !internationalClassRE.MatchString(t) && internationalNumberRE.MatchString(dest):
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
	case strings.HasPrefix(r.DigitPrefix, "011") || strings.HasPrefix(r.DigitPrefix, "00"):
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
