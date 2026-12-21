package email

import (
	"bufio"
	"net"
	"strings"
	"testing"
)

func TestTenantConfig(t *testing.T) {
	off := TenantConfig(`{"smtp_override":false,"smtp_host":"mail.t1.test","smtp_from_email":"vm@t1.test"}`)
	if off.Enabled {
		t.Fatal("enabled without SMTP override")
	}
	on := TenantConfig(`{"smtp_override":true,"smtp_host":"mail.t1.test","smtp_username":"vm@t1.test","smtp_encryption":"SSL"}`)
	if !on.Enabled || on.FromAddress != "vm@t1.test" || on.SMTPPort != "465" || on.Encryption != "ssl" {
		t.Fatalf("got %+v; want enabled, from = username, port 465 for ssl", on)
	}
	if TenantConfig(`{"smtp_override":true,"smtp_host":"mail.t1.test"}`).Enabled {
		t.Fatal("enabled without any sender address")
	}
	if TenantConfig("not json").Enabled || TenantConfig("").Enabled {
		t.Fatal("bad settings JSON must not enable SMTP")
	}
}

func TestForTenantPrefersGlobal(t *testing.T) {
	tenantOn := `{"smtp_override":true,"smtp_host":"mail.t1.test","smtp_from_email":"vm@t1.test"}`
	global := New(&Config{SMTPHost: "mail.global.test", FromAddress: "pbx@global.test", Enabled: true})
	if got := global.ForTenant(tenantOn); got != global {
		t.Fatal("global configured: want global")
	}
	unset := New(&Config{})
	if got := unset.ForTenant(tenantOn); got == nil || got.Source() != "mail.t1.test" {
		t.Fatalf("global unset, tenant on: want tenant server, got %v", got.Source())
	}
	if got := unset.ForTenant(`{"smtp_override":false,"smtp_host":"mail.t1.test","smtp_from_email":"vm@t1.test"}`); got != nil {
		t.Fatal("global unset, tenant off: want no mail")
	}
	var none *Service
	if got := none.ForTenant(tenantOn); got == nil || got.Source() != "mail.t1.test" {
		t.Fatal("nil global service must still fall back to the tenant")
	}
}

// fakeSMTP is a plain SMTP server; starttls says whether it advertises it.
func fakeSMTP(t *testing.T, starttls bool) (addr string, got chan string) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	got = make(chan string, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		r := bufio.NewReader(c)
		w := func(s string) { c.Write([]byte(s + "\r\n")) }
		w("220 fake")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			cmd := strings.ToUpper(strings.TrimSpace(line))
			switch {
			case strings.HasPrefix(cmd, "EHLO"):
				if starttls {
					w("250-fake")
					w("250 STARTTLS")
				} else {
					w("250 fake")
				}
			case cmd == "DATA":
				w("354 go")
				var b strings.Builder
				for {
					l, _ := r.ReadString('\n')
					if strings.TrimRight(l, "\r\n") == "." {
						break
					}
					b.WriteString(l)
				}
				got <- b.String()
				w("250 ok")
			case cmd == "QUIT":
				w("221 bye")
				return
			default:
				w("250 ok")
			}
		}
	}()
	return l.Addr().String(), got
}

func cfgFor(addr, enc string) *Config {
	host, port, _ := net.SplitHostPort(addr)
	return &Config{SMTPHost: host, SMTPPort: port, FromAddress: "vm@t1.test", FromName: "PBX", Encryption: enc, Enabled: true}
}

func TestDeliverEncryptionModes(t *testing.T) {
	addr, got := fakeSMTP(t, false)
	if err := New(cfgFor(addr, "none")).SendTest("u@t1.test"); err != nil {
		t.Fatalf("none: %v", err)
	}
	if msg := <-got; !strings.Contains(msg, "Subject: CallSign SMTP Test") {
		t.Fatalf("message not delivered as expected: %q", msg)
	}

	addr, _ = fakeSMTP(t, false)
	if err := New(cfgFor(addr, "tls")).SendTest("u@t1.test"); err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("tls against a server without STARTTLS must fail, got %v", err)
	}

	addr, _ = fakeSMTP(t, false)
	if err := New(cfgFor(addr, "ssl")).SendTest("u@t1.test"); err == nil {
		t.Fatal("ssl against a plain server must fail")
	}
}
