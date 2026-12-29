package handlers

import (
	"errors"
	"fmt"
	"regexp"
	"regexp/syntax"
	"strings"

	"callsign/models"

	log "github.com/sirupsen/logrus"
)

// Where a tenant's dialplan may send a call. Outside calls go through
// "transfer", which puts them on the outbound routes; a tenant never names a
// trunk or an outside address itself. Each application that can place a call
// takes only the forms listed here, as FreeSWITCH has too many ways to write
// one to refuse them by name.

var (
	errOutsideTarget = errors.New(`bridge: only extensions can be called here, like user/1001@${domain_name}. For an outside number use "transfer" with the number; trunks and outside addresses are set up by a system admin`)

	dialOptions = regexp.MustCompile(`^(?:\{([^{}\[\]$]*)\}|\[([^{}\[\]$]*)\])`)
	dialTarget  = regexp.MustCompile(`^(?:user|group)/([\w.+*#-]+)(?:@([\w.-]+))?$`)
	loopTarget  = regexp.MustCompile(`^loopback/([\w.+*#-]+)/([\w.-]+)(?:/(?i:xml))?$`)
	dialSplit   = regexp.MustCompile(`:_:|[,|]`)

	plainNumber    = regexp.MustCompile(`^[\w.+*#-]+$`)
	conferenceRoom = regexp.MustCompile(`^([\w.-]+)(?:@[\w.-]+)?(?:\+\d*)?(?:\+flags\{[a-z|-]*\})?$`)
	variableName   = regexp.MustCompile(`^(?i:nolocal:)?[\w.-]+$`)
	ownLot         = regexp.MustCompile(`^(?:-\w+)?$`)
	digitsOnlyRE   = regexp.MustCompile(`^\d+$`)
	dialDigits     = regexp.MustCompile(`^[\d*#+]+$`)
	captureRef     = regexp.MustCompile(`\$[1-9]`)
)

// dialOptionNames are the options a bridge may carry.
var dialOptionNames = map[string]bool{
	"call_timeout": true, "originate_timeout": true, "leg_timeout": true, "leg_delay_start": true,
	"ignore_early_media": true, "ringback": true, "instant_ringback": true, "alert_info": true,
	"origination_caller_id_name": true, "origination_caller_id_number": true,
	"sip_auto_answer": true, "hangup_after_bridge": true, "continue_on_fail": true,
}

// steeringMarkers are parts of the names of channel variables that decide
// where a call goes, or that CallSign counts and limits calls by.
var steeringMarkers = []string{
	"callsign_", "tenant_id", "domain", "context", "dialplan", "transfer", "fallback",
	"orbit", "_exten", "exec", "loopback", "campon", "sip_route", "sip_invite",
	"sip_network", "sip_req", "sip_to_uri", "fs_path", "dial_string", "gateway",
	"sound_prefix", "sounds_dir", "recordings_dir", "record_path", "playback_delimiter",
}

// holdsSound reports whether a channel variable names a sound to play.
func holdsSound(name string) bool {
	for _, m := range []string{"ringback", "music", "sound", "moh", "announce", "greeting"} {
		if strings.Contains(name, m) {
			return true
		}
	}
	return false
}

