// Package egress makes HTTP requests to URLs that tenants configure (webhook
// feature codes, contact sync, calendar import, IVR web requests, fax
// webhooks) without letting those URLs reach the server's own network.
//
// A tenant admin who could point a URL at 127.0.0.1, a private address or a
// cloud metadata endpoint would be able to make the API server call internal
// services on their behalf (SSRF). The client returned by Client checks the
// address it actually connects to, after DNS resolution and on every
// redirect, so a hostname that resolves (or re-resolves) to a blocked address
// is refused too.
//
// System admins can allow specific private ranges (an on-premises server on
// a site's LAN) with EGRESS_ALLOWED_CIDRS.
package egress

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"
)

// ErrBlocked is returned (wrapped) when a URL or the address it resolves to
// isn't allowed.
var ErrBlocked = errors.New("destination not allowed")

// blockedPrefixes are ranges a tenant URL may never reach unless allowed.
// netip's IsPrivate/IsLoopback/… cover most; the rest are listed here.
var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),      // "this network"
	netip.MustParsePrefix("100.64.0.0/10"),  // carrier-grade NAT
	netip.MustParsePrefix("192.0.0.0/24"),   // IETF protocol assignments
	netip.MustParsePrefix("198.18.0.0/15"),  // benchmarking
	netip.MustParsePrefix("240.0.0.0/4"),    // reserved, incl. broadcast
	netip.MustParsePrefix("64:ff9b::/96"),   // NAT64: may map to a private IPv4
	netip.MustParsePrefix("64:ff9b:1::/48"), // local-use NAT64
	netip.MustParsePrefix("2002::/16"),      // 6to4: may embed a private IPv4
	netip.MustParsePrefix("100::/64"),       // discard-only
}

var (
	mu      sync.RWMutex
	allowed []netip.Prefix
)

// SetAllowedCIDRs replaces the ranges that are allowed even though they would
// otherwise be blocked. Invalid entries are returned as an error and skipped.
func SetAllowedCIDRs(cidrs []string) error {
	var out []netip.Prefix
	var bad []string
	for _, c := range cidrs {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		p, err := netip.ParsePrefix(c)
		if err != nil {
			// A bare address means just that address.
			a, aerr := netip.ParseAddr(c)
			if aerr != nil {
				bad = append(bad, c)
				continue
			}
			p = netip.PrefixFrom(a, a.BitLen())
		}
		out = append(out, p.Masked())
	}
	mu.Lock()
	allowed = out
	mu.Unlock()
	if len(bad) > 0 {
		return fmt.Errorf("invalid EGRESS_ALLOWED_CIDRS entries: %s", strings.Join(bad, ", "))
	}
	return nil
}

// AddrAllowed reports whether a tenant URL may connect to ip.
func AddrAllowed(ip netip.Addr) bool {
	ip = ip.Unmap()
	mu.RLock()
	for _, p := range allowed {
		if p.Contains(ip) {
			mu.RUnlock()
			return true
		}
	}
	mu.RUnlock()

	if !ip.IsValid() || ip.IsUnspecified() || ip.IsLoopback() || ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() ||
		ip.IsMulticast() {
		return false
	}
	for _, p := range blockedPrefixes {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

// CheckURL validates a URL before it's saved or requested: http(s) only, a
// host, and, when the host is an IP address, an allowed one. Hostnames are
// checked when the request is made, because DNS can change.
func CheckURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("invalid URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("%w: only http and https URLs are allowed", ErrBlocked)
	}
	host := u.Hostname()
	if host == "" {
		return fmt.Errorf("%w: URL has no host", ErrBlocked)
	}
	lower := strings.ToLower(strings.TrimSuffix(host, "."))
	if lower == "localhost" || strings.HasSuffix(lower, ".localhost") {
		return fmt.Errorf("%w: %s is a local address", ErrBlocked, host)
	}
	if ip, err := netip.ParseAddr(host); err == nil && !AddrAllowed(ip) {
		return fmt.Errorf("%w: %s is a private or reserved address", ErrBlocked, host)
	}
	return nil
}

// control runs after DNS resolution, just before each connection, with the
// address actually being dialled.
func control(network, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrBlocked, err)
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrBlocked, host)
	}
	if !AddrAllowed(ip) {
		return fmt.Errorf("%w: %s is a private or reserved address", ErrBlocked, ip)
	}
	return nil
}

// DialContext dials like net.Dialer but refuses private and reserved
// addresses, for connections (WebSockets) made to tenant-configured hosts.
func DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	d := &net.Dialer{Timeout: 5 * time.Second, Control: control}
	return d.DialContext(ctx, network, addr)
}

// maxRedirects is how many redirects a tenant URL may follow; each target is
// checked again.
const maxRedirects = 3

// Client returns an HTTP client for tenant-configured URLs. It never uses a
// proxy from the environment (that would bypass the address check), checks
// every connection's address, and re-validates each redirect.
func Client(timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second, Control: control}
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, addr)
		},
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: timeout,
		MaxIdleConns:          10,
		IdleConnTimeout:       30 * time.Second,
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return fmt.Errorf("%w: too many redirects", ErrBlocked)
			}
			return CheckURL(req.URL.String())
		},
	}
}

// Do validates req's URL and sends it with a guarded client.
func Do(req *http.Request, timeout time.Duration) (*http.Response, error) {
	if err := CheckURL(req.URL.String()); err != nil {
		return nil, err
	}
	return Client(timeout).Do(req)
}
