package models

import (
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
)

// Calls between servers that share the load. A carrier's call that arrives at
// another server than its tenant's is passed on there, and a tenant's call can
// go out by a trunk that is signed in from another server. Both are SIP calls
// between the servers' external profiles. What lets them in is a pass, signed
// with a key made from the secrets all servers have: the address alone isn't
// trusted with calls that cost money.

// PassHeader carries the pass, and PassHiddenHeader that the caller hides
// their number.
const (
	PassHeader       = "X-CallSign-Pass"
	PassHiddenHeader = "X-CallSign-Hidden"
	// PassVar and PassHiddenVar are the variables the switch has them in.
	PassVar       = "sip_h_" + PassHeader
	PassHiddenVar = "sip_h_" + PassHiddenHeader
)

// passLasts is how long a pass is good for. A call can ring on one trunk
// before it goes on to the next.
const passLasts = 5 * time.Minute

// CallPass is what a server lets another one do with a call.
type CallPass struct {
	// Out: send it out by Trunk. Otherwise it came from outside, by Trunk if
	// that is known, and is for a tenant there.
	Out    bool   `json:"o,omitempty"`
	Number string `json:"n"`
	Trunk  string `json:"t,omitempty"`
	To     string `json:"s"` // the server it is for
	At     int64  `json:"a"`
}

// callPeer is another server that runs and that calls get through to.
type callPeer struct {
	address string // host:port of its external SIP profile
	from    []netip.Addr
}

var peerCalls struct {
	sync.RWMutex
	key   []byte
	peers map[string]callPeer
}

// SignCalls sets the key for calls between servers.
func SignCalls(key, salt string) error {
	k, err := hkdf.Key(sha256.New, []byte(key), []byte(salt), "callsign calls between servers", 32)
	if err != nil {
		return err
	}
	peerCalls.Lock()
	defer peerCalls.Unlock()
	peerCalls.key = k
	return nil
}

// CallPeer is one entry for SetCallPeers.
type CallPeer struct {
	Address string
	From    []netip.Addr // where its calls come from
	Open    bool         // calls get through to it
}

// SetCallPeers says which other servers run, and reports whether that changed.
func SetCallPeers(peers map[string]CallPeer) (changed bool) {
	next := map[string]callPeer{}
	for name, p := range peers {
		c := callPeer{from: p.From}
		if p.Open {
			c.address = p.Address
		}
		next[name] = c
	}
	peerCalls.Lock()
	defer peerCalls.Unlock()
	changed = len(next) != len(peerCalls.peers)
	for name, p := range next {
		was, ok := peerCalls.peers[name]
		changed = changed || !ok || was.address != p.address || !slices.Equal(was.from, p.from)
	}
	peerCalls.peers = next
	return changed
}

// CallPeerAddresses are where the other servers' calls come from.
func CallPeerAddresses() (out []netip.Addr) {
	peerCalls.RLock()
	defer peerCalls.RUnlock()
	for _, p := range peerCalls.peers {
		for _, a := range p.from {
			if !slices.Contains(out, a) {
				out = append(out, a)
			}
		}
	}
	return out
}

func signPass(key []byte, body string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(body))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func encodePass(key []byte, p CallPass) string {
	b, _ := json.Marshal(p)
	body := base64.RawURLEncoding.EncodeToString(b)
	return body + "." + signPass(key, body)
}

// passLeg is the leg that takes a call to the server p names, without the
// brackets of its variables. false: it can't be reached.
func passLeg(p CallPass) (vars, target string, ok bool) {
	peerCalls.RLock()
	peer, key := peerCalls.peers[p.To], peerCalls.key
	peerCalls.RUnlock()
	if peer.address == "" || key == nil {
		return "", "", false
	}
	p.At = time.Now().Unix()
	return PassVar + "=" + encodePass(key, p), "sofia/external/" + p.Number + "@" + peer.address, true
}

var errPass = errors.New("the pass from another server isn't valid")

// ReadPass checks the pass a call came with, for number.
func ReadPass(pass, number string) (p CallPass, err error) {
	peerCalls.RLock()
	key := peerCalls.key
	peerCalls.RUnlock()
	body, sig, ok := strings.Cut(pass, ".")
	if !ok || key == nil || !hmac.Equal([]byte(sig), []byte(signPass(key, body))) {
		return p, errPass
	}
	b, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil || json.Unmarshal(b, &p) != nil {
		return CallPass{}, errPass
	}
	if age := time.Since(time.Unix(p.At, 0)); p.To != thisServer || p.Number != number || age > passLasts || age < -passLasts {
		return CallPass{}, errPass
	}
	return p, nil
}

// PassIn is the leg that passes a call from outside on to the server its
// tenant is on, false when that can't be reached.
func PassIn(server, number, trunk string) (string, bool) {
	vars, target, ok := passLeg(CallPass{To: server, Number: number, Trunk: trunk})
	return "[process_cdr=false," + vars + "]" + target, ok
}

// elsewhere is the server that signs in to the trunk, "" when this one can
// use it itself.
func (g *Gateway) elsewhere() string {
	if thisServer == "" || g.ByTenant || !g.Register || g.Server == thisServer {
		return ""
	}
	return g.Server
}

// noWay fails at once, so that the next trunk is tried.
const noWay = "error/NORMAL_TEMPORARY_FAILURE"

// Leg calls number through the gateway, by the server that is signed in to it.
func (g *Gateway) Leg(number string) string {
	at := g.elsewhere()
	if at == "" {
		return "sofia/gateway/" + g.GatewayName + "/" + number
	}
	vars, target, ok := passLeg(CallPass{Out: true, To: at, Number: number, Trunk: g.GatewayName})
	if !ok {
		return noWay
	}
	return "[" + vars + "]" + target
}

// UsableTrunks narrows a query to the trunks this server's calls can go out
// by: its own (LiveTrunks), and those another one signs in to. One whose
// server can't be reached is among them, and fails at once (Leg): a route goes
// on to its next trunk.
func UsableTrunks(db *gorm.DB) *gorm.DB {
	if thisServer == "" {
		return LiveTrunks(db)
	}
	fresh := db.Session(&gorm.Session{NewDB: true})
	return db.Where(fresh.Where("id IN (?)", LiveTrunks(fresh.Model(&Gateway{}).Select("id"))).
		Or("enabled = ? AND by_tenant = ? AND register = ?", true, false, true))
}
