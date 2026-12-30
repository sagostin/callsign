// Package apikeys makes and checks the tokens of API keys (models.APIKey).
//
// A token is "csk_<8 hex>_<43 base62>": the first part (the prefix) finds
// the key, and the whole token's SHA-256 is compared with the stored hash.
package apikeys

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"math/big"
	"net"
	"os"
	"sort"
	"strings"
)

// TokenPrefix starts every API key token.
const TokenPrefix = "csk_"

// Scope is one thing a key may do.
type Scope struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Help  string `json:"help"`
}

// Scopes are the scopes keys can have today; more come with more of the
// public API.
var Scopes = []Scope{
	{Key: "faxes:send", Label: "Send faxes", Help: "Send faxes from the tenant's fax boxes and cancel them."},
	{Key: "faxes:read", Label: "Read faxes", Help: "List fax boxes, and read sent and received faxes and their documents."},
	{Key: "extensions:read", Label: "Read extensions", Help: "List extensions and read their name, tags, class of service, do not disturb and forwarding."},
	{Key: "extensions:rename", Label: "Rename extensions", Help: "Change an extension's directory and caller ID name, and nothing else."},
	{Key: "extensions:state", Label: "Change extension state", Help: "Turn do not disturb and forwarding off, and change an extension's class of service (the calls it may make)."},
	{Key: "voicemail:manage", Label: "Manage voicemail", Help: "Read a mailbox's status, delete all its messages, set or clear its PIN and reset its greeting."},
	{Key: "voicemail:read", Label: "Read voicemail", Help: "Download voicemail recordings (the audio link in voicemail.received events) and read their transcripts."},
	{Key: "recordings:read", Label: "Read call recordings", Help: "Download call recordings and read their transcripts (the recording_id in recording.transcribed events)."},
	{Key: "schedules:read", Label: "Read scheduled calls", Help: "List an extension's wake-up, reminder and check-in calls and how they went."},
	{Key: "schedules:write", Label: "Set scheduled calls", Help: "Set and cancel wake-up, reminder and check-in calls for the tenant's extensions."},
	{Key: "calls:originate", Label: "Place calls", Help: "Ring an extension and connect it to another extension (or, if allowed, a number), or play it a message. The extension's call permissions still apply."},
	{Key: "calls:record", Label: "Record calls", Help: "Start and stop recording a call while it's going on. Automatic recordings can't be stopped."},
	{Key: "transcripts:write", Label: "Ask for transcripts", Help: "Ask for a voicemail message or call recording to be transcribed by the system's speech provider."},
	{Key: "messages:read", Label: "Read texts", Help: "List the tenant's texting threads, and read their texts and attachments. Not with extension or fax box limits."},
	{Key: "messages:send", Label: "Send texts", Help: "Send texts from the tenant's texting numbers, and resolve, reopen or assign threads. Not with extension or fax box limits."},
	{Key: "events:read", Label: "Read event feeds", Help: "Read the tenant's pull subscriptions by polling or as a stream, instead of having events sent to a webhook. Not with extension or fax box limits."},
}

// KnownScope reports whether s is a scope keys can have.
func KnownScope(s string) bool {
	for _, sc := range Scopes {
		if sc.Key == s {
			return true
		}
	}
	return false
}

// NormalizeScopes checks and sorts a scope list.
func NormalizeScopes(in []string) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		if !KnownScope(s) {
			return nil, fmt.Errorf("%q isn't a scope", s)
		}
		seen[s] = true
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("Choose what the key may do")
	}
	sort.Strings(out)
	return out, nil
}

const base62 = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// New makes a token. It returns the token (shown once), its prefix and
// its hash.
func New() (token, prefix, hash string, err error) {
	p := make([]byte, 4)
	if _, err = rand.Read(p); err != nil {
		return
	}
	var b strings.Builder
	max := big.NewInt(int64(len(base62)))
	for i := 0; i < 43; i++ { // 43 base62 digits: about 256 bits
		n, e := rand.Int(rand.Reader, max)
		if e != nil {
			return "", "", "", e
		}
		b.WriteByte(base62[n.Int64()])
	}
	prefix = TokenPrefix + hex.EncodeToString(p)
	token = prefix + "_" + b.String()
	return token, prefix, Hash(token), nil
}

// Hash is a token's stored hash.
func Hash(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

// Parse returns a token's prefix, or "" when it isn't an API key token.
func Parse(token string) string {
	if !strings.HasPrefix(token, TokenPrefix) {
		return ""
	}
	i := strings.Index(token[len(TokenPrefix):], "_")
	if i != 8 || len(token) < len(TokenPrefix)+9+20 {
		return ""
	}
	return token[:len(TokenPrefix)+8]
}

// Matches compares a token with a stored hash in constant time.
func Matches(token, hash string) bool {
	return subtle.ConstantTimeCompare([]byte(Hash(token)), []byte(hash)) == 1
}

// NormalizeIPs checks an allowed-address list: addresses or CIDRs.
func NormalizeIPs(in []string) ([]string, error) {
	var out []string
	for _, raw := range in {
		for _, s := range strings.FieldsFunc(raw, func(c rune) bool { return c == ',' || c == '\n' || c == ' ' }) {
			if ip := net.ParseIP(s); ip != nil {
				out = append(out, ip.String())
				continue
			}
			if _, n, err := net.ParseCIDR(s); err == nil {
				out = append(out, n.String())
				continue
			}
			return nil, fmt.Errorf("%q isn't an IP address or range", s)
		}
	}
	return out, nil
}

// IPAllowed reports whether ip is on the list (an empty list allows any).
func IPAllowed(ip string, allowed []string) bool {
	if len(allowed) == 0 {
		return true
	}
	addr := net.ParseIP(ip)
	if addr == nil {
		return false
	}
	for _, a := range allowed {
		if strings.Contains(a, "/") {
			if _, n, err := net.ParseCIDR(a); err == nil && n.Contains(addr) {
				return true
			}
		} else if other := net.ParseIP(a); other != nil && other.Equal(addr) {
			return true
		}
	}
	return false
}

// TrustedProxies are the reverse proxies whose X-Forwarded-For is believed:
// TRUSTED_PROXIES (addresses or CIDRs), "none", or, when it's empty, one on
// this server, as the bundled one is.
func TrustedProxies() ([]string, error) {
	switch v := strings.TrimSpace(os.Getenv("TRUSTED_PROXIES")); v {
	case "":
		return []string{"127.0.0.0/8", "::1"}, nil
	case "none":
		return nil, nil
	default:
		return NormalizeIPs([]string{v})
	}
}

// ClientIP is the caller's address: the connection's, or, when that is a
// trusted proxy, the nearest untrusted address in X-Forwarded-For. An
// untrusted caller can't choose its address by sending the header.
func ClientIP(peer, forwardedFor string) string {
	trusted, _ := TrustedProxies()
	if len(trusted) == 0 || !IPAllowed(peer, trusted) || forwardedFor == "" {
		return peer
	}
	hops := strings.Split(forwardedFor, ",")
	for i := len(hops) - 1; i >= 0; i-- {
		h := strings.TrimSpace(hops[i])
		if net.ParseIP(h) == nil {
			return peer
		}
		if !IPAllowed(h, trusted) {
			return h
		}
	}
	return peer
}
