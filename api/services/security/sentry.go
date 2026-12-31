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
	"sort"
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
	Durations       []time.Duration // past the end of the ladder = permanent
	Whitelist       []string
	JanitorInterval time.Duration
	CountUnrouted   bool
}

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
	}
	if out.Threshold <= 0 {
		out.Threshold = 5
	}
	for _, d := range strings.Split(c.SentryBanDurations, ",") {
		if v := parseDuration(d, 0); v > 0 {
			out.Durations = append(out.Durations, v)
		}
	}
	if len(out.Durations) == 0 {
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
	backend, err := NewBackend(cfg.Backend)
	if err != nil {
		return nil, err
	}
	return newWithBackend(db, cfg, backend, NewTrust(db, cfg.Whitelist)), nil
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
	}

	if err := backend.Bootstrap(); err != nil {
		// Detection and records still work; the janitor keeps retrying.
		s.enforceErrors.Add(1)
		log.Errorf("Sentry: firewall setup failed (bans are recorded but not enforced until fixed): %v", err)
	}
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
			if errs := backend.Sync(s.activeBans()); errs > 0 {
				s.enforceErrors.Add(int64(errs))
			}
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
	for ip := range s.banned {
		had = append(had, ip)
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
	if errs := s.backend.Sync(active); errs > 0 {
		s.enforceErrors.Add(int64(errs))
	}
	for _, ip := range had {
		if !banned[ip] {
			s.unban(ip, "lifted on another server")
		}
	}
}

// Start launches the janitor (expiry, firewall self-heal, trust refresh).
func (s *Sentry) Start() {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		t := time.NewTicker(s.cfg.JanitorInterval)
		defer t.Stop()
		for {
			select {
			case <-s.stopCh:
				return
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
func (s *Sentry) Backend() string { return s.backend.Name() }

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

	if ok, why := s.trust.Check(ip); ok {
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
		s.ban(ip, SourceSentry, fmt.Sprintf("%d× %s within %s", count, f.Reason, s.cfg.Window), count, nil, false)
	}
}

// BanManual bans ip from the admin API. A nil duration bans permanently.
func (s *Sentry) BanManual(ipStr, reason string, duration *time.Duration) error {
	parsed := net.ParseIP(strings.TrimSpace(ipStr))
	if parsed == nil {
		return fmt.Errorf("invalid IP address %q", ipStr)
	}
	ip := parsed.String()
	if ok, why := s.trust.Check(ip); ok {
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
	if ok, why := s.trust.Check(ip); ok {
		s.trustedSkipped.Add(1)
		log.Warnf("Sentry: refusing to ban %s: trusted (%s)", ip, why)
		return
	}

	offense := 1
	if s.db != nil {
		var prior int64
		s.db.Model(&models.BannedIP{}).
			Where("ip = ? AND source IN ?", ip, []string{SourceSentry, SourceManual}).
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
	case offense <= len(s.cfg.Durations):
		t := now.Add(s.cfg.Durations[offense-1])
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

	if err := s.backend.Ban(ip, expires); err != nil {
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
	if err := s.backend.Unban(ip); err != nil {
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
	now := time.Now()
	s.trust.Refresh()

	s.mu.Lock()
	var expired, all []string
	for ip, b := range s.banned {
		all = append(all, ip)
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
	for _, ip := range all {
		if ok, why := s.trust.Check(ip); ok && s.IsBanned(ip) {
			s.reconcileUnbans.Add(1)
			s.unban(ip, "now trusted ("+why+")")
		}
	}

	s.mu.Lock()
	active := s.activeBans()
	s.mu.Unlock()
	if errs := s.backend.Sync(active); errs > 0 {
		s.enforceErrors.Add(int64(errs))
	}
}

// Metrics is a snapshot for the admin API.
type Metrics struct {
	Enabled         bool     `json:"enabled"`
	Backend         string   `json:"backend"`
	Enforcing       bool     `json:"enforcing"`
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
	return Metrics{
		Enabled:         true,
		Backend:         s.backend.Name(),
		Enforcing:       s.backend.Name() != "log-only",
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
