// Package trunks lets calls in from the addresses trunks are at. It also
// looks after the trunks tenants add themselves: whose numbers their calls
// may reach, and that the switch has loaded the allowed ones and no others.
package trunks

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"callsign/models"
	"callsign/utils/egress"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// ProvidersACL is the access list the external SIP profile lets calls in by.
const ProvidersACL = "providers"

// Directory knows where trunks are.
type Directory struct {
	DB *gorm.DB
	// FS runs a command on the switch; an error means it wasn't run.
	FS func(cmd string) (string, error)
	// Changed is called when trunks started or stopped working.
	Changed func()

	hostIPs func(ctx context.Context, host string) ([]netip.Addr, error)

	sync    sync.Mutex              // one Sync at a time
	known   map[string][]netip.Addr // the last answer for each host
	loaded  map[string]string       // tenants' trunks the switch has: name to settings; with several servers, the provider's too
	profile map[string]string       // the SIP profile each of those is on
	allowed string                  // the addresses the switch lets in

	mu  sync.RWMutex
	now state
}

type state struct {
	everyone  bool           // the access list lets anyone in
	provider  []netip.Prefix // let in by the provider's list, for any number
	trunks    []netip.Prefix // the provider's trunks, for any number too
	tenants   []claim
	owner     map[string]uint // a tenant's trunk to its tenant
	addresses map[uint][]netip.Addr
	problems  map[uint]string
}

// claim says calls from a range come from a tenant's trunk.
type claim struct {
	from   netip.Prefix
	tenant uint
}

// New makes a directory. Nothing is known until the first Sync.
func New(db *gorm.DB, fs func(string) (string, error), changed func()) *Directory {
	return &Directory{DB: db, FS: fs, Changed: changed, hostIPs: lookup, known: map[string][]netip.Addr{}}
}

// lookup finds a SIP host's addresses: its own, and those of its SRV records.
func lookup(ctx context.Context, host string) ([]netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{ip.Unmap()}, nil
	}
	hosts := []string{host}
	for _, proto := range []string{"udp", "tcp"} {
		if _, records, err := net.DefaultResolver.LookupSRV(ctx, "sip", proto, host); err == nil {
			for _, r := range records {
				hosts = append(hosts, r.Target)
			}
		}
	}
	var out []netip.Addr
	var last error
	for _, h := range hosts[:min(len(hosts), 10)] {
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", h)
		if err != nil {
			last = err
			continue
		}
		for _, ip := range ips {
			if ip = ip.Unmap(); !slices.Contains(out, ip) {
				out = append(out, ip)
			}
		}
	}
	if len(out) == 0 && last == nil {
		last = errors.New("no addresses")
	}
	return out, last
}

// Host is the host part of a trunk's proxy ("host", "host:port",
// "sip:host;transport=tcp").
func Host(proxy string) string {
	h := strings.TrimSpace(proxy)
	h = strings.TrimPrefix(strings.TrimPrefix(h, "sips:"), "sip:")
	if i := strings.IndexAny(h, ";?"); i >= 0 {
		h = h[:i]
	}
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	return strings.ToLower(strings.Trim(h, "[]"))
}

// CheckHost says why a tenant's trunk can't be at a host, nil if it can.
func (d *Directory) CheckHost(ctx context.Context, host string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ips, err := d.hostIPs(ctx, host)
	if err != nil {
		return fmt.Errorf("%s can't be found", host)
	}
	if !reachable(ips) {
		return fmt.Errorf("%s is a private or reserved address", host)
	}
	return nil
}

func reachable(ips []netip.Addr) bool {
	return !slices.ContainsFunc(ips, func(ip netip.Addr) bool { return !egress.AddrAllowed(ip) })
}

// settings is what the switch loads of a trunk, to see that it changed.
func settings(g *models.Gateway) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%q", []any{g.Proxy, g.Transport, g.Register, g.Username, g.Password,
		g.AuthUsername, g.Realm, g.FromUser, g.FromDomain, g.CallerIDInFrom, g.Ping, g.SIPHeaders}))))
}

// everything is everything about a provider's trunk, to see that it changed.
func everything(g *models.Gateway) string {
	is := *g
	is.CreatedAt, is.UpdatedAt = time.Time{}, time.Time{}
	b, _ := json.Marshal(&is)
	return fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(b, "%q%q", g.Password, g.SIPHeaders)))
}

