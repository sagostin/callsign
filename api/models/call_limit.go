package models

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Call limits guard against toll fraud: how many calls to outside numbers,
// or minutes of them, an extension or a whole tenant may make in an hour or
// a day. Every way out asks the same question, because PickRule does. Past a
// limit admins are told, and with LimitStop further calls are refused.
// Emergency and toll-free calls are neither counted nor refused.
//
// Calls are counted as they start (OutsideCall), from the switch's events:
// call records come too late to stop a burst. All servers share the count.

const (
	LimitExtension = "extension" // each extension by itself
	LimitTenant    = "tenant"    // all of the tenant's calls together

	LimitHour = "hour" // the last 60 minutes
	LimitDay  = "day"  // the last 24 hours

	LimitWarn = "warn"
	LimitStop = "stop"

	// OutsideCallDays is how long the calls counted are kept.
	OutsideCallDays = 2
)

var (
	// ErrCallLimit is an ErrNumberBarred: a call limit is reached.
	ErrCallLimit = fmt.Errorf("a call limit is reached: %w", ErrNumberBarred)
	// ErrCountryOff is an ErrNumberBarred: the tenant doesn't call there.
	ErrCountryOff = fmt.Errorf("the tenant doesn't allow calls to this country: %w", ErrNumberBarred)
)

// LimitRule is what one call limit says.
type LimitRule struct {
	Who string `json:"who" gorm:"size:10;not null"`
	// Kind is the calls it counts: "" every outside call, TollInternational
	// (Abroad), or a route's class such as premium.
	Kind    string `json:"kind" gorm:"size:40;not null"`
	Period  string `json:"period" gorm:"size:10;not null"`
	Calls   int    `json:"calls" gorm:"not null"`   // 0 is no limit on calls
	Minutes int    `json:"minutes" gorm:"not null"` // 0 is no limit on minutes
	Action  string `json:"action" gorm:"size:10;not null"`
	Enabled bool   `json:"enabled" gorm:"not null"`
}

// CallLimit is a tenant's own.
type CallLimit struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	TenantID  uint      `json:"-" gorm:"index;not null"`
	LimitRule
}

// ProviderCallLimit is one the provider puts on every tenant, those with a
// plan, or one tenant. For the same who, kind and period the closest one
// counts, so a tenant can be given more room than the rest.
type ProviderCallLimit struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	// Named so that a tenant's export and removal leave it alone.
	OnlyTenant *uint `json:"only_tenant" gorm:"index"`
	OnlyPlan   *uint `json:"only_plan"`
	LimitRule
}

// OutsideCall is a call placed through a carrier, for counting.
type OutsideCall struct {
	ID        uint   `gorm:"primaryKey"`
	TenantID  uint   `gorm:"not null;index:idx_outside_calls_tenant,priority:1"`
	CallID    string `gorm:"size:64;not null;uniqueIndex:idx_outside_calls_call"`
	Number    string `gorm:"size:64;not null;uniqueIndex:idx_outside_calls_call"`
	LegID     string `gorm:"size:64;not null;index"`
	Server    string `gorm:"size:255;not null"` // whose switch has it
	Extension string `gorm:"size:64;not null"`  // who answers for it, "" for nobody
	Class     string `gorm:"size:40;not null"`
	Abroad    bool   `gorm:"not null"`

	StartedAt  time.Time `gorm:"not null;index:idx_outside_calls_tenant,priority:2"`
	AnsweredAt *time.Time
	EndedAt    *time.Time
	Seconds    int `gorm:"not null"` // answered, once it has ended
}

// CallLimitHit is a limit that was reached.
type CallLimitHit struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	TenantID  uint      `json:"tenant_id" gorm:"not null;index"`
	Provider  bool      `json:"provider" gorm:"not null"`
	LimitID   uint      `json:"-" gorm:"not null"`
	Extension string    `json:"extension" gorm:"size:64;not null"` // "" for the tenant as a whole
	At        time.Time `json:"at" gorm:"not null;index"`
	// The limit as it was, and what was counted.
	Kind       string `json:"kind" gorm:"size:40;not null"`
	Period     string `json:"period" gorm:"size:10;not null"`
	Action     string `json:"action" gorm:"size:10;not null"`
	MaxCalls   int    `json:"max_calls" gorm:"not null"`
	MaxMinutes int    `json:"max_minutes" gorm:"not null"`
	Calls      int    `json:"calls" gorm:"not null"`
	Minutes    int    `json:"minutes" gorm:"not null"`
	LastNumber string `json:"last_number" gorm:"size:64;not null"`

	// ClearedAt is when an admin started the count over.
	ClearedAt *time.Time `json:"cleared_at"`
	ToldAt    *time.Time `json:"told_at"`
}

