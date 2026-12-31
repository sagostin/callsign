// Package security implements the IP sentry: it counts SIP authentication
// failures and scanner calls per source IP (from FreeSWITCH events) and bans
// repeat offenders in the host firewall, for escalating durations. Bans are
// stored as models.BannedIP rows and re-applied on startup.
//
// Ported from gofaxserver's IP sentry (ipsentry.go), adapted to CallSign's
// models, trust sources and FreeSWITCH events.
package security

import (
	"errors"
	"fmt"
	"net"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"callsign/config"
	"callsign/models"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// Ban sources the sentry owns. Rows with any other source (fail2ban jails)
// are enforced by fail2ban on the host and only displayed.
const (
	SourceSentry = "sentry"
	SourceManual = "manual"
)

// Config tunes the sentry.
type Config struct {
	Enabled         bool
	Backend         string
	Threshold       int
	Window          time.Duration
	Durations       []time.Duration // for the 1st, 2nd... ban of an address
	Permanent       bool            // after those; otherwise the last one again
	Whitelist       []string
	JanitorInterval time.Duration
	CountUnrouted   bool
	FreeSwitch      string // its host; a firewall here is no use for one elsewhere
}

// offences are forgotten after this long: addresses change hands.
const remember = 30 * 24 * time.Hour

// settle is how long after the start nothing is counted: phones sign in again
// after an outage, maybe before everything is ready for them.
const settle = 2 * time.Minute

// ConfigFrom reads the sentry settings from the app config, with defaults
// for missing or invalid values.
func ConfigFrom(c *config.Config) Config {
	out := Config{
		Enabled:         c.SentryEnabled,
		Backend:         c.SentryBackend,
		Threshold:       c.SentryFailThreshold,
		Window:          parseDuration(c.SentryFailWindow, time.Minute),
		JanitorInterval: parseDuration(c.SentryJanitorInterval, time.Minute),
		CountUnrouted:   c.SentryCountUnrouted,
		FreeSwitch:      c.FreeSwitchHost,
	}
	if out.Threshold <= 0 {
		out.Threshold = 5
	}
	for _, d := range strings.Split(c.SentryBanDurations, ",") {
		if strings.TrimSpace(d) == "permanent" {
			out.Permanent = true
			break
		}
		if v := parseDuration(d, 0); v > 0 {
			out.Durations = append(out.Durations, v)
		}
	}
	if len(out.Durations) == 0 && !out.Permanent {
		out.Durations = []time.Duration{10 * time.Minute, time.Hour, 24 * time.Hour}
	}
	for _, w := range strings.Split(c.SentryWhitelist, ",") {
		if w = strings.TrimSpace(w); w != "" {
			out.Whitelist = append(out.Whitelist, w)
		}
	}
	return out
}

func parseDuration(s string, def time.Duration) time.Duration {
	if d, err := time.ParseDuration(strings.TrimSpace(s)); err == nil && d > 0 {
		return d
	}
	return def
}

// failureInfo is the context of an IP's most recent failure, saved on the ban.
type failureInfo struct {
	times     []time.Time
	reason    string
	domain    string
	user      string
	userAgent string
}

// Sentry tracks failures and manages bans.
type Sentry struct {
	db      *gorm.DB
	cfg     Config
	backend Backend
	trust   *Trust

	// tenantTrunk reports whether an address is let in only for a tenant's
	// own trunk. Its carrier calling a number that isn't here is no attack;
	// wrong passwords from it still count.
	tenantTrunk atomic.Pointer[func(ip string) bool]

	// registered lists the addresses phones are signed in from now, once.
	registered atomic.Pointer[func() ([]string, bool)]
	// from is when counting starts, in Unix time; 0 until phones are known.
	from    atomic.Int64
	started time.Time

	fw      sync.Mutex // one at a time in the firewall
	ports   []int      // blocked there
	away    bool       // FreeSWITCH is on another machine
	problem string     // why it can't be used; "" when it can

	mu       sync.Mutex
	failures map[string]*failureInfo
	banned   map[string]*models.BannedIP // active sentry/manual bans

	failuresSeen    atomic.Int64
	trustedSkipped  atomic.Int64
	bansCreated     atomic.Int64
	bansExpired     atomic.Int64
	reconcileUnbans atomic.Int64
	manualBans      atomic.Int64
	manualUnbans    atomic.Int64
	enforceErrors   atomic.Int64

	stopCh   chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup
}

// ErrNotBanned is returned by Unban for an IP with no active sentry ban.
var ErrNotBanned = errors.New("not banned")

// New builds the sentry, bootstraps the firewall and re-applies stored bans.
// It returns nil, nil when the sentry is disabled.
func New(db *gorm.DB, cfg Config) (*Sentry, error) {
	if !cfg.Enabled {
		return nil, nil
	}
	trust := NewTrust(db, cfg.Whitelist)
	backend, err := NewBackend(cfg.Backend)
	if err != nil {
		return nil, err
	}
	away := (cfg.Backend == "auto" || cfg.Backend == "") && !trust.here(cfg.FreeSwitch)
	if away {
		backend = &logOnlyBackend{}
	}
	s := newWithBackend(db, cfg, backend, trust)
	s.from.Store(0) // until SetRegistered's list is there
	if s.away = away; away {
		s.problem = "FreeSWITCH runs on another machine (" + cfg.FreeSwitch + "), and this one's firewall doesn't protect it"
	}
	return s, nil
}

func newWithBackend(db *gorm.DB, cfg Config, backend Backend, trust *Trust) *Sentry {
	s := &Sentry{
		db:       db,
		cfg:      cfg,
		backend:  backend,
		trust:    trust,
		failures: map[string]*failureInfo{},
		banned:   map[string]*models.BannedIP{},
		stopCh:   make(chan struct{}),
		started:  time.Now(),
	}

	s.from.Store(1)
	s.enforce(nil, true) // detection and records work without; the janitor retries
	trust.Refresh()

	// Re-apply stored bans after a restart.
	if db != nil {
		var rows []models.BannedIP
		if err := db.Where("status = ? AND source IN ?", "banned", []string{SourceSentry, SourceManual}).
			Find(&rows).Error; err != nil {
			log.Errorf("Sentry: loading active bans: %v", err)
		}
		now := time.Now()
		for i := range rows {
			row := rows[i]
			if row.ExpiresAt != nil && row.ExpiresAt.Before(now) {
				s.markUnbanned(row.IP, "expired")
				continue
			}
			s.banned[row.IP] = &row
		}
		if len(s.banned) > 0 {
			s.enforce(s.activeBans(), false)
			log.Infof("Sentry: re-applied %d stored ban(s)", len(s.banned))
		}
	}
	return s
}

// Reload takes over bans that another server made or lifted.
func (s *Sentry) Reload() {
	if s == nil || s.db == nil {
		return
	}
	s.mu.Lock()
	had := make([]string, 0, len(s.banned))
	for ip, b := range s.banned {
		if time.Since(b.BannedAt) > 30*time.Second { // a newer one may not be saved yet
			had = append(had, ip)
		}
	}
	s.mu.Unlock()
	var rows []models.BannedIP
	if err := s.db.Where("status = ? AND source IN ?", "banned", []string{SourceSentry, SourceManual}).Find(&rows).Error; err != nil {
		log.Errorf("Sentry: loading active bans: %v", err)
		return
	}
	now, banned := time.Now(), map[string]bool{}
	s.mu.Lock()
	for i := range rows {
		banned[rows[i].IP] = true
		if _, ok := s.banned[rows[i].IP]; !ok && (rows[i].ExpiresAt == nil || rows[i].ExpiresAt.After(now)) {
			s.banned[rows[i].IP] = &rows[i]
		}
	}
	active := s.activeBans()
	s.mu.Unlock()
	s.enforce(active, false)
	for _, ip := range had {
		if !banned[ip] {
			s.unban(ip, "lifted on another server")
		}
	}
	s.liftTrusted() // a phone here may have tried the wrong server first
}

// enforce brings the firewall in line with active, or only its rules.
func (s *Sentry) enforce(active []ActiveBan, rulesOnly bool) {
	ports := s.sipPorts()
	s.fw.Lock()
	defer s.fw.Unlock()
	if s.away || s.backend.Name() == "log-only" && s.problem == "" && s.ports != nil {
		return // it only records
	}
	var err error
	if s.ports == nil || s.problem != "" || !slices.Equal(ports, s.ports) {
		err = s.backend.Bootstrap(ports)
	}
	if err == nil && !rulesOnly {
		err = s.backend.Sync(active)
	}
	s.ports = ports
	if err == nil {
		if s.problem != "" {
			log.Infof("Sentry: the firewall can be used now (%s)", s.backend.Name())
		}
		s.problem = ""
		return
	}
	s.enforceErrors.Add(1)
	if problem := plain(err); s.problem != problem {
		s.problem = problem
		log.Errorf("Sentry: bans are recorded but NOT enforced, the firewall can't be used: %v", err)
	}
}

// plain is what to do about a firewall that can't be used; the log has the rest.
func plain(err error) string {
	switch text := strings.ToLower(err.Error()); {
	case strings.Contains(text, "not permitted"), strings.Contains(text, "permission denied"):
		return "the API may not change the firewall. Its container needs NET_ADMIN (cap_add), as in the docker-compose.yml that comes with this version"
	case strings.Contains(text, "executable file not found"):
		return "neither nftables nor ipset is installed where the API runs"
	}
	return "the firewall refuses the rules; System Logs has the details"
}

// sipPorts are those SIP profiles listen on, and the usual ones.
func (s *Sentry) sipPorts() []int {
	ports := []int{5060, 5061, 5080, 5081}
	if s.db != nil {
		var values []string
		if err := s.db.Model(&models.SIPProfileSetting{}).
			Where("setting_name IN ? AND enabled = ?", []string{"sip-port", "tls-sip-port", "ws-binding", "wss-binding"}, true).
			Pluck("setting_value", &values).Error; err != nil && s.ports != nil {
			return s.ports
		}
		for _, v := range values {
			if p, err := strconv.Atoi(strings.TrimSpace(v[strings.LastIndex(v, ":")+1:])); err == nil && p > 0 && p < 65536 {
				ports = append(ports, p)
			}
		}
	}
	slices.Sort(ports)
	return slices.Compact(ports)
}

// SetRegistered sets what lists the addresses phones are signed in from (and
// whether FreeSWITCH answered). Nothing is counted until it did, and then
// phones get a moment to sign in.
func (s *Sentry) SetRegistered(list func() ([]string, bool)) {
	s.from.Store(0)
	s.registered.Store(&list)
}

// noteRegistered asks for them, until there is an answer.
func (s *Sentry) noteRegistered() {
	list := s.registered.Load()
	if list == nil || s.from.Load() != 0 {
		return
	}
	ips, ok := (*list)()
	if ok || time.Since(s.started) > 10*time.Minute { // events come all the same
		for _, ip := range ips {
			s.trust.NoteRegistered(ip)
		}
		s.from.Store(time.Now().Add(settle).Unix())
		log.Infof("Sentry: %d address(es) with phones signed in are trusted; counting starts in %s", len(ips), settle)
	}
}

// excused reports a domain whose phones are refused for no fault of theirs:
// its tenant is switched off, or on another server.
func (s *Sentry) excused(domain string) bool {
	if s.db == nil || domain == "" {
		return false
	}
	var off int64
	s.db.Model(&models.Tenant{}).Where("domain = ? AND enabled = ?", domain, false).Count(&off)
	return off > 0 || models.DomainElsewhere(s.db, domain)
}

// Start launches the janitor (expiry, firewall self-heal, trust refresh).
func (s *Sentry) Start() {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		t := time.NewTicker(s.cfg.JanitorInterval)
		defer t.Stop()
		first := time.NewTimer(5 * time.Second)
		defer first.Stop()
		for {
			select {
			case <-s.stopCh:
				return
			case <-first.C:
				if s.noteRegistered(); s.from.Load() == 0 {
					first.Reset(5 * time.Second)
				}
			case <-t.C:
				s.janitorTick()
			}
		}
	}()
	log.Infof("Sentry started (backend=%s, threshold=%d per %s, durations=%v)",
		s.backend.Name(), s.cfg.Threshold, s.cfg.Window, s.cfg.Durations)
}