// Sync looks trunks up again and makes the switch match: their addresses let
// in, and tenants' trunks loaded or removed.
func (d *Directory) Sync() error {
	d.sync.Lock()
	defer d.sync.Unlock()

	var all, live []models.Gateway
	if err := d.DB.Find(&all).Error; err != nil {
		return err
	}
	if err := models.LiveTrunks(d.DB).Find(&live).Error; err != nil {
		return err
	}
	var acl models.ACL
	if err := d.DB.Where("name = ? AND enabled = ?", ProvidersACL, true).Preload("Nodes", "enabled = ?", true).Limit(1).Find(&acl).Error; err != nil {
		return err
	}
	want := map[string]string{}
	d.profile = map[string]string{}
	if models.ThisServer() != "" {
		// Another server may have been the one asked to change them.
		for i := range live {
			if g := &live[i]; !g.ByTenant {
				want[g.GatewayName] = everything(g)
			}
		}
	}
	for i := range all {
		d.profile[all[i].GatewayName] = cmp.Or(all[i].ProfileName, "external")
	}
	live = slices.DeleteFunc(live, func(g models.Gateway) bool { return !g.ByTenant && g.OutboundOnly })
	hosts := map[string]bool{}
	for i := range live {
		for _, h := range hostsOf(&live[i]) {
			hosts[h] = true
		}
	}
	d.resolve(hosts)

	next := state{everyone: acl.ID != 0 && acl.Default == "allow", owner: map[string]uint{}, addresses: map[uint][]netip.Addr{}, problems: map[uint]string{}}
	var denied []netip.Prefix
	for _, n := range acl.Nodes {
		p, ok := prefix(n.CIDR)
		switch {
		case !ok:
		case n.Type == "deny":
			denied = append(denied, p)
		default:
			next.provider = append(next.provider, p)
		}
	}
	isDenied := func(ip netip.Addr) bool {
		return slices.ContainsFunc(denied, func(p netip.Prefix) bool { return p.Contains(ip) })
	}
	// Other servers that share the load pass calls on.
	for _, ip := range models.CallPeerAddresses() {
		next.trunks = append(next.trunks, netip.PrefixFrom(ip, ip.BitLen()))
	}
	for i := range live {
		g := &live[i]
		var ips []netip.Addr
		for _, h := range hostsOf(g) {
			ips = append(ips, d.known[h]...)
		}
		if g.ByTenant && !reachable(ips) { // DNS can change after it was saved
			next.problems[g.ID] = "its address is private or reserved"
			continue
		}
		if len(ips) == 0 {
			next.problems[g.ID] = "its address can't be found"
		}
		// Its addresses that calls are let in from.
		let := slices.DeleteFunc(slices.Clone(ips), func(ip netip.Addr) bool {
			return ip.IsLoopback() || ip.IsUnspecified() || isDenied(ip)
		})
		if slices.ContainsFunc(ips, isDenied) {
			next.problems[g.ID] = "its address is denied under Access Control, so calls in are refused"
		}
		next.addresses[g.ID] = let
		from, _ := models.ParseTrunkAddresses(g.InboundFrom)
		for _, ip := range let {
			from = append(from, netip.PrefixFrom(ip, ip.BitLen()))
		}
		from = slices.DeleteFunc(from, func(p netip.Prefix) bool { return slices.ContainsFunc(denied, p.Overlaps) })
		if !g.ByTenant {
			next.trunks = append(next.trunks, from...)
			continue
		}
		want[g.GatewayName] = settings(g)
		for _, p := range from {
			next.tenants = append(next.tenants, claim{p, *g.TenantID})
		}
	}
	// A tenant's trunk that isn't live still names its tenant: a call that
	// claims to come by it gets nowhere else.
	for i := range all {
		if g := &all[i]; g.ByTenant && g.TenantID != nil {
			next.owner[strings.ToLower(g.GatewayName)] = *g.TenantID
		}
	}

	d.mu.Lock()
	before := d.now
	d.now = next
	d.mu.Unlock()
	if d.Changed != nil && (!maps.Equal(before.problems, next.problems) || !slices.Equal(before.tenants, next.tenants) || !slices.Equal(before.trunks, next.trunks)) {
		d.Changed()
	}
	return d.apply(all, want)
}

// hostsOf are the hosts a trunk's carrier is at. A tenant's trunk has no
// separate one to register with.
func hostsOf(g *models.Gateway) []string {
	out := []string{Host(g.Proxy)}
	if h := Host(g.RegisterProxy); !g.ByTenant && h != "" && h != out[0] {
		out = append(out, h)
	}
	return slices.DeleteFunc(out, func(h string) bool { return h == "" })
}

func prefix(s string) (netip.Prefix, bool) {
	s = strings.TrimSpace(s)
	if p, err := netip.ParsePrefix(s); err == nil {
		return p.Masked(), true
	}
	if ip, err := netip.ParseAddr(s); err == nil {
		return netip.PrefixFrom(ip.Unmap(), ip.Unmap().BitLen()), true
	}
	return netip.Prefix{}, false
}

// resolve looks hosts up. One that can't be found keeps its last addresses.
func (d *Directory) resolve(hosts map[string]bool) {
	var wg sync.WaitGroup
	var mu sync.Mutex
	slots := make(chan struct{}, 16)
	found := map[string][]netip.Addr{}
	for h := range hosts {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer func() { <-slots; wg.Done() }()
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			ips, err := d.hostIPs(ctx, h)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				log.WithField("host", h).Debugf("Trunks: %v", err)
				ips = d.known[h]
			}
			slices.SortFunc(ips, netip.Addr.Compare)
			found[h] = ips
		}()
	}
	wg.Wait()
	d.known = found
}