// checkCallTarget refuses an action that would call or send a call anywhere
// but the tenant's own numbers and outbound routes, or use another tenant's
// files, rooms, parked calls or queues.
func checkCallTarget(app, data, domain string, tenantID uint) error {
	if domain == "" {
		domain = "this-tenant.invalid" // not known yet: only ${domain_name} fits
	}
	// The only variable a target may hold: others could be set to a trunk.
	target := strings.ReplaceAll(strings.TrimSpace(data), "${domain_name}", domain)
	own := func(d string) bool { return d == domain }
	sound := func(ref string) error { return models.CheckTenantSound(tenantID, domain, ref) }
	switch app {
	case "bridge":
		for strings.HasPrefix(target, "{") {
			rest, err := cutDialOptions(target, sound)
			if err != nil {
				return err
			}
			target = rest
		}
		for _, leg := range dialSplit.Split(maskOptions(target), -1) {
			leg = strings.TrimSpace(leg)
			if m := dialTarget.FindStringSubmatch(leg); m != nil && (m[2] == "" || own(m[2])) {
				continue
			}
			if m := loopTarget.FindStringSubmatch(leg); m != nil && own(m[2]) {
				continue
			}
			return errOutsideTarget
		}
		return checkLegOptions(target, sound)
	case "transfer":
		f := strings.Fields(target)
		if len(f) > 1 && (f[0] == "-bleg" || f[0] == "-both") {
			f = f[1:]
		}
		if len(f) == 0 || !plainNumber.MatchString(f[0]) {
			return errors.New("transfer: enter one number, like 1001 XML ${domain_name}")
		}
		if len(f) == 1 || len(f) == 3 && strings.EqualFold(f[1], "xml") && own(f[2]) {
			return nil
		}
		if len(f) == 3 && strings.EqualFold(f[1], "xml") {
			return fmt.Errorf("transfer: context %q is not this tenant's", f[2])
		}
		return errors.New("transfer: use a number alone, or a number followed by XML ${domain_name}")
	case "conference":
		if !conferenceRoom.MatchString(target) {
			return errors.New("conference: enter a room, like 3000@default")
		}
		room := conferenceRoom.FindStringSubmatch(target)[1]
		if rest, ok := strings.CutPrefix(room, domain+"-"); strings.ContainsAny(room, "-.") && (!ok || strings.ContainsAny(rest, "-.")) {
			return errors.New("conference: to join one of your rooms use ${domain_name}-<number>; other names can't have - or . in them")
		}
	case "valet_park":
		// CallSign's lots are <domain> and <domain>-<lot>.
		lot, _, _ := strings.Cut(target, " ")
		if rest, ok := strings.CutPrefix(lot, domain); !(ok && ownLot.MatchString(rest)) && !digitsOnlyRE.MatchString(lot) {
			return errors.New("valet_park: the lot must be a number, ${domain_name} or ${domain_name}-<lot>")
		}
	case "callcenter":
		if queue, d, ok := strings.Cut(strings.Trim(target, `'"`), "@"); strings.ContainsAny(queue, "${") || ok && !own(d) {
			return errors.New("callcenter: use one of your queues, like sales@${domain_name}")
		}
	case "playback", "endless_playback":
		if err := sound(target); err != nil {
			return fmt.Errorf("%s: %v", app, err)
		}
	case "gentones":
		if err := models.CheckTone(target); err != nil {
			return fmt.Errorf("%s: %v", app, err)
		}
	case "record_session":
		if err := models.CheckTenantRecording(domain, target); err != nil {
			return fmt.Errorf("%s: %v", app, err)
		}
	case "limit":
		// limit <backend> <realm> <id> [<max>[/<seconds>] [<number when full>]]
		f := strings.Fields(target)
		if len(f) < 3 || len(f) > 5 || strings.ContainsAny(target, "$'") || strings.HasPrefix(strings.ToLower(f[1]), "callsign") ||
			len(f) == 5 && !plainNumber.MatchString(f[4]) {
			return errors.New("limit: use <backend> <realm> <id> <max>, and a number to send callers to when it is full")
		}
	case "set", "export", "unset":
		name, value, _ := strings.Cut(target, "=")
		name = strings.ToLower(strings.TrimSpace(name))
		if !variableName.MatchString(name) {
			return fmt.Errorf("%s: %q is not a variable name", app, name)
		}
		for _, m := range steeringMarkers {
			if strings.Contains(name, m) && name != "transfer_ringback" {
				return fmt.Errorf("%s: %q can't be changed in tenant dialplans", app, name)
			}
		}
		if app != "unset" && value != "" && holdsSound(name) {
			if err := sound(value); err != nil {
				return fmt.Errorf("%s %s: %v", app, name, err)
			}
		}
	}
	return nil
}

// cutDialOptions checks the {options} or [options] s starts with and returns
// what follows them.
func cutDialOptions(s string, sound func(string) error) (string, error) {
	m := dialOptions.FindStringSubmatch(s)
	if m == nil {
		return "", errOutsideTarget
	}
	for _, o := range strings.Split(m[1]+m[2], ",") {
		name, value, _ := strings.Cut(o, "=")
		if name = strings.TrimSpace(name); name != "" && !dialOptionNames[strings.ToLower(name)] {
			return "", fmt.Errorf("bridge: option %q is not allowed in tenant dialplans", name)
		}
		if value != "" && holdsSound(strings.ToLower(name)) {
			if err := sound(value); err != nil {
				return "", fmt.Errorf("bridge %s: %v", name, err)
			}
		}
	}
	return s[len(m[0]):], nil
}

var legOptions = regexp.MustCompile(`(^|:_:|[,|])\s*\[[^\[\]{}$]*\]`)

// maskOptions takes the [options] off the start of each leg; their commas
// don't separate legs.
func maskOptions(s string) string { return legOptions.ReplaceAllString(s, "$1") }

func checkLegOptions(s string, sound func(string) error) error {
	for _, o := range legOptions.FindAllString(s, -1) {
		if _, err := cutDialOptions(o[strings.Index(o, "["):], sound); err != nil {
			return err
		}
	}
	return nil
}

