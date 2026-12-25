package totp

import (
	"encoding/base32"
	"strings"
	"testing"
	"time"
)

// RFC 6238 appendix B: the SHA-1 secret is the ASCII "12345678901234567890"
// and the codes are 8 digits.
func TestRFC6238Vectors(t *testing.T) {
	key := []byte("12345678901234567890")
	for _, v := range []struct {
		unix int64
		code string
	}{
		{59, "94287082"},
		{1111111109, "07081804"},
		{1111111111, "14050471"},
		{1234567890, "89005924"},
		{2000000000, "69279037"},
		{20000000000, "65353130"},
	} {
		if got := hotp(key, v.unix/Period, 8); got != v.code {
			t.Errorf("T=%d: %s, want %s", v.unix, got, v.code)
		}
	}
	// And 6 digits, as apps show it, through the base32 secret.
	secret := base32.StdEncoding.EncodeToString(key)
	if c, _ := Code(secret, 59/Period); c != "287082" {
		t.Fatalf("6-digit code: %s", c)
	}
}

func TestVerify(t *testing.T) {
	secret := NewSecret()
	if len(secret) != 32 || strings.Contains(secret, "=") {
		t.Fatalf("secret %q", secret)
	}
	now := time.Unix(1_800_000_000, 0)
	cur := Step(now)
	code, _ := Code(secret, cur)

	step, ok := Verify(secret, code, now, 0)
	if !ok || step != cur {
		t.Fatal("the current code was refused")
	}
	// Once used, it's refused (last = its step).
	if _, ok := Verify(secret, code, now, step); ok {
		t.Fatal("a used code was accepted again")
	}
	// One step either side passes; two don't.
	prev, _ := Code(secret, cur-1)
	next, _ := Code(secret, cur+1)
	old, _ := Code(secret, cur-2)
	if _, ok := Verify(secret, prev, now, 0); !ok {
		t.Error("the previous step's code was refused")
	}
	if _, ok := Verify(secret, next, now, 0); !ok {
		t.Error("the next step's code was refused")
	}
	if _, ok := Verify(secret, old, now, 0); ok {
		t.Error("a code two steps old was accepted")
	}
	// Spaces and lower case in the secret, and spaces in the code, are fine.
	spaced := strings.ToLower(secret[:4] + " " + secret[4:])
	if _, ok := Verify(spaced, code[:3]+" "+code[3:], now, 0); !ok {
		t.Error("a spaced code or secret was refused")
	}
	for _, bad := range []string{"", "12345", "1234567", "abcdef"} {
		if _, ok := Verify(secret, bad, now, 0); ok {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestURI(t *testing.T) {
	u := URI("CallSign", "pat@acme.test", "JBSWY3DPEHPK3PXP")
	want := "otpauth://totp/CallSign:pat@acme.test?algorithm=SHA1&digits=6&issuer=CallSign&period=30&secret=JBSWY3DPEHPK3PXP"
	if u != want {
		t.Fatalf("%s\nwant %s", u, want)
	}
	if u := URI("CallSign", "a b/c", "X"); !strings.HasPrefix(u, "otpauth://totp/CallSign:a%20b%2Fc?") {
		t.Fatalf("escaping: %s", u)
	}
}
