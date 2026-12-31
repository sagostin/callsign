package security

// Firewall backends for the IP sentry. Ported from gofaxserver's IP sentry.
//
// nft and ipset need CAP_NET_ADMIN in the API's network namespace. With
// docker-compose's network_mode: host that is the host's firewall, so the API
// container needs `cap_add: [NET_ADMIN]` and the nftables/ipset tools.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	log "github.com/sirupsen/logrus"
)

// Backend enforces bans in the host firewall. Implementations must be
// idempotent: banning a banned IP or unbanning an unbanned IP succeeds.
type Backend interface {
	Name() string
	// Bootstrap creates the dedicated table/sets and the rules that drop what
	// banned addresses send to ports. It can be called again with others.
	Bootstrap(ports []int) error
	// Ban blocks the IP until the given time (nil = permanent).
	Ban(ip string, until *time.Time) error
	// Unban removes the block for the IP.
	Unban(ip string) error
	// Sync re-asserts every active ban, after a firewall flush or a failed
	// earlier operation.
	Sync(active []ActiveBan) error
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

// NewBackend returns the named backend: auto, nft, ipset or log-only.
func NewBackend(name string) (Backend, error) {
	switch name {
	case "auto", "":
		return &autoBackend{Backend: &logOnlyBackend{}}, nil
	case "nft":
		return &nftBackend{}, nil
	case "ipset":
		return &ipsetBackend{}, nil
	case "log-only":
		return &logOnlyBackend{}, nil
	default:
		return nil, fmt.Errorf("unknown sentry backend %q (want auto, nft, ipset or log-only)", name)
	}
}

// autoBackend takes the first firewall that can be used. While there is none
// it records only, and tries again with each Bootstrap.
type autoBackend struct{ Backend }

func (b *autoBackend) Bootstrap(ports []int) error {
	if b.Backend.Name() != "log-only" {
		return b.Backend.Bootstrap(ports)
	}
	var why []string
	for _, f := range []Backend{&nftBackend{}, &ipsetBackend{}} {
		err := f.Bootstrap(ports)
		if err == nil {
			b.Backend = f
			return nil
		}
		why = append(why, err.Error())
	}
	return errors.New(strings.Join(why, "; "))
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

// nftScript creates or updates a dedicated table, so CallSign never touches
// other rules. The input chain hooks at filter - 10 so drops happen before
// ufw/firewalld accept the packet. Bans stay when it runs again. Only ports
// are blocked: whoever is banned by mistake can still reach the website, and
// the server over SSH.
func nftScript(ports []int) string {
	drop := "meta l4proto { tcp, udp } th dport { " + joinPorts(ports) + " } drop\n"
	return `add table inet ` + nftTable + `
add set inet ` + nftTable + ` blocklist4 { type ipv4_addr; flags timeout; }
add set inet ` + nftTable + ` blocklist6 { type ipv6_addr; flags timeout; }
add chain inet ` + nftTable + ` input { type filter hook input priority filter - 10; policy accept; }
flush chain inet ` + nftTable + ` input
add rule inet ` + nftTable + ` input ip saddr @blocklist4 ` + drop +
		`add rule inet ` + nftTable + ` input ip6 saddr @blocklist6 ` + drop
}

func joinPorts(ports []int) string {
	out := make([]string, len(ports))
	for i, p := range ports {
		out[i] = strconv.Itoa(p)
	}
	return strings.Join(out, ",")
}

type nftBackend struct{ ports []int }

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

func (b *nftBackend) Bootstrap(ports []int) error {
	b.ports = ports
	return runner("nft", []string{"-f", "-"}, nftScript(ports))
}

// withHeal runs op; if it fails (e.g. the table was flushed), it bootstraps
// and retries once.
func (b *nftBackend) withHeal(op func() error) error {
	if err := op(); err == nil {
		return nil
	}
	if err := b.Bootstrap(b.ports); err != nil {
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

func (b *nftBackend) Sync(active []ActiveBan) error {
	var sb strings.Builder
	sb.WriteString("list chain inet " + nftTable + " input\n") // fails when the rules are gone
	for _, a := range active {
		fmt.Fprintf(&sb, "add element inet %s %s { %s }\n", nftTable, nftSet(a.IP), nftElem(a.IP, a.ExpiresAt))
	}
	return b.withHeal(func() error { return runner("nft", []string{"-f", "-"}, sb.String()) })
}

// ---------------------------------------------------------------------------
// ipset + iptables/ip6tables
// ---------------------------------------------------------------------------

const (
	ipsetName4 = "callsign_block"
	ipsetName6 = "callsign_block6"
	ipsetChain = "CALLSIGN_BLOCK"
)

type ipsetBackend struct{ ports []int }

func (b *ipsetBackend) Name() string { return "ipset" }

func (b *ipsetBackend) Bootstrap(ports []int) error {
	b.ports = ports
	if err := b.rules(ipsetName4, "inet", "iptables"); err != nil {
		return err
	}
	if err := b.rules(ipsetName6, "inet6", "ip6tables"); err != nil { // no IPv6 here
		log.Debugf("Sentry: IPv6 addresses can't be blocked: %v", err)
	}
	return nil
}

func (b *ipsetBackend) rules(set, family, iptables string) error {
	// timeout 0 on the set enables per-element timeouts
	if err := runner("ipset", []string{"create", "-exist", set, "hash:ip", "family", family, "timeout", "0"}, ""); err != nil {
		return err
	}
	// The rule of versions that blocked every port.
	_ = runner(iptables, []string{"-D", "INPUT", "-m", "set", "--match-set", set, "src", "-j", "DROP"}, "")
	_ = runner(iptables, []string{"-N", ipsetChain}, "") // it may be there
	if err := runner(iptables, []string{"-F", ipsetChain}, ""); err != nil {
		return err
	}
	for i := 0; i < len(b.ports); i += 15 { // multiport takes no more
		for _, proto := range []string{"udp", "tcp"} {
			if err := runner(iptables, []string{"-A", ipsetChain, "-p", proto, "-m", "multiport", "--dports", joinPorts(b.ports[i:min(i+15, len(b.ports))]),
				"-m", "set", "--match-set", set, "src", "-j", "DROP"}, ""); err != nil {
				return err
			}
		}
	}
	if err := runner(iptables, []string{"-C", "INPUT", "-j", ipsetChain}, ""); err != nil {
		return runner(iptables, []string{"-I", "INPUT", "1", "-j", ipsetChain}, "")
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
	if err := b.Bootstrap(b.ports); err != nil {
		return err
	}
	return runner("ipset", args, "")
}

func (b *ipsetBackend) Unban(ip string) error {
	_ = runner("ipset", []string{"del", "-exist", ipsetFor(ip), ip}, "")
	return nil
}

func (b *ipsetBackend) Sync(active []ActiveBan) error {
	if err := runner("iptables", []string{"-C", "INPUT", "-j", ipsetChain}, ""); err != nil {
		if err := b.Bootstrap(b.ports); err != nil {
			return err
		}
	}
	var last error
	for _, a := range active {
		if err := b.Ban(a.IP, a.ExpiresAt); err != nil {
			last = err
		}
	}
	return last
}

// ---------------------------------------------------------------------------
// log-only: detection and records, no firewall changes
// ---------------------------------------------------------------------------

type logOnlyBackend struct{}

func (b *logOnlyBackend) Name() string { return "log-only" }

// Bootstrap takes away what another backend left in the firewall before
// SENTRY_BACKEND was changed, where that can be done.
func (b *logOnlyBackend) Bootstrap([]int) error {
	_ = runner("nft", []string{"delete", "table", "inet", nftTable}, "")
	_ = runner("ipset", []string{"flush", ipsetName4}, "")
	_ = runner("ipset", []string{"flush", ipsetName6}, "")
	return nil
}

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

func (b *logOnlyBackend) Sync([]ActiveBan) error { return nil }
