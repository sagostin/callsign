package egress

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

func TestAddrAllowed(t *testing.T) {
	t.Cleanup(func() { SetAllowedCIDRs(nil) })
	blocked := []string{
		"127.0.0.1", "::1", "10.1.2.3", "172.16.5.5", "192.168.1.1",
		"169.254.169.254", "fd00:ec2::254", "100.64.0.1", "0.0.0.0", "::",
		"::ffff:127.0.0.1", "::ffff:10.0.0.1", "224.0.0.1", "255.255.255.255",
		"64:ff9b::a00:1", "2002:a00:1::1", "fe80::1",
	}
	for _, s := range blocked {
		if AddrAllowed(netip.MustParseAddr(s)) {
			t.Errorf("%s should be blocked", s)
		}
	}
	for _, s := range []string{"8.8.8.8", "1.1.1.1", "2606:4700:4700::1111"} {
		if !AddrAllowed(netip.MustParseAddr(s)) {
			t.Errorf("%s should be allowed", s)
		}
	}

	if err := SetAllowedCIDRs([]string{"10.20.0.0/16", "192.168.1.50", "nonsense"}); err == nil {
		t.Error("invalid entry should be reported")
	}
	if !AddrAllowed(netip.MustParseAddr("10.20.3.4")) || !AddrAllowed(netip.MustParseAddr("192.168.1.50")) {
		t.Error("allowed ranges should pass")
	}
	if AddrAllowed(netip.MustParseAddr("10.21.0.1")) || AddrAllowed(netip.MustParseAddr("192.168.1.51")) {
		t.Error("addresses outside the allowed ranges stay blocked")
	}
}

func TestCheckURL(t *testing.T) {
	for _, u := range []string{
		"http://127.0.0.1:8080/x", "https://localhost/x", "http://api.localhost/",
		"http://[::1]/", "http://169.254.169.254/latest/meta-data/",
		"ftp://example.com/", "file:///etc/passwd", "gopher://x", "http:///nohost", "",
	} {
		if err := CheckURL(u); err == nil {
			t.Errorf("%q should be refused", u)
		}
	}
	for _, u := range []string{"https://example.com/hook?x=${caller_id}", "http://8.8.8.8/"} {
		if err := CheckURL(u); err != nil {
			t.Errorf("%q should pass: %v", u, err)
		}
	}
}

// The client refuses to connect to a loopback server even when the URL
// passes CheckURL by name, and refuses a redirect to a blocked address.
func TestClientBlocksLoopback(t *testing.T) {
	t.Cleanup(func() { SetAllowedCIDRs(nil) })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()

	req, _ := http.NewRequest("GET", srv.URL, nil)
	if _, err := Do(req, 2*time.Second); !errors.Is(err, ErrBlocked) {
		t.Fatalf("direct loopback: want ErrBlocked, got %v", err)
	}

	// A hostname that resolves to a blocked address is caught at connect
	// time: the dial check sees the resolved address, not the name.
	for _, addr := range []string{"127.0.0.1:80", "[::1]:443", "169.254.169.254:80", "10.0.0.5:8080"} {
		if err := control("tcp", addr, nil); !errors.Is(err, ErrBlocked) {
			t.Errorf("dial to %s: want ErrBlocked, got %v", addr, err)
		}
	}
	if err := control("tcp", "93.184.216.34:443", nil); err != nil {
		t.Errorf("public address should dial: %v", err)
	}

	// Allowed explicitly: the request goes through.
	SetAllowedCIDRs([]string{"127.0.0.1/32"})
	req, _ = http.NewRequest("GET", srv.URL, nil)
	// CheckURL still refuses loopback literals only if not allowed; it is allowed now.
	resp, err := Do(req, 2*time.Second)
	if err != nil {
		t.Fatalf("allowed loopback should connect: %v", err)
	}
	resp.Body.Close()

	// Redirect from an allowed server to a blocked address is refused.
	SetAllowedCIDRs([]string{"127.0.0.1/32"})
	redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
	}))
	defer redir.Close()
	req, _ = http.NewRequest("GET", redir.URL, nil)
	if _, err := Do(req, 2*time.Second); !errors.Is(err, ErrBlocked) {
		t.Fatalf("redirect to metadata: want ErrBlocked, got %v", err)
	}
}