// fillCaptures puts a digit in place of $1…$9, which hold what the
// conditions captured. Whoever dials chooses that text, so the captures may
// only take what a number is made of: digits alone for a file, room, lot or
// queue, where a file's folder may not come from them at all.
func fillCaptures(app, data string, details []models.DialplanDetail) (string, error) {
	at := captureRef.FindStringIndex(data)
	if at == nil {
		return data, nil
	}
	allowed := plainNumber
	switch app = strings.ToLower(strings.TrimSpace(app)); app {
	case "playback", "endless_playback", "record_session":
		if strings.Contains(data[at[0]:], "/") {
			return "", fmt.Errorf("%s: $1 can only be in the file's name", app)
		}
		allowed = dialDigits
	case "conference", "valet_park", "callcenter":
		allowed = dialDigits
	case "set", "export":
		if name, _, _ := strings.Cut(strings.ToLower(data), "="); holdsSound(name) {
			return "", fmt.Errorf("%s: $1 can't name a sound", app)
		}
	}
	for _, d := range details {
		if d.ConditionExpression == "" {
			continue
		}
		re, err := syntax.Parse(d.ConditionExpression, syntax.Perl)
		if err != nil || strings.Contains(d.ConditionExpression, "${") || !capturesOnly(re, allowed, false) {
			return "", fmt.Errorf(`condition %q: to use $1 in an action, capture digits only, like ^9(\d+)$`, d.ConditionExpression)
		}
	}
	return captureRef.ReplaceAllString(data, "1"), nil
}

// capturesOnly reports whether every capture group in re takes only
// characters that allowed matches.
func capturesOnly(re *syntax.Regexp, allowed *regexp.Regexp, inside bool) bool {
	inside = inside || re.Op == syntax.OpCapture
	if inside {
		switch re.Op {
		case syntax.OpAnyChar, syntax.OpAnyCharNotNL:
			return false
		case syntax.OpLiteral:
			if !allowed.MatchString(string(re.Rune)) {
				return false
			}
		case syntax.OpCharClass:
			for i := 0; i+1 < len(re.Rune); i += 2 {
				lo, hi := re.Rune[i], re.Rune[i+1]
				if hi > 'z' {
					return false
				}
				for r := lo; r <= hi; r++ {
					if !allowed.MatchString(string(r)) {
						return false
					}
				}
			}
		}
	}
	for _, sub := range re.Sub {
		if !capturesOnly(sub, allowed, inside) {
			return false
		}
	}
	return true
}

// WarnTenantDialplans logs the saved dialplans and number actions that a
// tenant admin couldn't save now. They keep working, as a system admin may
// have made them, but one made by a tenant may call out past its limits.
func (h *Handler) WarnTenantDialplans() {
	var plans []models.Dialplan
	h.DB.Where("tenant_id IS NOT NULL AND enabled = ?", true).Preload("Details", "enabled = ?", true).Find(&plans)
	for _, dp := range plans {
		domain := h.tenantDomain(*dp.TenantID)
		for _, d := range dp.Details {
			data, err := fillCaptures(d.ActionApplication, d.ActionData, dp.Details)
			if err == nil {
				err = checkDialplanAction(d.ActionApplication, data, domain, *dp.TenantID)
			}
			if err != nil {
				log.WithFields(log.Fields{"tenant_id": *dp.TenantID, "dialplan_id": dp.ID, "name": dp.DialplanName}).
					Warnf("Tenant dialplan does what tenant admins may not; check who made it: %v", err)
				break
			}
		}
	}
	var numbers []models.Destination
	h.DB.Where("destination_action <> '' AND enabled = ?", true).Find(&numbers)
	for _, n := range numbers {
		app, data, _ := strings.Cut(strings.TrimSpace(n.DestinationAction), " ")
		if err := checkDialplanAction(app, data, h.tenantDomain(n.TenantID), n.TenantID); err != nil {
			log.WithFields(log.Fields{"tenant_id": n.TenantID, "number_id": n.ID}).
				Warnf("Number action does what tenant admins may not; check who made it: %v", err)
		}
	}
	warnSound := func(kind string, tenantID, id uint, field, ref string) {
		if ref == "" {
			return
		}
		if err := models.CheckTenantSound(tenantID, h.tenantDomain(tenantID), ref); err != nil {
			log.WithFields(log.Fields{"tenant_id": tenantID, "id": id}).
				Warnf("%s's %s is a sound tenant admins may not use; check who set it: %v", kind, field, err)
		}
	}
	var queues []models.Queue
	h.DB.Where("moh_sound <> '' OR announce_sound <> ''").Find(&queues)
	for _, q := range queues {
		warnSound("Queue", q.TenantID, q.ID, "hold music", q.MohSound)
		warnSound("Queue", q.TenantID, q.ID, "announcement", q.AnnounceSound)
	}
	var groups []models.RingGroup
	h.DB.Where("ringback_tone <> ''").Find(&groups)
	for _, g := range groups {
		warnSound("Ring group", g.TenantID, g.ID, "ringback tone", g.RingbackTone)
	}
	var rooms []models.Conference
	h.DB.Where("music_on_hold <> ''").Find(&rooms)
	for _, r := range rooms {
		warnSound("Conference", r.TenantID, r.ID, "hold music", r.MusicOnHold)
	}
}

// checkChangedSound checks a sound someone chose. One that was already saved
// is left alone, so the rest of the record can still be edited.
func (h *Handler) checkChangedSound(tenantID uint, label, was, now string) error {
	if now != "" && now != was {
		if err := models.CheckTenantSound(tenantID, h.tenantDomain(tenantID), now); err != nil {
			return inputError(label + ": " + err.Error())
		}
	}
	return nil
}
