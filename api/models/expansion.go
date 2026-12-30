package models

import (
	"regexp"
	"strings"
)

// FreeSWITCH fills in ${name} in the text it is given, and runs an API
// command for ${name(args)} and ${name args}. Commands reach every call and
// tenant on the switch, so text people save must never contain one.

const expansionVar = `\$\{[A-Za-z0-9_.:\[\]-]+\}`

var (
	// A variable: its value, or part of it (${name:0:3}).
	plainExpansion = regexp.MustCompile(`^` + expansionVar)
	// The commands CallSign writes itself: where a phone is registered, the
	// date in a recording's path, and whether an extension is at its limit
	// of calls (LegVars), which only reads a count.
	ownExpansion = regexp.MustCompile(`^\$\{(?:sofia_contact\((?:[\w.+*#@/-]|` + expansionVar + `)+\)|strftime\([%\w/:.-]+\)|` +
		`cond\(\$\{limit_usage\(hash ` + extensionCallsRealm + ` \d+_\d+\)\} >= \d+ \? hangup USER_BUSY : set callsign_ring=1\)|` +
		`limit_usage\(hash ` + extensionCallsRealm + ` \d+_\d+\))\}`)
)

// SafeExpansion returns s with every ${...} that could run a command turned
// into %{...}, which FreeSWITCH leaves alone (it does the same to what
// callers send).
func SafeExpansion(s string) string {
	if !strings.Contains(s, "${") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if strings.HasPrefix(s[i:], "${") && !plainExpansion.MatchString(s[i:]) && !ownExpansion.MatchString(s[i:]) {
			b.WriteByte('%')
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// RunsCommand reports whether s has a ${...} that is anything but a variable.
func RunsCommand(s string) bool {
	for i := range s {
		if strings.HasPrefix(s[i:], "${") && !plainExpansion.MatchString(s[i:]) {
			return true
		}
	}
	return false
}
