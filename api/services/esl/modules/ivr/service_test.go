package ivr

import (
	"testing"

	"callsign/models"
)

func TestNextNodeIDFallbacks(t *testing.T) {
	conns := map[string]string{
		"menu:match":   "afterMatch",
		"menu:opt_2":   "hours",
		"tc:nomatch":   "closed",
		"play:next":    "menu",
		"legacy:":      "x",
		"menu:timeout": "vm",
	}
	cases := []struct{ node, output, want string }{
		{"menu", "opt_2", "hours"},      // its own port
		{"menu", "opt_3", "afterMatch"}, // unconnected key follows match
		{"tc", "holiday", "closed"},     // holiday follows nomatch
		{"play", "next", "menu"},
		{"legacy", "next", "x"},
		{"menu", "invalid", ""},
	}
	for _, c := range cases {
		got, ok := nextNodeID(conns, c.node, c.output)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("%s:%s → %q %v, want %q", c.node, c.output, got, ok, c.want)
		}
	}
}

func TestRouteGatherInputWithoutDestinations(t *testing.T) {
	s := New()
	opts := []models.IVRGatherOption{{Digits: "1"}, {Digits: "22"}}
	cases := []struct {
		opts    []models.IVRGatherOption
		pattern string
		digits  string
		port    string
		handled bool
	}{
		{opts, "", "1", "opt_1", true},
		{opts, "", "22", "opt_22", true},
		{opts, "", "3", "", false}, // not an option: invalid
		{nil, "", "7", "match", true},
		{nil, "^[1-5]$", "7", "", false},
		{nil, "^[1-5]$", "4", "match", true},
	}
	for _, c := range cases {
		port, handled := s.routeGatherInput(nil, c.opts, false, c.pattern, c.digits)
		if port != c.port || handled != c.handled {
			t.Errorf("%q: %q %v, want %q %v", c.digits, port, handled, c.port, c.handled)
		}
	}
}

func TestConditionHelpers(t *testing.T) {
	if varRef("caller_input") != "${caller_input}" || varRef("${a}-${b}") != "${a}-${b}" || varRef("1234") != "1234" {
		t.Error("varRef")
	}
	if !evaluateCondition("9123", "regex", "^9") || evaluateCondition("123", "regex", "^9") || evaluateCondition("x", "regex", "([") {
		t.Error("regex operator")
	}
	if !evaluateCondition("", "is_empty", "") || !evaluateCondition("10", ">", "9") {
		t.Error("operators")
	}
}