// Stop halts the janitor. Bans stay in the firewall.
func (s *Sentry) Stop() {
	s.stopOnce.Do(func() { close(s.stopCh) })
	s.wg.Wait()
}

// Backend returns the firewall backend name.
func (s *Sentry) Backend() string { return s.Metrics().Backend }

// Trust returns the trust list (for registration events).
func (s *Sentry) Trust() *Trust { return s.trust }

// SetTenantTrunk sets what tells tenants' own trunks by address.
func (s *Sentry) SetTenantTrunk(known func(ip string) bool) { s.tenantTrunk.Store(&known) }

// IsBanned reports whether ip has an active sentry or manual ban.
func (s *Sentry) IsBanned(ip string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.banned[ip]
	return ok && (b.ExpiresAt == nil || b.ExpiresAt.After(time.Now()))
}

// Failure describes one failed attempt.
type Failure struct {
	IP        string
	Reason    string // e.g. "SIP REGISTER auth failure"
	Domain    string
	User      string
	UserAgent string
}

// RecordFailure counts a failure and bans the IP once it reaches the
// threshold within the window. Trusted IPs are never counted.
func (s *Sentry) RecordFailure(f Failure) {
	parsed := net.ParseIP(strings.TrimSpace(f.IP))
	if parsed == nil {
		return
	}
	ip := parsed.String()
	s.failuresSeen.Add(1)

	if from := s.from.Load(); from == 0 || time.Now().Unix() < from {
		return
	}
	ok, why := s.trust.Check(ip)
	if !ok && near(ip) {
		ok, why = true, "private network"
	}
	if ok {
		s.trustedSkipped.Add(1)
		log.WithFields(log.Fields{"ip": ip, "trusted": why, "reason": f.Reason, "user": f.User}).
			Debug("Sentry: failure from trusted IP not counted")
		return
	}
	if s.IsBanned(ip) {
		return
	}

	now := time.Now()
	s.mu.Lock()
	fi := s.failures[ip]
	if fi == nil {
		fi = &failureInfo{}
		s.failures[ip] = fi
	}
	kept := fi.times[:0]
	for _, t := range fi.times {
		if now.Sub(t) < s.cfg.Window {
			kept = append(kept, t)
		}
	}
	fi.times = append(kept, now)
	fi.reason, fi.domain, fi.user, fi.userAgent = f.Reason, f.Domain, f.User, f.UserAgent
	count := len(fi.times)
	s.mu.Unlock()

	if count >= s.cfg.Threshold {
		if s.excused(f.Domain) {
			s.trustedSkipped.Add(1)
			return
		}
		s.ban(ip, SourceSentry, fmt.Sprintf("%d× %s", count, f.Reason), count, nil, false)
	}
}

