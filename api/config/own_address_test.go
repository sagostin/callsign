package config

import "testing"

// Placeholders copied from .env.example aren't taken for real addresses.
func TestOwnAddress(t *testing.T) {
	for in, want := range map[string]string{
		"https://pbx.example.com": "", "wss://sip.Example.com:7443": "", "": "", "https://pbx.acme.com": "https://pbx.acme.com",
	} {
		t.Setenv("PUBLIC_URL", in)
		if got := Load().PublicURL; got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}
