package security

// Firewall backends for the IP sentry. Ported from gofaxserver's IP sentry.
//
// nft and ipset need CAP_NET_ADMIN in the API's network namespace. With
// docker-compose's network_mode: host that is the host's firewall, so the API
// container needs `cap_add: [NET_ADMIN]` and the nftables/ipset tools.

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	log "github.com/sirupsen/logrus"
)

// Backend enforces bans in the host firewall. Implementations must be
// idempotent: banning a banned IP or unbanning an unbanned IP succeeds.
type Backend interface {
	Name() string
	// Bootstrap creates the dedicated table/sets and drop rules if missing.
	Bootstrap() error
	// Ban blocks the IP until the given time (nil = permanent).
	Ban(ip string, until *time.Time) error
	// Unban removes the block for the IP.
	Unban(ip string) error
	// Sync re-asserts every active ban (after a firewall flush or a failed
	// earlier operation) and returns the number of errors.
	Sync(active []ActiveBan) int
}

// ActiveBan is what a backend needs to re-assert a ban.
type ActiveBan struct {
	IP        string
	ExpiresAt *time.Time
}

const cmdTimeout = 10 * time.Second

// runner executes a firewall command. A variable so tests can capture calls.
var runner = func(name string, args []string, stdin string) error {
	ctx, cancel := context.WithTimeout(context.Background(), cmdTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(out.String()))
	}
	return nil
}

// NewBackend returns the named backend: nft, ipset or log-only.
func NewBackend(name string) (Backend, error) {
	switch name {
	case "nft":
		return &nftBackend{}, nil
	case "ipset":
		return &ipsetBackend{}, nil
	case "log-only", "":
		return &logOnlyBackend{}, nil
	default:
		return nil, fmt.Errorf("unknown sentry backend %q (want nft, ipset or log-only)", name)
	}
}

func isIPv6(ip string) bool { return strings.Contains(ip, ":") }

func secondsUntil(t time.Time) int64 {
	s := int64(time.Until(t).Seconds())
	if s < 1 {
		s = 1
	}
	return s
}

// ---------------------------------------------------------------------------
// nftables
// ---------------------------------------------------------------------------

const nftTable = "callsign_sentry"

// nftBootstrapScript creates a dedicated table, so CallSign never touches
// other rules. The input chain hooks at filter - 10 so drops happen before
// ufw/firewalld accept the packet.
const nftBootstrapScript = `table inet ` + nftTable + ` {
	set blocklist4 {
		type ipv4_addr
		flags timeout
	}
	set blocklist6 {
		type ipv6_addr
		flags timeout
	}
	chain input {
		type filter hook input priority filter - 10; policy accept;
		ip saddr @blocklist4 drop
		ip6 saddr @blocklist6 drop
	}
}
`

type nftBackend struct{}

func (b *nftBackend) Name() string { return "nft" }

func nftSet(ip string) string {
	if isIPv6(ip) {
		return "blocklist6"
	}
	return "blocklist4"
}

func nftElem(ip string, until *time.Time) string {
	if until == nil {
		return ip
	}
	return fmt.Sprintf("%s timeout %ds", ip, secondsUntil(*until))
}

// ensureTable bootstraps only when the table is missing.
func (b *nftBackend) ensureTable() error {
	if err := runner("nft", []string{"list", "table", "inet", nftTable}, ""); err == nil {
		return nil
	}
	return runner("nft", []string{"-f", "-"}, nftBootstrapScript)
}

func (b *nftBackend) Bootstrap() error { return b.ensureTable() }

// withHeal runs op; if it fails (e.g. the table was flushed), it bootstraps
// and retries once.
func (b *nftBackend) withHeal(op func() error) error {
	if err := op(); err == nil {
		return nil
	}
	if err := b.ensureTable(); err != nil {
		return err
	}
	return op()
}

func (b *nftBackend) Ban(ip string, until *time.Time) error {
	return b.withHeal(func() error {
		return runner("nft", []string{"add", "element", "inet", nftTable, nftSet(ip), "{ " + nftElem(ip, until) + " }"}, "")
	})
}

