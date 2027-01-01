package models

import (
	"strings"
	"testing"
)

func TestAllowedAddresses(t *testing.T) {
	for in, want := range map[string]string{
		"": "", " ,\n": "",
		"203.0.113.7":                    "203.0.113.7",
		"203.0.113.7/32\n203.0.113.7":    "203.0.113.7",
		"203.0.113.9/24; 2001:db8::1/32": "203.0.113.0/24, 2001:db8::/32",
		"::ffff:203.0.113.7":             "203.0.113.7",
		"203.0.113.7, ANY":               "any",
		"0.0.0.0/0":                      "any",
	} {
		if got, err := CleanAllowedAddresses(in); got != want || err != nil {
			t.Errorf("%q: %q %v, want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"office", "203.0.113", "203.0.113.0/33", "fe80::1%eth0", strings.Repeat("x", 9),
		"1.0.0.1" + func() (s string) {
			for i := 0; i < 50; i++ {
				s += ",2.0.0." + string(rune('0'+i/10)) + string(rune('0'+i%10)) + "/32"
			}
			return
		}()} {
		if got, err := CleanAllowedAddresses(in); err == nil {
			t.Errorf("%q passed as %q", in, got)
		}
	}
	list := "203.0.113.7, 198.51.100.0/24, 2001:db8::/32"
	if got := AddressACL(list); got != "203.0.113.7/32,198.51.100.0/24,2001:db8::/32" {
		t.Error(got)
	}
	if AddressACL("any") != "" || AddressACL("") != "" {
		t.Error("any address has an ACL")
	}
	for ip, want := range map[string]bool{"203.0.113.7": true, "::ffff:203.0.113.7": true, "203.0.113.8": false, "198.51.100.200": true, "2001:db8::5": true, "": false} {
		if AddressAllowed(list, ip) != want {
			t.Errorf("%q: want %v", ip, want)
		}
	}
	if !AddressAllowed("any", "9.9.9.9") || !AddressAllowed("", "9.9.9.9") {
		t.Error("no list refuses an address")
	}
}