// Validate checks a limit and puts it in the form it's stored in.
func (l *LimitRule) Validate() error {
	l.Kind = strings.ToLower(strings.TrimSpace(l.Kind))
	switch {
	case l.Who != LimitExtension && l.Who != LimitTenant:
		return errors.New("Choose whether it is for each extension or the whole company")
	case l.Period != LimitHour && l.Period != LimitDay:
		return errors.New("Choose an hour or a day")
	case l.Action != LimitWarn && l.Action != LimitStop:
		return errors.New("Choose what happens at the limit")
	case l.Kind != "" && (!cosKeyRE.MatchString(l.Kind) || l.Kind == TollEmergency || l.Kind == CallClassTollFree):
		return errors.New("Choose which calls it counts")
	case l.Calls < 0 || l.Calls > 1000000 || l.Minutes < 0 || l.Minutes > 1000000:
		return errors.New("Calls and minutes: 0 to 1,000,000")
	}
	return nil
}

// Window is how far back it counts.
func (l *LimitRule) Window() time.Duration {
	if l.Period == LimitHour {
		return time.Hour
	}
	return 24 * time.Hour
}

func (l *LimitRule) counts(class string, abroad bool) bool {
	return l.Kind == "" || l.Kind == class || l.Kind == TollInternational && abroad
}

// offshoreNANP are the area codes of other countries that share +1 with the
// United States and Canada. They look like long-distance calls and cost what
// calls abroad do.
var offshoreNANP = []string{"242", "246", "264", "268", "284", "345", "441", "473", "649", "658", "664", "721",
	"758", "767", "784", "809", "829", "849", "868", "869", "876"}

// Abroad reports whether calls to a number (E.164) are guarded as
// international: those out of the country, and in the United States and
// Canada also those to the other countries behind +1 and to 900 numbers.
func (c Country) Abroad(number string) bool {
	if c.IsInternational(number) {
		return true
	}
	d := strings.TrimPrefix(number, "+")
	if (c.Code != "US" && c.Code != "CA") || len(d) != 11 || d[0] != '1' {
		return false
	}
	return d[1:4] == "900" || slices.Contains(offshoreNANP, d[1:4])
}

// mayCall reports whether one of the places takes the number. +1 alone is the
// United States and Canada, not the other countries behind it.
func mayCall(places []string, number string) bool {
	number = "+" + strings.TrimPrefix(number, "+")
	return slices.ContainsFunc(places, func(p string) bool {
		if p == "+1" && CountryByCode("US").Abroad(number) {
			return false
		}
		return strings.HasPrefix(number, p)
	})
}

// guarded is a call as the limits see it; ok is false for one they don't
// count.
func (pick *OutboundPick) guarded() (number, class string, abroad, ok bool) {
	number = pick.Number
	if pick.Called != "" {
		number = pick.Called
	}
	class = CallClassOf(pick.Country, CallDirectionOutbound, pick.Route.TollAllow, number)
	return number, class, pick.Country.Abroad(number), !pick.Emergency && class != CallClassEmergency && class != CallClassTollFree
}

// OutsideVar marks a leg to a carrier, so that the switch's events say whose
// call it is: tenant;extension;number;class;abroad.
const OutsideVar = "callsign_outside"

var notInVar = regexp.MustCompile(`[^A-Za-z0-9_+*#.-]`)

// CarrierVars are the settings of a leg to a carrier: one of the tenant's
// lines (LineVars) and what the call counts as. extension answers for the
// call, "" when nobody does.
func (pick *OutboundPick) CarrierVars(lines string, tenantID uint, extension string) string {
	number, class, abroad, ok := pick.guarded()
	if !ok {
		return lines
	}
	return joinVars(lines, outsideMark(tenantID, extension, number, class, abroad))
}