// trusted reports whether a ban from source can't stand on ip, and why. An
// admin may ban an address that phones sign in from: a password may be known
// to someone else.
func (s *Sentry) trusted(ip, source string) (bool, string) {
	ok, why := s.trust.Check(ip)
	if ok && why == "registered" && source == SourceManual {
		return false, ""
	}
	return ok, why
}

// BanManual bans ip from the admin API. A nil duration bans permanently.
func (s *Sentry) BanManual(ipStr, reason string, duration *time.Duration) error {
	parsed := net.ParseIP(strings.TrimSpace(ipStr))
	if parsed == nil {
		return fmt.Errorf("invalid IP address %q", ipStr)
	}
	ip := parsed.String()
	if ok, why := s.trusted(ip, SourceManual); ok {
		return fmt.Errorf("%s is trusted (%s) and cannot be banned", ip, why)
	}
	if s.IsBanned(ip) {
		return fmt.Errorf("%s is already banned", ip)
	}
	if reason == "" {
		reason = "manual ban"
	}
	s.manualBans.Add(1)
	s.ban(ip, SourceManual, reason, 0, duration, duration == nil)
	return nil
}

// ban records and enforces a ban. For automatic bans the duration comes from
// the escalation ladder; manual bans pass an explicit duration or permanent.
func (s *Sentry) ban(ip, source, reason string, failCount int, duration *time.Duration, permanent bool) {
	if ok, why := s.trusted(ip, source); ok {
		s.trustedSkipped.Add(1)
		log.Warnf("Sentry: refusing to ban %s: trusted (%s)", ip, why)
		return
	}

	offense := 1
	if s.db != nil {
		var prior int64
		s.db.Model(&models.BannedIP{}).
			Where("ip = ? AND source = ? AND banned_at > ?", ip, SourceSentry, time.Now().Add(-remember)).
			Count(&prior)
		offense = int(prior) + 1
	}

	now := time.Now()
	var expires *time.Time
	switch {
	case duration != nil:
		t := now.Add(*duration)
		expires = &t
	case permanent:
	case offense <= len(s.cfg.Durations) || !s.cfg.Permanent:
		t := now.Add(s.cfg.Durations[min(offense, len(s.cfg.Durations))-1])
		expires = &t
	}

	rec := models.BannedIP{
		IP:           ip,
		Source:       source,
		Reason:       reason,
		Failures:     failCount,
		BannedAt:     now,
		ExpiresAt:    expires,
		Status:       "banned",
		OffenseCount: offense,
		TargetType:   "sip",
	}
	s.mu.Lock()
	if fi := s.failures[ip]; fi != nil {
		rec.Domain, rec.Extension, rec.UserAgent = fi.domain, fi.user, fi.userAgent
	}
	if _, already := s.banned[ip]; already {
		s.mu.Unlock()
		return
	}
	s.banned[ip] = &rec
	delete(s.failures, ip)
	s.mu.Unlock()

	s.fw.Lock()
	err := s.backend.Ban(ip, expires)
	s.fw.Unlock()
	if err != nil {
		s.enforceErrors.Add(1)
		log.Errorf("Sentry: firewall ban of %s failed (recorded; janitor will retry): %v", ip, err)
	}
	if s.db != nil {
		if err := s.db.Create(&rec).Error; err != nil {
			log.Errorf("Sentry: saving ban for %s: %v", ip, err)
		}
	}
	s.bansCreated.Add(1)

	dur := "permanent"
	if expires != nil {
		dur = time.Until(*expires).Round(time.Second).String()
	}
	log.WithFields(log.Fields{
		"ip": ip, "source": source, "offense": offense, "duration": dur,
		"domain": rec.Domain, "user": rec.Extension, "user_agent": rec.UserAgent,
	}).Warnf("Sentry: banned %s for %s: %s", ip, dur, reason)
}

