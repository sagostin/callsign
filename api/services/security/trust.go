package security

import (
	"context"
	"net"
	"strings"
	"sync"
	"time"

	"callsign/models"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// Trust decides which source IPs must never be banned: configured whitelist
// entries, loopback, allow entries in the FreeSWITCH ACLs, the provider's
// SIP trunks (gateways), and IPs that a phone signed in from in the last day. The
// last one keeps a single phone with a wrong password from locking out every
// device behind the same office NAT.
type Trust struct {
	db       *gorm.DB
	static   []*net.IPNet
	regTTL   time.Duration
	resolver func(ctx context.Context, host string) ([]string, error)
	srv      func(ctx context.Context, service, proto, name string) (string, []*net.SRV, error)

	found map[string][]string // by gateway host, when DNS last knew; Refresh only

	mu         sync.RWMutex
	aclNets    []*net.IPNet
	hostIPs    map[string]string    // ip -> reason (gateways, app clients)
	registered map[string]time.Time // ip -> last successful REGISTER
	callers    map[string]time.Time // ip -> last call that reached a tenant
}

// NewTrust builds the trust list. whitelist holds IPs or CIDRs; loopback is
// always trusted. db may be nil (tests).
func NewTrust(db *gorm.DB, whitelist []string) *Trust {
	t := &Trust{
		db:         db,
		regTTL:     24 * time.Hour, // through an outage in which no phone can sign in
		resolver:   net.DefaultResolver.LookupHost,
		srv:        net.DefaultResolver.LookupSRV,
		found:      map[string][]string{},
		hostIPs:    map[string]string{},
		registered: map[string]time.Time{},
		callers:    map[string]time.Time{},
	}
	for _, w := range append([]string{"127.0.0.0/8", "::1/128"}, whitelist...) {
		if n := parseNet(w); n != nil {
			t.static = append(t.static, n)
		} else if strings.TrimSpace(w) != "" {
			log.Warnf("Sentry: ignoring invalid whitelist entry %q", w)
		}
	}
	// This server's own.
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok {
				t.static = append(t.static, parseNet(n.IP.String()))
			}
		}
	}
	return t
}

// parseNet accepts "1.2.3.4" or "1.2.3.0/24".
func parseNet(s string) *net.IPNet {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	if _, n, err := net.ParseCIDR(s); err == nil {
		return n
	}
	if ip := net.ParseIP(s); ip != nil {
		bits := 32
		if ip.To4() == nil {
			bits = 128
		}
		return &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)}
	}
	return nil
}

// Check reports whether ip is trusted, and why.
func (t *Trust) Check(ipStr string) (bool, string) {
	ip := net.ParseIP(ipStr)
	if ip == nil {
		return false, ""
	}
	for _, n := range t.static {
		if n.Contains(ip) {
			return true, "whitelist"
		}
	}
	key := ip.String()

	t.mu.RLock()
	defer t.mu.RUnlock()
	for _, n := range t.aclNets {
		if n.Contains(ip) {
			return true, "acl"
		}
	}
	if reason, ok := t.hostIPs[key]; ok {
		return true, reason
	}
	if seen, ok := t.registered[key]; ok && time.Since(seen) < t.regTTL {
		return true, "registered"
	}
	return false, ""
}

// NoteRegistered records a successful SIP registration from ip.
func (t *Trust) NoteRegistered(ipStr string) {
	ip := net.ParseIP(ipStr)
	if ip == nil {
		return
	}
	t.mu.Lock()
	t.registered[ip.String()] = time.Now()
	t.mu.Unlock()
}

// here reports whether host, FreeSWITCH's, is this machine.
func (t *Trust) here(host string) bool {
	if host == "" || host == "localhost" {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	addrs, err := t.resolver(ctx, host)
	if err != nil {
		return false
	}
	own := t.static[:2] // loopback
	if local, err := net.InterfaceAddrs(); err == nil {
		for _, a := range local {
			if n, ok := a.(*net.IPNet); ok {
				own = append(own[:len(own):len(own)], parseNet(n.IP.String()))
			}
		}
	}
	for _, a := range addrs {
		for _, n := range own {
			if ip := net.ParseIP(a); ip != nil && n.Contains(ip) {
				return true
			}
		}
	}
	return false
}

// NoteCaller records a call from ip that reached a tenant's number: a carrier
// whose addresses aren't all known here.
func (t *Trust) NoteCaller(ipStr string) {
	if ip := net.ParseIP(ipStr); ip != nil {
		t.mu.Lock()
		t.callers[ip.String()] = time.Now()
		t.mu.Unlock()
	}
}

// Caller reports whether calls from ip have reached a tenant lately.
func (t *Trust) Caller(ip string) bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	seen, ok := t.callers[ip]
	return ok && time.Since(seen) < t.regTTL
}

