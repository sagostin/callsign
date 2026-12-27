package models

import "testing"

func TestCallerNameText(t *testing.T) {
	for in, want := range map[string]string{
		"Sales: ": "Sales - ", "Sales:Bob": "Sales - Bob", "A/B ": "A-B ", "[Sales] ": "[Sales] ",
		`"Bob" <1>; x`: "'Bob' (1), x", "Zoë": "Zoë", "": "",
	} {
		if got := CallerNameText(in); got != want {
			t.Errorf("%q became %q, want %q", in, got, want)
		}
	}
}