// apply tells the switch what changed. What couldn't be told is tried again
// at the next Sync.
func (d *Directory) apply(all []models.Gateway, want map[string]string) error {
	if d.FS == nil {
		return nil
	}
	if let := fmt.Sprint(d.Allowed()); let != d.allowed {
		if _, err := d.FS("reloadacl"); err != nil {
			return err
		}
		d.allowed = let
	}
	if d.loaded == nil { // first run: what the switch has is as it was
		d.loaded = map[string]string{}
		for i := range all {
			if g := &all[i]; g.ByTenant || models.ThisServer() != "" {
				d.loaded[g.GatewayName] = want[g.GatewayName]
			}
		}
		if err := d.rescan(slices.Collect(maps.Keys(want))); err != nil {
			d.loaded = nil
			return err
		}
	}
	var missing []string
	for name, had := range maps.Clone(d.loaded) {
		if now, ok := want[name]; ok && now == had {
			continue
		}
		if _, err := d.FS("sofia profile " + d.on(name) + " killgw " + name); err != nil && !strings.Contains(err.Error(), "no such gateway") {
			return err
		}
		delete(d.loaded, name)
		if _, ok := want[name]; ok {
			d.waitGone(name)
		}
	}
	for name := range want {
		if _, ok := d.loaded[name]; !ok {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		if err := d.rescan(missing); err != nil {
			return err
		}
		d.loaded = want
	}
	return nil
}

// on is the SIP profile a trunk is on. One that was deleted may have been on
// any; the switch finds it by its name.
func (d *Directory) on(name string) string { return cmp.Or(d.profile[name], "external") }

// rescan makes the switch load trunks that are new to it.
func (d *Directory) rescan(names []string) error {
	profiles := map[string]bool{}
	for _, n := range names {
		profiles[d.on(n)] = true
	}
	for _, p := range slices.Sorted(maps.Keys(profiles)) {
		if _, err := d.FS("sofia profile " + p + " rescan"); err != nil {
			return err
		}
	}
	return nil
}

// waitGone waits for a removed trunk to be gone, so that the rescan loads it
// again instead of skipping it.
func (d *Directory) waitGone(name string) {
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(250 * time.Millisecond) {
		if out, err := d.FS("sofia status gateway " + name); err != nil || strings.Contains(out, "Invalid Gateway") {
			return
		}
	}
}

// Run syncs every minute, for DNS that changes and tenants that lose their
// trunks, until stop closes.
func (d *Directory) Run(stop <-chan struct{}) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		if err := d.Sync(); err != nil {
			log.WithError(err).Warn("Trunks not up to date on the switch; trying again in a minute")
		}
		select {
		case <-stop:
			return
		case <-t.C:
		}
	}
}

// Caller is whose numbers a call from outside may reach: only these tenants'
// when limited. gateway is the trunk the call says it's for. Whoever may
// call can put any name there, so it narrows the choice and never widens it.
func (d *Directory) Caller(addr, gateway string) (tenants []uint, limited bool) {
	if d == nil {
		return nil, false
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	if ip, err := netip.ParseAddr(addr); err == nil {
		tenants, limited = d.now.from(ip.Unmap())
	}
	if owner, ok := d.now.owner[strings.ToLower(gateway)]; ok {
		if limited && !slices.Contains(tenants, owner) {
			return nil, true
		}
		return []uint{owner}, true
	}
	return tenants, limited
}

// from is the tenants whose trunks are at ip, unless the provider lets it in.
func (s *state) from(ip netip.Addr) (tenants []uint, only bool) {
	has := func(p netip.Prefix) bool { return p.Contains(ip) }
	if s.everyone || slices.ContainsFunc(s.provider, has) || slices.ContainsFunc(s.trunks, has) {
		return nil, false
	}
	for _, c := range s.tenants {
		if has(c.from) && !slices.Contains(tenants, c.tenant) {
			tenants = append(tenants, c.tenant)
		}
	}
	return tenants, len(tenants) > 0
}

// OnlyTenants reports whether an address is let in only for tenants' trunks.
func (d *Directory) OnlyTenants(addr string) bool {
	_, limited := d.Caller(addr, "")
	return limited
}

// Allowed are the ranges trunks call from, for the access list.
func (d *Directory) Allowed() []netip.Prefix {
	if d == nil {
		return nil
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	out := slices.Clone(d.now.trunks)
	for _, c := range d.now.tenants {
		out = append(out, c.from)
	}
	slices.SortFunc(out, func(a, b netip.Prefix) int {
		if c := a.Addr().Compare(b.Addr()); c != 0 {
			return c
		}
		return a.Bits() - b.Bits()
	})
	return slices.Compact(out)
}

// Problem is why the switch doesn't load a trunk, or can't reach it, "" if nothing is known to be wrong. Usable says whether it's loaded.
func (d *Directory) Problem(id uint) (problem string, usable bool) {
	if d == nil {
		return "", true
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	problem = d.now.problems[id]
	_, at := d.now.addresses[id]
	return problem, problem == "" || at
}

// Addresses are where a trunk is, when calls are let in from it.
func (d *Directory) Addresses(id uint) []netip.Addr {
	if d == nil {
		return nil
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	return slices.Clone(d.now.addresses[id])
}
