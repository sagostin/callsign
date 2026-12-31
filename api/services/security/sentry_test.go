package security

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"callsign/models"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// recordingBackend captures firewall operations.
type recordingBackend struct {
	mu     sync.Mutex
	banned map[string]*time.Time
	ops    []string
}

func newRecording() *recordingBackend { return &recordingBackend{banned: map[string]*time.Time{}} }

func (b *recordingBackend) Name() string          { return "test" }
func (b *recordingBackend) Bootstrap([]int) error { return nil }
func (b *recordingBackend) Ban(ip string, until *time.Time) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.banned[ip] = until
	b.ops = append(b.ops, "ban "+ip)
	return nil
}
func (b *recordingBackend) Unban(ip string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.banned, ip)
	b.ops = append(b.ops, "unban "+ip)
	return nil
}
func (b *recordingBackend) Sync(active []ActiveBan) error {
	for _, a := range active {
		b.Ban(a.IP, a.ExpiresAt)
	}
	return nil
}
func (b *recordingBackend) isBanned(ip string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, ok := b.banned[ip]
	return ok
}

var dbSeq atomic.Int64

func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	// A fresh name per call: a shared-cache memory DB lives as long as any
	// connection to it, so reusing t.Name() leaks rows into -count=N reruns.
	name := fmt.Sprintf("file:%s_%d?mode=memory&cache=shared", t.Name(), dbSeq.Add(1))
	db, err := gorm.Open(sqlite.Open(name), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if sqlDB, err := db.DB(); err == nil {
		t.Cleanup(func() { sqlDB.Close() })
	}
	if err := db.AutoMigrate(&models.BannedIP{}, &models.ACL{}, &models.ACLNode{}, &models.Gateway{}, &models.Tenant{}, &models.RoutingGrant{}, &models.ClientRegistration{}, &models.SIPProfileSetting{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func testConfig() Config {
	return Config{
		Enabled:         true,
		Threshold:       3,
		Window:          time.Minute,
		Durations:       []time.Duration{10 * time.Minute, time.Hour},
		JanitorInterval: time.Hour,
		CountUnrouted:   true,
	}
}

func newTestSentry(t *testing.T, db *gorm.DB, whitelist ...string) (*Sentry, *recordingBackend) {
	t.Helper()
	be := newRecording()
	trust := NewTrust(db, whitelist)
	trust.resolver = func(ctx context.Context, host string) ([]string, error) {
		if host == "sip.carrier.example" {
			return []string{"198.51.100.7"}, nil
		}
		return nil, nil
	}
	cfg := testConfig()
	cfg.Whitelist = whitelist
	return newWithBackend(db, cfg, be, trust), be
}

func fail(s *Sentry, ip string, n int) {
	for i := 0; i < n; i++ {
		s.RecordFailure(Failure{IP: ip, Reason: "SIP REGISTER auth failure", User: "1001", Domain: "pbx.example"})
	}
}

func TestBansAtThresholdAndEscalates(t *testing.T) {
	db := testDB(t)
	s, be := newTestSentry(t, db)

	fail(s, "203.0.113.5", 2)
	if be.isBanned("203.0.113.5") {
		t.Fatal("banned below threshold")
	}
	fail(s, "203.0.113.5", 1)
	if !be.isBanned("203.0.113.5") || !s.IsBanned("203.0.113.5") {
		t.Fatal("not banned at threshold")
	}

	var row models.BannedIP
	db.Where("ip = ? AND status = ?", "203.0.113.5", "banned").First(&row)
	if row.Source != SourceSentry || row.OffenseCount != 1 || row.ExpiresAt == nil ||
		row.Extension != "1001" || row.Domain != "pbx.example" {
		t.Fatalf("unexpected first ban row: %+v", row)
	}
	if d := time.Until(*row.ExpiresAt); d < 9*time.Minute || d > 10*time.Minute {
		t.Fatalf("first ban duration %s, want ~10m", d)
	}

	// Expire it, offend again: second rung (1h).
	if err := s.Unban("203.0.113.5", "test"); err != nil {
		t.Fatal(err)
	}
	fail(s, "203.0.113.5", 3)
	row = models.BannedIP{} // GORM adds "id = <row.ID>" to First on a non-zero struct
	db.Where("ip = ? AND status = ?", "203.0.113.5", "banned").First(&row)
	if row.OffenseCount != 2 || row.ExpiresAt == nil || time.Until(*row.ExpiresAt) < 59*time.Minute {
		t.Fatalf("second ban should be ~1h, got %+v", row)
	}

	// Third offence is past the ladder: permanent, when that's set.
	s.cfg.Permanent = true
	s.Unban("203.0.113.5", "test")
	fail(s, "203.0.113.5", 3)
	var third models.BannedIP
	db.Where("ip = ? AND status = ?", "203.0.113.5", "banned").First(&third)
	if third.OffenseCount != 3 || third.ExpiresAt != nil {
		t.Fatalf("third ban should be permanent, got %+v", third)
	}
}

func TestTrustedIPsAreNeverBanned(t *testing.T) {
	db := testDB(t)
	acl := models.ACL{Name: "providers", Default: "deny"}
	db.Create(&acl)
	db.Create(&models.ACLNode{ACLUUID: acl.UUID, Type: "allow", CIDR: "192.0.2.0/24", Enabled: true})
	// Too broad to trust: must be ignored, or the sentry would never ban anything.
	db.Create(&models.ACLNode{ACLUUID: acl.UUID, Type: "allow", CIDR: "0.0.0.0/0", Enabled: true})
	db.Create(&models.Gateway{GatewayName: "carrier", Proxy: "sip:sip.carrier.example:5060", Enabled: true})

	s, be := newTestSentry(t, db, "100.64.0.0/10")

	for _, ip := range []string{"127.0.0.1", "192.0.2.10", "198.51.100.7", "100.64.1.1"} {
		fail(s, ip, 10)
		if be.isBanned(ip) {
			t.Errorf("trusted IP %s was banned", ip)
		}
	}
	if err := s.BanManual("192.0.2.10", "x", nil); err == nil {
		t.Error("manual ban of a trusted IP should fail")
	}

	// A registered phone protects its NAT address.
	s.HandleRegister(func(k string) string { return map[string]string{"Network-Ip": "203.0.113.9"}[k] })
	fail(s, "203.0.113.9", 10)
	if be.isBanned("203.0.113.9") {
		t.Error("IP with a current registration was banned")
	}

	// Untrusted still gets banned.
	fail(s, "203.0.113.50", 3)
	if !be.isBanned("203.0.113.50") {
		t.Error("untrusted IP not banned")
	}
}

func TestReconcileUnbansNewlyTrustedIP(t *testing.T) {
	db := testDB(t)
	s, be := newTestSentry(t, db)
	fail(s, "192.0.2.44", 3)
	if !be.isBanned("192.0.2.44") {
		t.Fatal("expected ban")
	}

	// The admin adds the IP as a trunk/ACL entry; the janitor lifts the ban.
	acl := models.ACL{Name: "providers", Default: "deny"}
	db.Create(&acl)
	db.Create(&models.ACLNode{ACLUUID: acl.UUID, Type: "allow", CIDR: "192.0.2.44", Enabled: true})
	s.janitorTick()
	if be.isBanned("192.0.2.44") || s.IsBanned("192.0.2.44") {
		t.Fatal("ban not lifted after IP became trusted")
	}
	var row models.BannedIP
	db.Where("ip = ?", "192.0.2.44").First(&row)
	if row.Status != "unbanned" || !strings.HasPrefix(row.UnbanReason, "now trusted") {
		t.Fatalf("row not marked unbanned: %+v", row)
	}
}

func TestExpiryAndRestartReapply(t *testing.T) {
	db := testDB(t)
	s, _ := newTestSentry(t, db)
	d := time.Hour
	if err := s.BanManual("203.0.113.77", "manual test", &d); err != nil {
		t.Fatal(err)
	}
	// An expired one, and a fail2ban row the sentry must leave alone.
	past := time.Now().Add(-time.Minute)
	db.Create(&models.BannedIP{IP: "203.0.113.78", Source: SourceSentry, Status: "banned", ExpiresAt: &past})
	db.Create(&models.BannedIP{IP: "203.0.113.79", Source: "freeswitch-callsign", Status: "banned"})

	// Simulate an API restart.
	s2, be2 := newTestSentry(t, db)
	if got := s2.ActiveIPs(); len(got) != 1 || got[0] != "203.0.113.77" {
		t.Fatalf("active after restart = %v", got)
	}
	_ = be2
	var expired models.BannedIP
	db.Where("ip = ?", "203.0.113.78").First(&expired)
	if expired.Status != "unbanned" {
		t.Fatal("ban that expired while down was not marked unbanned")
	}
	var f2b models.BannedIP
	db.Where("ip = ?", "203.0.113.79").First(&f2b)
	if f2b.Status != "banned" {
		t.Fatal("sentry touched a fail2ban row")
	}
	if err := s2.Unban("203.0.113.79", "x"); err != ErrNotBanned {
		t.Fatalf("unbanning a fail2ban row via sentry: err = %v, want ErrNotBanned", err)
	}
}

func TestHangupScannerDetection(t *testing.T) {
	db := testDB(t)
	s, be := newTestSentry(t, db)
	ev := map[string]string{
		"Call-Direction":            "inbound",
		"Hangup-Cause":              "NO_ROUTE_DESTINATION",
		"Variable_sip_network_ip":   "203.0.113.200",
		"Caller-Destination-Number": "0097254123456",
	}
	get := func(k string) string { return ev[k] }

	ev["Variable_sip_authorized"] = "true"
	for i := 0; i < 5; i++ {
		s.HandleHangup(get)
	}
	if be.isBanned("203.0.113.200") {
		t.Fatal("authorized caller counted as scanner")
	}

	delete(ev, "Variable_sip_authorized")
	for i := 0; i < 3; i++ {
		s.HandleHangup(get)
	}
	if !be.isBanned("203.0.113.200") {
		t.Fatal("scanner not banned")
	}

	// A tenant's carrier calling a number that isn't here is no scanner,
	// but wrong passwords from there still are.
	ev["Variable_sip_network_ip"] = "203.0.113.202"
	s.SetTenantTrunk(func(ip string) bool { return ip == "203.0.113.202" })
	for i := 0; i < 5; i++ {
		s.HandleHangup(get)
	}
	if be.isBanned("203.0.113.202") {
		t.Fatal("a tenant's carrier counted as scanner")
	}
	fail(s, "203.0.113.202", 3)
	if !be.isBanned("203.0.113.202") {
		t.Fatal("a tenant's trunk address can't be banned")
	}

	// Normal hangups are ignored.
	ev["Variable_sip_network_ip"] = "203.0.113.201"
	ev["Hangup-Cause"] = "NORMAL_CLEARING"
	for i := 0; i < 5; i++ {
		s.HandleHangup(get)
	}
	if be.isBanned("203.0.113.201") {
		t.Fatal("normal call counted")
	}
}

func TestRegisterFailureHeaders(t *testing.T) {
	db := testDB(t)
	s, be := newTestSentry(t, db)
	ev := map[string]string{"Network-Ip": "203.0.113.31", "To-User": "1001", "To-Host": "pbx.example", "User-Agent": "friendly-scanner"}
	for i := 0; i < 3; i++ {
		s.HandleRegisterFailure(func(k string) string { return ev[k] })
	}
	if !be.isBanned("203.0.113.31") {
		t.Fatal("not banned after register failures")
	}
	var row models.BannedIP
	db.Where("ip = ?", "203.0.113.31").First(&row)
	if row.UserAgent != "friendly-scanner" {
		t.Fatalf("user agent not recorded: %+v", row)
	}
}

func TestNftCommands(t *testing.T) {
	var calls []string
	orig := runner
	runner = func(name string, args []string, stdin string) error {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return nil
	}
	defer func() { runner = orig }()

	b := &nftBackend{}
	until := time.Now().Add(10 * time.Minute)
	b.Ban("203.0.113.5", &until)
	b.Ban("2001:db8::1", nil)
	b.Unban("203.0.113.5")

	want := []string{
		"nft add element inet callsign_sentry blocklist4 { 203.0.113.5 timeout ",
		"nft add element inet callsign_sentry blocklist6 { 2001:db8::1 }",
		"nft delete element inet callsign_sentry blocklist4 { 203.0.113.5 }",
	}
	if len(calls) != 3 {
		t.Fatalf("calls = %v", calls)
	}
	for i, w := range want {
		if !strings.HasPrefix(calls[i], w) {
			t.Errorf("call %d = %q, want prefix %q", i, calls[i], w)
		}
	}
}
