package models

import (
	"strings"
	"testing"
)

func TestBridgeDialString(t *testing.T) {
	b := Bridge{Name: "Door", Extension: "650", Address: " sip:door@sip.example.com:5070 "}
	if err := b.Clean(); err != nil {
		t.Fatal(err)
	}
	if got := b.DialString(); got != "[leg_timeout=30]sofia/external/door@sip.example.com:5070" {
		t.Errorf("one address: %s", got)
	}
	b.BackupAddress, b.Transport, b.RingSeconds = "100@192.0.2.7", "tcp", 10
	if got := b.DialString(); got != "[leg_timeout=10]sofia/external/door@sip.example.com:5070;transport=tcp|[leg_timeout=10]sofia/external/100@192.0.2.7;transport=tcp" {
		t.Errorf("with a backup: %s", got)
	}
}

func TestBridgeClean(t *testing.T) {
	good := Bridge{Name: "Door", Extension: "650", Address: "door@sip.example.com"}
	for name, change := range map[string]func(*Bridge){
		"no name":             func(b *Bridge) { b.Name = " " },
		"no extension":        func(b *Bridge) { b.Extension = "" },
		"extension 911":       func(b *Bridge) { b.Extension = "911" },
		"feature code":        func(b *Bridge) { b.Extension = "*65" },
		"host only":           func(b *Bridge) { b.Address = "sip.example.com" },
		"second dial string":  func(b *Bridge) { b.Address = "a@b.com,sofia/gateway/carrier/1900" },
		"failover smuggled":   func(b *Bridge) { b.Address = "a@b.com|loopback/1" },
		"variable":            func(b *Bridge) { b.Address = "${api}@b.com" },
		"options":             func(b *Bridge) { b.Address = "a@b.com;transport=tls" },
		"leg variables":       func(b *Bridge) { b.BackupAddress = "[x=1]a@b.com" },
		"port out of range":   func(b *Bridge) { b.Address = "a@b.com:70000" },
		"unknown transport":   func(b *Bridge) { b.Transport = "tls" },
		"rings for too long":  func(b *Bridge) { b.RingSeconds = 600 },
		"a quote and new tag": func(b *Bridge) { b.Address = `a"/><x@b.com` },
	} {
		b := good
		change(&b)
		if b.Clean() == nil {
			t.Errorf("%s: should be refused", name)
		}
		if b.DialString() != "" {
			t.Errorf("%s: a row saved before the checks would still dial %s", name, b.DialString())
		}
	}
}

// A bridge is a destination like any other, within its tenant.
func TestBridgeAsDestination(t *testing.T) {
	db := numbersDB(t)
	mustCreate(t, db, &Bridge{TenantID: tid(1), Name: "Door", Extension: "650", Address: "door@sip.example.com", Enabled: true})
	if a, ok := ResolveDestination(db, 1, "one.test", DestBridge, "650"); !ok || a.Data != "650 XML one.test" {
		t.Errorf("resolves to %+v %v", a, ok)
	}
	if _, ok := ResolveDestination(db, 2, "two.test", DestBridge, "650"); ok {
		t.Error("another tenant can use it")
	}
	if err := ValidateDestination(db, 1, DestBridge, "651"); err == nil || !strings.Contains(err.Error(), "Bridge 651") {
		t.Errorf("a bridge that doesn't exist: %v", err)
	}
	wantOne(t, conflicts(t, db, 1, LiteralCandidate(NumberKindExtension, 0, "650")), NumberKindBridge, "650", "Bridge")
}
