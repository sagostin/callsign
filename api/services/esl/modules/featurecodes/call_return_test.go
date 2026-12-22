package featurecodes

import "testing"

// *69 and *67 only ever dial phone numbers and extensions: a caller ID
// spoofed as a feature code must not run as one on the callee's line.
func TestDialableNumber(t *testing.T) {
	for n, want := range map[string]bool{
		"1001": true, "4155550100": true, "+442071234567": true,
		"*7212345": false, "anonymous": false, "": false, "1": false,
		"1001@evil": false, "+": false, "12345678901234567": false,
	} {
		if dialableNumber.MatchString(n) != want {
			t.Errorf("%q: want %v", n, want)
		}
	}
}
