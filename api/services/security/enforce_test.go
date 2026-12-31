package security

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"callsign/config"
	"callsign/models"
)

// commands replaces the firewall's programs; those in broken fail.
func commands(t *testing.T, broken ...string) *[]string {
	t.Helper()
	var ran []string
	was := runner
	runner = func(name string, args []string, stdin string) error {
		ran = append(ran, strings.TrimSpace(name+" "+strings.Join(args, " ")+" "+stdin))
		if slices.Contains(broken, name) {
			return errors.New(name + ": not permitted")
		}
		return nil
	}
	t.Cleanup(func() { runner = was })
	return &ran
}

func TestAutoTakesWhatWorks(t *testing.T) {
	start := func(host string) *Sentry {
		t.Helper()
		cfg := testConfig()
		cfg.FreeSwitch = host
		s, err := New(testDB(t), cfg)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	ran := commands(t)
	if m := start("127.0.0.1").Metrics(); m.Backend != "nft" || !m.Enforcing || m.Problem != "" {
		t.Errorf("with nft: %+v", m)
	}
	if !strings.Contains((*ran)[0], "th dport { 5060,5061,5080,5081 } drop") {
		t.Errorf("not only SIP is blocked: %s", (*ran)[0])
	}
	commands(t, "nft")
	if m := start("localhost").Metrics(); m.Backend != "ipset" || !m.Enforcing {
		t.Errorf("without nft: %+v", m)
	}
	commands(t, "nft", "ipset")
	s := start("")
	if m := s.Metrics(); m.Backend != "log-only" || m.Enforcing || !strings.Contains(m.Problem, "needs NET_ADMIN") {
		t.Errorf("without either: %+v", m)
	}
	commands(t) // now it can
	s.janitorTick()
	if m := s.Metrics(); m.Backend != "nft" || !m.Enforcing {
		t.Errorf("later: %+v", m)
	}
	// Blocking here would do nothing for a FreeSWITCH elsewhere.
	ran = commands(t)
	s = start("203.0.113.77")
	s.janitorTick()
	if m := s.Metrics(); m.Enforcing || !strings.Contains(m.Problem, "another machine") {
		t.Errorf("elsewhere: %+v", m)
	}
	if strings.Contains(strings.Join(*ran, "\n"), "add table") {
		t.Error("made rules for a FreeSWITCH elsewhere")
	}
}

func TestBlockedPortsFollowTheProfiles(t *testing.T) {
	db := testDB(t)
	ran := commands(t)
	s := newWithBackend(db, testConfig(), &nftBackend{}, NewTrust(db, nil))
	for _, p := range []models.SIPProfileSetting{{SettingName: "sip-port", SettingValue: "15060", Enabled: true},
		{SettingName: "ws-binding", SettingValue: "127.0.0.1:5066", Enabled: true},
		{SettingName: "sip-port", SettingValue: "$${port}", Enabled: true}, {SettingName: "tls-sip-port", SettingValue: "7777"}} {
		db.Create(&p)
	}
	*ran = nil
	s.janitorTick()
	if got := strings.Join(*ran, "\n"); !strings.Contains(got, "dport { 5060,5061,5066,5080,5081,15060 }") {
		t.Errorf("ran %s", got)
	}
	*ran = nil
	s.janitorTick()
	if len(*ran) != 1 {
		t.Errorf("made the rules again: %v", *ran)
	}
}

func TestPhonesArentBannedForAnOutage(t *testing.T) {
	db := testDB(t)
	s, be := newTestSentry(t, db)
	live := false
	s.SetRegistered(func() ([]string, bool) { return []string{"203.0.113.10"}, live })
	s.noteRegistered()
	fail(s, "203.0.113.11", 5)
	live = true
	s.noteRegistered()
	fail(s, "203.0.113.11", 5) // it may still sign in
	if be.isBanned("203.0.113.11") {
		t.Error("banned while phones were signing in")
	}
	s.from.Store(1)
	fail(s, "203.0.113.10", 9)
	fail(s, "203.0.113.11", 5)
	if be.isBanned("203.0.113.10") || !be.isBanned("203.0.113.11") {
		t.Errorf("banned %v", s.ActiveIPs())
	}
}

func TestExcused(t *testing.T) {
	db := testDB(t)
	models.ShareLoad("here")
	defer models.ShareLoad("")
	off := models.Tenant{Name: "off", Domain: "off.example", Server: "here"}
	for _, tenant := range []*models.Tenant{&off, {Name: "moved", Domain: "moved.example", Server: "there"}, {Name: "ok", Domain: "ok.example", Server: "here"}} {
		if err := db.Create(tenant).Error; err != nil {
			t.Fatal(err)
		}
	}
	db.Model(&off).Update("enabled", false)
	db.Model(&models.Tenant{}).Where("name = ?", "moved").Update("server", "there")
	s, be := newTestSentry(t, db)
	for ip, domain := range map[string]string{"203.0.113.1": "off.example", "203.0.113.2": "moved.example", "203.0.113.3": "ok.example", "192.168.4.4": "ok.example"} {
		for range 5 {
			s.RecordFailure(Failure{IP: ip, Reason: "x", Domain: domain})
		}
		if got, want := be.isBanned(ip), ip == "203.0.113.3"; got != want {
			t.Errorf("%s: banned %v", domain, got)
		}
	}
	if err := s.BanManual("192.168.4.4", "", nil); err != nil {
		t.Errorf("a private address by hand: %v", err)
	}
}

func TestUnknownCarrier(t *testing.T) {
	s, be := newTestSentry(t, testDB(t))
	call := func(ip, cause, tenant string, n int) {
		for range n {
			s.HandleHangup(func(k string) string {
				return map[string]string{"Call-Direction": "inbound", "Hangup-Cause": cause, "Variable_sip_network_ip": ip, "Variable_tenant_id": tenant}[k]
			})
		}
	}
	call("203.0.113.1", "NORMAL_CLEARING", "4", 1)
	call("203.0.113.1", "NO_ROUTE_DESTINATION", "", 9)
	call("203.0.113.2", "CALL_REJECTED", "", 1)
	call("203.0.113.2", "NO_ROUTE_DESTINATION", "", 9)
	if be.isBanned("203.0.113.1") || !be.isBanned("203.0.113.2") {
		t.Errorf("banned %v", s.ActiveIPs())
	}
	fail(s, "203.0.113.1", 5) // wrong passwords count all the same
	if !be.isBanned("203.0.113.1") {
		t.Error("a caller may guess passwords")
	}
}

func TestLadder(t *testing.T) {
	db := testDB(t)
	s, _ := newTestSentry(t, db)
	left := func() time.Duration {
		fail(s, "203.0.113.5", 3)
		var row models.BannedIP
		db.Where("status = 'banned'").Last(&row)
		s.Unban("203.0.113.5", "test")
		if row.ExpiresAt == nil {
			return 0
		}
		return time.Until(*row.ExpiresAt).Round(time.Minute)
	}
	if a, b, c, d := left(), left(), left(), left(); a != 10*time.Minute || b != time.Hour || c != time.Hour || d != time.Hour {
		t.Error(a, b, c, d)
	}
	s.cfg.Permanent = true
	if got := left(); got != 0 {
		t.Errorf("not for good: %s", got)
	}
	db.Model(&models.BannedIP{}).Where("1 = 1").Update("banned_at", time.Now().Add(-remember-time.Hour))
	if got := left(); got != 10*time.Minute {
		t.Errorf("old ones count: %s", got)
	}
	if c := ConfigFrom(&config.Config{SentryBanDurations: "5m, permanent"}); len(c.Durations) != 1 || !c.Permanent {
		t.Errorf("%+v", c)
	}
}

func TestCarrierAddresses(t *testing.T) {
	db := testDB(t)
	db.Create(&models.Gateway{GatewayName: "srv", Proxy: "carrier.example", Enabled: true})
	trust, down := NewTrust(db, nil), false
	trust.resolver = func(_ context.Context, host string) ([]string, error) {
		if host == "pop1.carrier.example" && !down {
			return []string{"203.0.113.21"}, nil
		}
		return nil, errors.New("no such host")
	}
	trust.srv = func(_ context.Context, service, proto, name string) (string, []*net.SRV, error) {
		if service+proto+name == "sipudpcarrier.example" && !down {
			return "", []*net.SRV{{Target: "pop1.carrier.example."}}, nil
		}
		return "", nil, errors.New("none")
	}
	trust.Refresh()
	for range 2 {
		if ok, why := trust.Check("203.0.113.21"); !ok || why != "gateway" {
			t.Errorf("DNS down %v: %v %q", down, ok, why)
		}
		down = true // what was known stays
		trust.Refresh()
	}
	if sqlDB, err := db.DB(); err == nil {
		sqlDB.Close()
	}
	trust.Refresh()
	if ok, _ := trust.Check("203.0.113.21"); !ok {
		t.Error("forgotten without a database")
	}
}

func TestServersShareBans(t *testing.T) {
	db := testDB(t)
	models.ShareLoad("a")
	defer models.ShareLoad("")
	a, atA := newTestSentry(t, db)
	b, atB := newTestSentry(t, db)
	fail(a, "203.0.113.5", 3)
	fail(b, "203.0.113.6", 3)
	b.trust.NoteRegistered("203.0.113.7") // its phone tried the wrong server first
	fail(a, "203.0.113.7", 3)
	a.janitorTick()
	b.janitorTick()
	if !atA.isBanned("203.0.113.6") || !atB.isBanned("203.0.113.5") || atB.isBanned("203.0.113.7") {
		t.Errorf("a %v, b %v", a.ActiveIPs(), b.ActiveIPs())
	}
	if !atA.isBanned("203.0.113.5") {
		t.Error("lifted a new ban")
	}
	b.Unban("203.0.113.5", "by hand")
	a.banned["203.0.113.5"].BannedAt = time.Now().Add(-time.Minute)
	a.janitorTick()
	if atA.isBanned("203.0.113.5") {
		t.Error("still banned at a after b lifted it")
	}
}

func TestBanAStolenPhoneByHand(t *testing.T) {
	s, be := newTestSentry(t, testDB(t), "203.0.113.2")
	s.trust.NoteRegistered("203.0.113.1")
	if err := s.BanManual("203.0.113.1", "", nil); err != nil {
		t.Fatal(err)
	}
	if s.janitorTick(); !be.isBanned("203.0.113.1") {
		t.Error("lifted again")
	}
	if s.BanManual("203.0.113.2", "", nil) == nil {
		t.Error("banned an address on the list")
	}
}