func (b *nftBackend) Unban(ip string) error {
	// A missing element is fine.
	_ = runner("nft", []string{"delete", "element", "inet", nftTable, nftSet(ip), "{ " + ip + " }"}, "")
	return nil
}

func (b *nftBackend) Sync(active []ActiveBan) int {
	if len(active) == 0 {
		if err := b.ensureTable(); err != nil {
			return 1
		}
		return 0
	}
	var sb strings.Builder
	for _, a := range active {
		fmt.Fprintf(&sb, "add element inet %s %s { %s }\n", nftTable, nftSet(a.IP), nftElem(a.IP, a.ExpiresAt))
	}
	if err := b.withHeal(func() error { return runner("nft", []string{"-f", "-"}, sb.String()) }); err != nil {
		log.Warnf("Sentry: nft sync failed: %v", err)
		return 1
	}
	return 0
}

// ---------------------------------------------------------------------------
// ipset + iptables/ip6tables
// ---------------------------------------------------------------------------

const (
	ipsetName4 = "callsign_block"
	ipsetName6 = "callsign_block6"
)

type ipsetBackend struct{}

func (b *ipsetBackend) Name() string { return "ipset" }

func (b *ipsetBackend) Bootstrap() error {
	for _, f := range []struct{ set, family, iptables string }{
		{ipsetName4, "inet", "iptables"},
		{ipsetName6, "inet6", "ip6tables"},
	} {
		// timeout 0 on the set enables per-element timeouts
		if err := runner("ipset", []string{"create", "-exist", f.set, "hash:ip", "family", f.family, "timeout", "0"}, ""); err != nil {
			return err
		}
		rule := []string{"INPUT", "-m", "set", "--match-set", f.set, "src", "-j", "DROP"}
		if err := runner(f.iptables, append([]string{"-C"}, rule...), ""); err != nil {
			if err := runner(f.iptables, append([]string{"-I", "INPUT", "1"}, rule[1:]...), ""); err != nil {
				return err
			}
		}
	}
	return nil
}

func ipsetFor(ip string) string {
	if isIPv6(ip) {
		return ipsetName6
	}
	return ipsetName4
}

func (b *ipsetBackend) Ban(ip string, until *time.Time) error {
	timeout := "0" // never expires
	if until != nil {
		timeout = fmt.Sprintf("%d", secondsUntil(*until))
	}
	args := []string{"add", "-exist", ipsetFor(ip), ip, "timeout", timeout}
	if err := runner("ipset", args, ""); err == nil {
		return nil
	}
	if err := b.Bootstrap(); err != nil {
		return err
	}
	return runner("ipset", args, "")
}

func (b *ipsetBackend) Unban(ip string) error {
	_ = runner("ipset", []string{"del", "-exist", ipsetFor(ip), ip}, "")
	return nil
}

func (b *ipsetBackend) Sync(active []ActiveBan) int {
	errs := 0
	for _, a := range active {
		if err := b.Ban(a.IP, a.ExpiresAt); err != nil {
			errs++
		}
	}
	return errs
}

// ---------------------------------------------------------------------------
// log-only: detection and records, no firewall changes
// ---------------------------------------------------------------------------

type logOnlyBackend struct{}

func (b *logOnlyBackend) Name() string     { return "log-only" }
func (b *logOnlyBackend) Bootstrap() error { return nil }

func (b *logOnlyBackend) Ban(ip string, until *time.Time) error {
	dur := "permanent"
	if until != nil {
		dur = time.Until(*until).Round(time.Second).String()
	}
	log.Warnf("Sentry [log-only]: would block %s (%s)", ip, dur)
	return nil
}

func (b *logOnlyBackend) Unban(ip string) error {
	log.Infof("Sentry [log-only]: would unblock %s", ip)
	return nil
}

func (b *logOnlyBackend) Sync(_ []ActiveBan) int { return 0 }