func joinVars(vars ...string) string {
	return strings.Join(slices.DeleteFunc(vars, func(v string) bool { return v == "" }), ",")
}

func outsideMark(tenantID uint, extension, number, class string, abroad bool) string {
	clean := func(s string) string { return notInVar.ReplaceAllString(s, "") }
	return fmt.Sprintf("%s=%d;%s;%s;%s;%t", OutsideVar, tenantID, clean(extension), clean(number), clean(class), abroad)
}

// ReadOutsideMark reads OutsideVar.
func ReadOutsideMark(s string) (c OutsideCall, ok bool) {
	p := strings.Split(s, ";")
	if len(p) != 5 {
		return c, false
	}
	id, err := strconv.ParseUint(p[0], 10, 32)
	if err != nil || id == 0 {
		return c, false
	}
	return OutsideCall{TenantID: uint(id), Extension: p[1], Number: p[2], Class: p[3], Abroad: p[4] == "true"}, true
}

// limitOn is a limit that applies to a tenant.
type limitOn struct {
	LimitRule
	ID       uint
	Provider bool
}

// ProviderLimitsOn are the provider's limits for a tenant: the closest for
// each who, kind and period.
func ProviderLimitsOn(db *gorm.DB, tenantID uint) ([]ProviderCallLimit, error) {
	var t Tenant
	if err := db.Select("id", "profile_id").First(&t, tenantID).Error; err != nil {
		return nil, err
	}
	q := db.Where("enabled = ?", true)
	var plan uint
	if t.ProfileID != nil {
		plan = *t.ProfileID
	}
	var all []ProviderCallLimit
	if err := q.Where("(only_tenant IS NULL AND only_plan IS NULL) OR only_tenant = ? OR (only_tenant IS NULL AND only_plan = ?)", tenantID, plan).
		Order("id").Find(&all).Error; err != nil {
		return nil, err
	}
	closeness := func(l *ProviderCallLimit) int {
		switch {
		case l.OnlyTenant != nil:
			return 2
		case l.OnlyPlan != nil:
			return 1
		}
		return 0
	}
	type about struct{ who, kind, period string }
	at := map[about]int{}
	var out []ProviderCallLimit
	for _, l := range all {
		k := about{l.Who, l.Kind, l.Period}
		if i, ok := at[k]; !ok {
			at[k] = len(out)
			out = append(out, l)
		} else if closeness(&l) > closeness(&out[i]) {
			out[i] = l
		}
	}
	// One that limits nothing only takes the place of a wider one.
	return slices.DeleteFunc(out, func(l ProviderCallLimit) bool { return l.Calls == 0 && l.Minutes == 0 }), nil
}

func limitsOn(db *gorm.DB, tenantID uint) ([]limitOn, error) {
	provider, err := ProviderLimitsOn(db, tenantID)
	if err != nil {
		return nil, err
	}
	var own []CallLimit
	if err := db.Where("tenant_id = ? AND enabled = ? AND (calls > 0 OR minutes > 0)", tenantID, true).Order("id").Find(&own).Error; err != nil {
		return nil, err
	}
	var out []limitOn
	for _, l := range provider {
		out = append(out, limitOn{l.LimitRule, l.ID, true})
	}
	for _, l := range own {
		out = append(out, limitOn{l.LimitRule, l.ID, false})
	}
	return out, nil
}

// lastHit is the latest time the limit was reached by extension, nil if it
// never was.
func (l *limitOn) lastHit(db *gorm.DB, tenantID uint, extension string) (*CallLimitHit, error) {
	var h []CallLimitHit
	err := db.Where("tenant_id = ? AND provider = ? AND limit_id = ? AND extension = ?", tenantID, l.Provider, l.ID, extension).
		Order("at DESC, id DESC").Limit(1).Find(&h).Error
	if err != nil || len(h) == 0 {
		return nil, err
	}
	return &h[0], nil
}