// Unban lifts an active sentry or manual ban.
func (s *Sentry) Unban(ipStr, reason string) error {
	parsed := net.ParseIP(strings.TrimSpace(ipStr))
	if parsed == nil {
		return fmt.Errorf("invalid IP address %q", ipStr)
	}
	ip := parsed.String()
	s.mu.Lock()
	_, ok := s.banned[ip]
	s.mu.Unlock()
	if !ok {
		return ErrNotBanned
	}
	s.manualUnbans.Add(1)
	s.unban(ip, reason)
	return nil
}

func (s *Sentry) unban(ip, reason string) {
	s.fw.Lock()
	err := s.backend.Unban(ip)
	s.fw.Unlock()
	if err != nil {
		s.enforceErrors.Add(1)
		log.Errorf("Sentry: firewall unban of %s failed: %v", ip, err)
	}
	s.mu.Lock()
	delete(s.banned, ip)
	delete(s.failures, ip)
	s.mu.Unlock()
	s.markUnbanned(ip, reason)
	log.Infof("Sentry: unbanned %s (%s)", ip, reason)
}

func (s *Sentry) markUnbanned(ip, reason string) {
	if s.db == nil {
		return
	}
	now := time.Now()
	s.db.Model(&models.BannedIP{}).
		Where("ip = ? AND status = ? AND source IN ?", ip, "banned", []string{SourceSentry, SourceManual}).
		Updates(map[string]interface{}{"status": "unbanned", "unbanned_at": now, "unban_reason": reason})
}

