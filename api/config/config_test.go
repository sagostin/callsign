package config

import (
	"strings"
	"testing"
)

func TestValidateRequiresSecrets(t *testing.T) {
	good := Config{
		JWTSecret:        strings.Repeat("j", 32),
		FreeSwitchAPIKey: strings.Repeat("f", 16),
		InternalAPIKey:   strings.Repeat("i", 16),
	}
	if err := good.Validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	for name, mutate := range map[string]func(*Config){
		"empty JWT":       func(c *Config) { c.JWTSecret = "" },
		"short JWT":       func(c *Config) { c.JWTSecret = "short" },
		"no FS key":       func(c *Config) { c.FreeSwitchAPIKey = "" },
		"no internal key": func(c *Config) { c.InternalAPIKey = "" },
		"wildcard CORS":   func(c *Config) { c.CORSOrigins = []string{"*"} },
	} {
		c := good
		mutate(&c)
		if c.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestSplitList(t *testing.T) {
	got := splitList(" https://a.example , https://b.example,,")
	if len(got) != 2 || got[0] != "https://a.example" || got[1] != "https://b.example" {
		t.Fatalf("got %q", got)
	}
}
