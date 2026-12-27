package models

import "testing"

func TestCheckRingTone(t *testing.T) {
	for name, ok := range map[string]bool{
		"": true, "sales": true, "Bellcore-dr3": true, "3": true,
		"two words": false, "a;b": false, "${x}": false, "a\nb": false,
		"alert-autoanswer": false, "Ring-Answer": false, "Paging": false, "intercom": false,
	} {
		if err := CheckRingTone(name); (err == nil) != ok {
			t.Errorf("%q: %v", name, err)
		}
		if h := AlertInfoHeader(name); (h != "") != (ok && name != "") {
			t.Errorf("%q: header %q", name, h)
		}
	}
}