func (s *Sentry) activeBans() []ActiveBan {
	out := make([]ActiveBan, 0, len(s.banned))
	for _, b := range s.banned {
		out = append(out, ActiveBan{IP: b.IP, ExpiresAt: b.ExpiresAt})
	}
	return out
}

// janitorTick expires bans, refreshes the trust list, lifts bans on IPs that
// became trusted, re-asserts active bans in the firewall and forgets stale
// failure counters.
func (s *Sentry) janitorTick() {
	if models.ThisServer() != "" {
		s.Reload() // the other servers' bans
	}
	now := time.Now()
	s.trust.Refresh()

	s.mu.Lock()
	var expired []string
	for ip, b := range s.banned {
		if b.ExpiresAt != nil && b.ExpiresAt.Before(now) {
			expired = append(expired, ip)
		}
	}
	for ip, fi := range s.failures {
		if len(fi.times) == 0 || now.Sub(fi.times[len(fi.times)-1]) >= s.cfg.Window {
			delete(s.failures, ip)
		}
	}
	s.mu.Unlock()

	for _, ip := range expired {
		s.bansExpired.Add(1)
		s.unban(ip, "expired")
	}
	s.liftTrusted()

	s.mu.Lock()
	active := s.activeBans()
	s.mu.Unlock()
	s.enforce(active, false)
}

