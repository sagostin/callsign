package models

import (
	"fmt"
	"net/netip"
	"strings"
)

// The addresses an extension's phones may sign in and call from: its own,
// else its profile's, else any. They are kept as a list of addresses and
// ranges separated by ", ", or AnyAddress for an extension that isn't held to
// its profile's. The portal and apps have sign-ins of their own, which this
// doesn't cover: they come through the website's proxy, from anywhere.

// AnyAddress lets an extension's phones in from everywhere.
const AnyAddress = "any"

const maxAllowedAddresses = 50

// CleanAllowedAddresses checks a list as typed and returns it as it's kept.
func CleanAllowedAddresses(list string) (string, error) {
	var out []string
	seen := map[string]bool{}
	for _, s := range strings.FieldsFunc(list, func(r rune) bool { return strings.ContainsRune(",; \t\r\n", r) }) {
		if strings.EqualFold(s, AnyAddress) {
			return AnyAddress, nil
		}
		p, err := addressRange(s)
		if err != nil {
			return "", err
		}
		if p.Bits() == 0 {
			return AnyAddress, nil
		}
		s = p.String()
		if p.IsSingleIP() {
			s = p.Addr().String()
		}
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	if len(out) > maxAllowedAddresses {
		return "", fmt.Errorf("an extension can have up to %d allowed addresses; use ranges, such as 203.0.113.0/24", maxAllowedAddresses)
	}
	return strings.Join(out, ", "), nil
}

func addressRange(s string) (netip.Prefix, error) {
	if a, err := netip.ParseAddr(s); err == nil && a.Zone() == "" {
		a = a.Unmap()
		return netip.PrefixFrom(a, a.BitLen()), nil
	}
	if p, err := netip.ParsePrefix(s); err == nil && !p.Addr().Is4In6() {
		return p.Masked(), nil
	}
	return netip.Prefix{}, fmt.Errorf("%q isn't an IP address or a range, such as 203.0.113.7 or 203.0.113.0/24", s)
}

func allowedRanges(list string) []netip.Prefix {
	var out []netip.Prefix
	for _, s := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ' ' }) {
		if p, err := addressRange(s); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// AddressACL is a list as FreeSWITCH's auth-acl reads it: ranges separated
// by commas. Empty when any address will do.
func AddressACL(list string) string {
	var out []string
	for _, p := range allowedRanges(list) {
		out = append(out, p.String())
	}
	return strings.Join(out, ",")
}

// AddressAllowed reports whether a phone at ip may use an extension with
// this list.
func AddressAllowed(list, ip string) bool {
	ranges := allowedRanges(list)
	if len(ranges) == 0 {
		return true
	}
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	for _, p := range ranges {
		if p.Contains(a.Unmap()) {
			return true
		}
	}
	return false
}
