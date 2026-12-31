package servers

import (
	"bufio"
	"context"
	"crypto/rand"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"callsign/models"

	log "github.com/sirupsen/logrus"
)

// Servers that share the load pass calls on to each other, over SIP between
// their external profiles (models/peer_calls.go). Each says in its line where
// its profile is, and checks that it reaches the others'.

// callsEvery is how often the way to the others is checked.
const callsEvery = 5 * time.Second

// profileAddress reads where the switch's external profile is, and the
// addresses its calls come from.
func profileAddress(status string) (at string, from []string) {
	sc := bufio.NewScanner(strings.NewReader(status))
	for sc.Scan() {
		k, v, _ := strings.Cut(sc.Text(), "\t")
		v = strings.TrimSpace(v)
		switch strings.TrimSpace(k) {
		case "SIP-IP", "Ext-SIP-IP":
			if _, err := netip.ParseAddr(v); err == nil && !slices.Contains(from, v) {
				from = append(from, v)
			}
		case "BIND-URL":
			_, v, _ = strings.Cut(v, "@")
			v, _, _ = strings.Cut(v, ";")
			if _, _, err := net.SplitHostPort(v); err == nil {
				at = v
			}
		}
	}
	return at, from
}

// answersSIP is whether something at a SIP address answers.
func answersSIP(ctx context.Context, address string) bool {
	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "udp", address)
	if err != nil {
		return false
	}
	defer conn.Close()
	id := rand.Text()
	msg := fmt.Sprintf("OPTIONS sip:%s SIP/2.0\r\nVia: SIP/2.0/UDP %s;rport;branch=z9hG4bK%s\r\nMax-Forwards: 1\r\n"+
		"From: <sip:callsign@%s>;tag=%s\r\nTo: <sip:%s>\r\nCall-ID: %s\r\nCSeq: 1 OPTIONS\r\nContent-Length: 0\r\n\r\n",
		address, conn.LocalAddr(), id, conn.LocalAddr(), id[:8], address, id)
	buf := make([]byte, 2048)
	for range 3 {
		if _, err := conn.Write([]byte(msg)); err != nil {
			return false
		}
		conn.SetReadDeadline(time.Now().Add(700 * time.Millisecond))
		if n, err := conn.Read(buf); err == nil && strings.HasPrefix(string(buf[:n]), "SIP/2.0 ") {
			return true
		} else if err != nil && ctx.Err() != nil {
			return false
		} else if err != nil {
			time.Sleep(200 * time.Millisecond) // refused at once: it may be restarting
		}
	}
	return false
}

// addressesOf are the IP addresses of hosts.
func addressesOf(ctx context.Context, hosts []string) (out []netip.Addr) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	for _, h := range hosts {
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", h)
		if err != nil {
			continue
		}
		for _, ip := range ips {
			if ip = ip.Unmap(); !ip.IsLoopback() && !ip.IsUnspecified() && !slices.Contains(out, ip) {
				out = append(out, ip)
			}
		}
	}
	slices.SortFunc(out, netip.Addr.Compare)
	return out
}

// Calls keeps up which servers calls can be passed on to, until ctx ends.
// api runs a command on the switch, sip is where the others are to send this
// server calls if not to the profile's own address, and changed is called
// when the others or the way to them changed.
func (m *Member) Calls(ctx context.Context, api func(string) (string, error), sip string, changed func()) {
	t := time.NewTicker(callsEvery)
	defer t.Stop()
	told := false
	for {
		if out, err := api("sofia status profile external"); err == nil {
			if err := m.publishSIP(out, sip); err != nil {
				log.Warnf("The other servers don't know where to send calls: %v", err)
			}
		}
		if peers, ok := m.callPeers(ctx); ok && models.SetCallPeers(peers) {
			var bad []string
			for name, p := range peers {
				if !p.Open {
					bad = append(bad, name)
				}
			}
			slices.Sort(bad)
			if len(bad) > 0 {
				log.Warnf("Calls can't be passed on to: %s", strings.Join(bad, ", "))
			} else if told {
				log.Info("Calls can be passed on to all other servers that run")
			}
			told = true
			if err := m.db.Model(&models.Server{}).Where("name = ? AND run = ?", m.name, m.run).
				Update("sip_problems", strings.Join(bad, "\n")).Error; err != nil {
				log.Warnf("Servers: %v", err)
			}
			changed()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// publishSIP puts where this server takes calls in its line.
func (m *Member) publishSIP(status, sip string) error {
	at, from := profileAddress(status)
	if at == "" {
		return nil // the profile isn't running; the others notice
	}
	hosts := from
	if sip != "" {
		host, port, err := net.SplitHostPort(sip)
		if err != nil {
			host = strings.Trim(sip, "[]")
			_, port, _ = net.SplitHostPort(at)
		}
		at = net.JoinHostPort(host, port)
		hosts = append(hosts, host)
	}
	if host, _, err := net.SplitHostPort(m.shared.address); err == nil && !slices.Contains(hosts, host) {
		hosts = append(hosts, host)
	}
	list := strings.Join(hosts, " ")
	return m.db.Model(&models.Server{}).Where("name = ? AND run = ? AND (sip <> ? OR sip_from <> ?)", m.name, m.run, at, list).
		Updates(map[string]any{"sip": at, "sip_from": list}).Error
}

// callPeers are the other servers that run, and whether calls get through to
// each. It's false when the database can't say: then what is known stays.
func (m *Member) callPeers(ctx context.Context) (map[string]models.CallPeer, bool) {
	var all []models.Server
	now, err := m.now(m.db)
	if err != nil || m.db.Where("address <> '' AND name <> ?", m.name).Find(&all).Error != nil {
		return nil, false
	}
	out := map[string]models.CallPeer{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i := range all {
		s := &all[i]
		if !live(s, now) {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			p := models.CallPeer{Address: s.SIP, From: addressesOf(ctx, strings.Fields(s.SIPFrom)), Open: s.SIP != "" && answersSIP(ctx, s.SIP)}
			mu.Lock()
			defer mu.Unlock()
			out[s.Name] = p
		}()
	}
	wg.Wait()
	return out, ctx.Err() == nil
}