// liftTrusted lifts the bans on addresses that are trusted now.
func (s *Sentry) liftTrusted() {
	for _, ip := range s.ActiveIPs() {
		s.mu.Lock()
		b, banned := s.banned[ip]
		s.mu.Unlock()
		if !banned {
			continue
		}
		if ok, why := s.trusted(ip, b.Source); ok {
			s.reconcileUnbans.Add(1)
			s.unban(ip, "now trusted ("+why+")")
		}
	}
}

// Metrics is a snapshot for the admin API.
type Metrics struct {
	Enabled         bool     `json:"enabled"`
	Backend         string   `json:"backend"`
	Enforcing       bool     `json:"enforcing"`
	Problem         string   `json:"problem"`   // why it isn't, when it should be
	Ports           []int    `json:"ports"`     // closed to banned addresses
	Permanent       bool     `json:"permanent"` // after the last of ban_durations
	FailThreshold   int      `json:"fail_threshold"`
	FailWindow      string   `json:"fail_window"`
	BanDurations    []string `json:"ban_durations"`
	ActiveBans      int      `json:"active_bans"`
	TrackedIPs      int      `json:"tracked_ips"`
	FailuresSeen    int64    `json:"failures_seen"`
	TrustedSkipped  int64    `json:"trusted_skipped"`
	BansCreated     int64    `json:"bans_created"`
	BansExpired     int64    `json:"bans_expired"`
	ReconcileUnbans int64    `json:"reconcile_unbans"`
	ManualBans      int64    `json:"manual_bans"`
	ManualUnbans    int64    `json:"manual_unbans"`
	EnforceErrors   int64    `json:"enforce_errors"`
}

// Metrics returns current counters.
func (s *Sentry) Metrics() Metrics {
	s.mu.Lock()
	active, tracked := len(s.banned), len(s.failures)
	s.mu.Unlock()
	durs := make([]string, len(s.cfg.Durations))
	for i, d := range s.cfg.Durations {
		durs[i] = d.String()
	}
	s.fw.Lock()
	backend, problem, ports := s.backend.Name(), s.problem, s.ports
	s.fw.Unlock()
	return Metrics{
		Enabled:         true,
		Backend:         backend,
		Enforcing:       backend != "log-only" && problem == "",
		Problem:         problem,
		Ports:           ports,
		Permanent:       s.cfg.Permanent,
		FailThreshold:   s.cfg.Threshold,
		FailWindow:      s.cfg.Window.String(),
		BanDurations:    durs,
		ActiveBans:      active,
		TrackedIPs:      tracked,
		FailuresSeen:    s.failuresSeen.Load(),
		TrustedSkipped:  s.trustedSkipped.Load(),
		BansCreated:     s.bansCreated.Load(),
		BansExpired:     s.bansExpired.Load(),
		ReconcileUnbans: s.reconcileUnbans.Load(),
		ManualBans:      s.manualBans.Load(),
		ManualUnbans:    s.manualUnbans.Load(),
		EnforceErrors:   s.enforceErrors.Load(),
	}
}

// ActiveIPs returns the currently banned IPs, sorted (for tests and status).
func (s *Sentry) ActiveIPs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.banned))
	for ip := range s.banned {
		out = append(out, ip)
	}
	sort.Strings(out)
	return out
}