// used is what counts towards the limit. A call counts in the window it
// started in.
func (l *limitOn) used(db *gorm.DB, tenantID uint, extension string, last *CallLimitHit, now time.Time) (calls, minutes int, err error) {
	since := now.Add(-l.Window())
	if last != nil && last.ClearedAt != nil && last.ClearedAt.After(since) {
		since = *last.ClearedAt
	}
	q := func() *gorm.DB {
		q := db.Model(&OutsideCall{}).Where("tenant_id = ? AND started_at > ?", tenantID, since)
		if l.Who == LimitExtension {
			q = q.Where("extension = ?", extension)
		}
		switch l.Kind {
		case "":
		case TollInternational:
			q = q.Where("(abroad = ? OR class = ?)", true, l.Kind)
		default:
			q = q.Where("class = ?", l.Kind)
		}
		return q
	}
	var sum struct{ N, Seconds int }
	if err := q().Select("COUNT(*) AS n, COALESCE(SUM(seconds), 0) AS seconds").Scan(&sum).Error; err != nil {
		return 0, 0, err
	}
	if l.Minutes > 0 {
		var running []time.Time
		if err := q().Where("ended_at IS NULL AND answered_at IS NOT NULL").Pluck("answered_at", &running).Error; err != nil {
			return 0, 0, err
		}
		for _, at := range running {
			sum.Seconds += max(0, int(now.Sub(at).Seconds()))
		}
	}
	return sum.N, sum.Seconds / 60, nil
}

func (l *limitOn) reached(calls, minutes int) bool {
	return l.Calls > 0 && calls >= l.Calls || l.Minutes > 0 && minutes >= l.Minutes
}

// limitStops is the limit that refuses another such call, if any. Calls go
// on when the database can't say.
func limitStops(db *gorm.DB, tenantID uint, extension, class string, abroad bool, now time.Time) *LimitRule {
	limits, err := limitsOn(db, tenantID)
	if err != nil {
		return nil
	}
	for i := range limits {
		l := &limits[i]
		who := ""
		if l.Who == LimitExtension {
			if who = extension; who == "" {
				continue
			}
		}
		if l.Action != LimitStop || !l.counts(class, abroad) {
			continue
		}
		last, err := l.lastHit(db, tenantID, who)
		if err != nil {
			return nil
		}
		if calls, minutes, err := l.used(db, tenantID, who, last, now); err == nil && l.reached(calls, minutes) {
			return &l.LimitRule
		}
	}
	return nil
}

// guard is PickRule's last question about a call that could go out.
func (pick *OutboundPick) guard(db *gorm.DB, tenantID uint, call RouteCall) error {
	number, class, abroad, ok := pick.guarded()
	if !ok {
		return nil
	}
	if abroad {
		var t Tenant
		if db.Select("id", "call_countries").First(&t, tenantID).Error == nil && len(t.CallCountries) > 0 &&
			!mayCall(t.CallCountries, number) {
			return ErrCountryOff
		}
	}
	now := call.At
	if now.IsZero() {
		now = time.Now()
	}
	if pick.Limit = limitStops(db, tenantID, call.Extension, class, abroad, now); pick.Limit != nil {
		return ErrCallLimit
	}
	return nil
}

// NoteLimits records the limits that a call, just placed or going on, has
// its tenant reach, each once for as long as it lasts.
func NoteLimits(db *gorm.DB, c *OutsideCall, now time.Time) (hits []CallLimitHit, err error) {
	limits, err := limitsOn(db, c.TenantID)
	if err != nil {
		return nil, err
	}
	for i := range limits {
		l := &limits[i]
		who := ""
		if l.Who == LimitExtension {
			if who = c.Extension; who == "" {
				continue
			}
		}
		if !l.counts(c.Class, c.Abroad) {
			continue
		}
		last, err := l.lastHit(db, c.TenantID, who)
		if err != nil {
			return hits, err
		}
		if last.covers(l, now) {
			continue
		}
		calls, minutes, err := l.used(db, c.TenantID, who, last, now)
		if err != nil {
			return hits, err
		}
		if !l.reached(calls, minutes) {
			continue
		}
		h := CallLimitHit{TenantID: c.TenantID, Provider: l.Provider, LimitID: l.ID, Extension: who, At: now, Kind: l.Kind, Period: l.Period,
			Action: l.Action, MaxCalls: l.Calls, MaxMinutes: l.Minutes, Calls: calls, Minutes: minutes, LastNumber: c.Number}
		isNew := false
		err = db.Transaction(func(tx *gorm.DB) error {
			if err := lockTenantRow(tx, c.TenantID); err != nil {
				return err
			}
			// Another call, or server, may have been first.
			if last, err := l.lastHit(tx, c.TenantID, who); err != nil || last.covers(l, now) {
				return err
			}
			isNew = true
			return tx.Create(&h).Error
		})
		if err != nil {
			return hits, err
		}
		if isNew {
			hits = append(hits, h)
		}
	}
	return hits, nil
}