// near reports an address of a private network: a phone in the same building,
// or a router that hides everyone behind it. Attacks come from elsewhere, so
// these are only banned by hand.
func near(ipStr string) bool {
	ip := net.ParseIP(ipStr)
	return ip != nil && (ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast())
}

// Refresh reloads ACL entries, gateway hosts and app-client registrations
// from the database, and forgets registrations older than the TTL. What was
// known stays when the database doesn't answer.
func (t *Trust) Refresh() {
	var aclNets []*net.IPNet
	hostIPs := map[string]string{}
	for _, ip := range models.CallPeerAddresses() {
		hostIPs[ip.String()] = "server"
	}

	if t.db != nil {
		var nodes []models.ACLNode
		// Filter CIDR in Go: GORM names the CIDR column "c_id_r"
		if err := t.db.Where("enabled = ? AND type = ?", true, "allow").Find(&nodes).Error; err != nil {
			log.Warnf("Sentry: loading ACL nodes: %v", err)
			return
		}
		for _, n := range nodes {
			ipn := parseNet(n.CIDR)
			if ipn == nil {
				continue
			}
			// Ignore very broad entries (e.g. 0.0.0.0/0 in an allow-all
			// list): trusting them would disable the sentry.
			ones, bits := ipn.Mask.Size()
			if (bits == 32 && ones < 8) || (bits == 128 && ones < 32) {
				continue
			}
			aclNets = append(aclNets, ipn)
		}

		var gateways []models.Gateway
		// Not the ones tenants add: naming a host mustn't stop bans on it.
		if err := t.db.Where("enabled = ? AND by_tenant = ?", true, false).Find(&gateways).Error; err != nil {
			log.Warnf("Sentry: loading gateways: %v", err)
			return
		}
		for _, g := range gateways {
			for _, a := range strings.Fields(strings.ReplaceAll(g.InboundFrom, ",", " ")) {
				if n := parseNet(a); n != nil {
					aclNets = append(aclNets, n)
				}
			}
			for _, h := range []string{g.Proxy, g.RegisterProxy, g.Realm} {
				for _, ip := range t.resolve(h) {
					hostIPs[ip] = "gateway"
				}
			}
		}

		var clients []models.ClientRegistration
		if err := t.db.Where("status = ? AND contact_ip <> '' AND expires_at > ?", "registered", time.Now()).
			Find(&clients).Error; err != nil {
			log.Warnf("Sentry: loading client registrations: %v", err)
			return
		}
		for _, c := range clients {
			if ip := net.ParseIP(c.ContactIP); ip != nil {
				hostIPs[ip.String()] = "registered"
			}
		}
	}

	t.mu.Lock()
	t.aclNets = aclNets
	t.hostIPs = hostIPs
	for ip, seen := range t.registered {
		if time.Since(seen) >= t.regTTL {
			delete(t.registered, ip)
		}
	}
	for ip, seen := range t.callers {
		if time.Since(seen) >= t.regTTL {
			delete(t.callers, ip)
		}
	}
	t.mu.Unlock()
}

// resolve turns a gateway proxy value ("sip:host:5060", "host;transport=tcp",
// "1.2.3.4") into IP addresses. Without a port the host may be a name whose SRV
// records list the carrier's servers. While DNS doesn't answer they are those
// it gave last.
func (t *Trust) resolve(hostport string) []string {
	h := strings.TrimSpace(hostport)
	h = strings.TrimPrefix(strings.TrimPrefix(h, "sips:"), "sip:")
	if i := strings.IndexAny(h, ";?"); i >= 0 {
		h = h[:i]
	}
	port := false
	if host, _, err := net.SplitHostPort(h); err == nil {
		h, port = host, true
	}
	h = strings.Trim(h, "[]")
	if h == "" {
		return nil
	}
	if ip := net.ParseIP(h); ip != nil {
		return []string{ip.String()}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	hosts := []string{h}
	if !port {
		for _, s := range [][2]string{{"sip", "udp"}, {"sip", "tcp"}, {"sips", "tcp"}} {
			if _, records, err := t.srv(ctx, s[0], s[1], h); err == nil {
				for _, r := range records {
					hosts = append(hosts, strings.TrimSuffix(r.Target, "."))
				}
			}
		}
	}
	var out []string
	for _, host := range hosts {
		addrs, err := t.resolver(ctx, host)
		if err != nil {
			log.Debugf("Sentry: resolving gateway host %q: %v", host, err)
			continue
		}
		for _, a := range addrs {
			if ip := net.ParseIP(a); ip != nil {
				out = append(out, ip.String())
			}
		}
	}
	if len(out) == 0 {
		return t.found[h]
	}
	t.found[h] = out
	return out
}
