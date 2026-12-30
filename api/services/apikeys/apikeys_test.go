package apikeys

import (
	"strings"
	"testing"
)

func TestTokens(t *testing.T) {
	tok, prefix, hash, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(tok, prefix+"_") || len(prefix) != 12 || len(tok) != 12+1+43 {
		t.Fatalf("token %q prefix %q", tok, prefix)
	}
	if Parse(tok) != prefix || !Matches(tok, hash) || Matches(tok+"x", hash) {
		t.Fatal("parse or match")
	}
	for _, bad := range []string{"", "eyJhbGciOi.jwt.token", "csk_short", "csk_12345678", "csk_1234567_" + strings.Repeat("a", 43)} {
		if Parse(bad) != "" {
			t.Fatalf("%q parsed", bad)
		}
	}
	other, _, _, _ := New()
	if other == tok {
		t.Fatal("two tokens alike")
	}
}

func TestScopesAndIPs(t *testing.T) {
	s, err := NormalizeScopes([]string{"faxes:send", " faxes:read", "faxes:send"})
	if err != nil || strings.Join(s, ",") != "faxes:read,faxes:send" {
		t.Fatalf("%v %v", s, err)
	}
	if _, err := NormalizeScopes([]string{"admin"}); err == nil {
		t.Fatal("unknown scope accepted")
	}
	if _, err := NormalizeScopes(nil); err == nil {
		t.Fatal("no scopes accepted")
	}

	ips, err := NormalizeIPs([]string{"203.0.113.5, 10.0.0.0/8\n2001:db8::/32"})
	if err != nil || len(ips) != 3 {
		t.Fatalf("%v %v", ips, err)
	}
	if _, err := NormalizeIPs([]string{"10.0.0.0/33"}); err == nil {
		t.Fatal("bad range accepted")
	}
	for ip, want := range map[string]bool{"203.0.113.5": true, "10.2.3.4": true, "2001:db8::1": true, "203.0.113.6": false, "junk": false} {
		if IPAllowed(ip, ips) != want {
			t.Fatalf("%s allowed = %v", ip, !want)
		}
	}
	if !IPAllowed("198.51.100.1", nil) {
		t.Fatal("an empty list allows any address")
	}
}

func TestClientIP(t *testing.T) {
	t.Setenv("TRUSTED_PROXIES", "")
	if ClientIP("10.0.0.2", "1.2.3.4") != "10.0.0.2" {
		t.Fatal("trusted the header with no proxies set")
	}
	if ClientIP("127.0.0.1", "1.2.3.4") != "1.2.3.4" || ClientIP("::1", "1.2.3.4") != "1.2.3.4" {
		t.Fatal("a proxy on this server isn't trusted")
	}
	t.Setenv("TRUSTED_PROXIES", "none")
	if ClientIP("127.0.0.1", "1.2.3.4") != "127.0.0.1" {
		t.Fatal("none trusted one")
	}
	t.Setenv("TRUSTED_PROXIES", "10.0.0.0/8")
	cases := map[[2]string]string{
		{"10.0.0.2", "1.2.3.4"}:            "1.2.3.4",
		{"10.0.0.2", "9.9.9.9, 1.2.3.4"}:   "1.2.3.4", // the client can't choose by adding hops
		{"10.0.0.2", "1.2.3.4, 10.0.0.7"}:  "1.2.3.4",
		{"198.51.100.9", "1.2.3.4"}:        "198.51.100.9", // not from a proxy
		{"10.0.0.2", ""}:                   "10.0.0.2",
		{"10.0.0.2", "not-an-ip, 1.2.3.4"}: "1.2.3.4",
		{"10.0.0.2", "1.2.3.4, not-an-ip"}: "10.0.0.2",
	}
	for in, want := range cases {
		if got := ClientIP(in[0], in[1]); got != want {
			t.Fatalf("%v: %s, want %s", in, got, want)
		}
	}
}