// covers reports whether reaching the limit again is still the same time. It
// is news when the limit was changed since.
func (h *CallLimitHit) covers(l *limitOn, now time.Time) bool {
	return h != nil && h.ClearedAt == nil && h.At.After(now.Add(-l.Window())) &&
		h.Action == l.Action && h.MaxCalls == l.Calls && h.MaxMinutes == l.Minutes
}

// Text says who reached the limit, and with what.
func (h *CallLimitHit) Text(db *gorm.DB) string {
	who := "The company"
	if h.Extension != "" {
		if who = ExtensionDisplayName(db, h.TenantID, h.Extension); who == "" {
			who = h.Extension
		}
	}
	when := "a day"
	if h.Period == LimitHour {
		when = "an hour"
	}
	if h.MaxCalls > 0 && h.Calls >= h.MaxCalls {
		return fmt.Sprintf("%s made %d %s in %s", who, h.Calls, KindText(h.Kind, h.Calls), when)
	}
	return fmt.Sprintf("%s made %d minutes of %s in %s", who, h.Minutes, KindText(h.Kind, 2), when)
}

// Rule is the limit as it was.
func (h *CallLimitHit) Rule() LimitRule {
	return LimitRule{Kind: h.Kind, Period: h.Period, Calls: h.MaxCalls, Minutes: h.MaxMinutes, Action: h.Action}
}

func lockTenantRow(tx *gorm.DB, tenantID uint) error {
	if tx.Dialector.Name() == "postgres" {
		tx = tx.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	return tx.Select("id").First(&Tenant{}, tenantID).Error
}

// KindText names the calls a limit counts: "international calls".
func KindText(kind string, n int) string {
	what := "outside"
	if kind != "" {
		what = strings.ReplaceAll(kind, "_", " ")
	}
	if n == 1 {
		return what + " call"
	}
	return what + " calls"
}

// Text says what a limit allows: "20 international calls or 60 minutes of
// them in an hour".
func (l *LimitRule) Text() string {
	var s string
	switch {
	case l.Calls > 0 && l.Minutes > 0:
		s = fmt.Sprintf("%d %s, or %d minutes of them,", l.Calls, KindText(l.Kind, l.Calls), l.Minutes)
	case l.Calls > 0:
		s = fmt.Sprintf("%d %s", l.Calls, KindText(l.Kind, l.Calls))
	default:
		s = fmt.Sprintf("%d minutes of %s", l.Minutes, KindText(l.Kind, 2))
	}
	if l.Period == LimitHour {
		return s + " in an hour"
	}
	return s + " in a day"
}

var callCountryRE = regexp.MustCompile(`^\+[1-9]\d{0,6}$`)

// CleanCallCountries checks the places a tenant may call abroad: calling
// codes, with an area code where that's closer (+1876).
func CleanCallCountries(in []string) ([]string, error) {
	out := []string{}
	for _, s := range in {
		s = strings.NewReplacer(" ", "", "-", "", "(", "", ")", "").Replace(s)
		if s == "" {
			continue
		}
		if !strings.HasPrefix(s, "+") {
			s = "+" + s
		}
		if !callCountryRE.MatchString(s) {
			return nil, fmt.Errorf("%s isn't a country code, like +44 or +1876", s)
		}
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	if len(out) > 300 {
		return nil, errors.New("List up to 300 country codes")
	}
	return out, nil
}

// SeedCallLimits gives the provider limits to begin with. They only warn,
// so that nobody's calls stop by surprise.
func SeedCallLimits(db *gorm.DB) error {
	return RunOnce(db, "call_limits_v1", func(tx *gorm.DB) error {
		for _, l := range []LimitRule{
			{Who: LimitExtension, Kind: TollInternational, Period: LimitHour, Calls: 20, Minutes: 120},
			{Who: LimitTenant, Kind: TollInternational, Period: LimitDay, Calls: 200, Minutes: 1000},
		} {
			l.Action, l.Enabled = LimitWarn, true
			if err := tx.Create(&ProviderCallLimit{LimitRule: l}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}
