// Package totp makes and checks authenticator app codes: TOTP as in RFC 6238
// (HOTP, RFC 4226, on a 30-second clock), with HMAC-SHA1 and 6 digits, the
// settings every common authenticator app uses by default.
package totp

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	// Period is the length of one step.
	Period = 30
	// Digits is the length of a code.
	Digits = 6
	// Skew is how many steps either side of now are accepted, for clocks
	// that drift.
	Skew = 1
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewSecret makes a random 160-bit secret (RFC 4226's recommended length),
// in the base32 form apps take.
func NewSecret() string {
	b := make([]byte, 20)
	rand.Read(b)
	return b32.EncodeToString(b)
}

// decode reads a base32 secret, ignoring case, spaces and padding.
func decode(secret string) ([]byte, error) {
	s := strings.ToUpper(strings.ReplaceAll(strings.TrimRight(secret, "="), " ", ""))
	return b32.DecodeString(s)
}

// Step is the step a time falls in.
func Step(t time.Time) int64 { return t.Unix() / Period }

// hotp is RFC 4226's HOTP value for a counter, to n digits.
func hotp(key []byte, counter int64, n int) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(counter))
	m := hmac.New(sha1.New, key)
	m.Write(msg[:])
	sum := m.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	v := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	mod := uint32(1)
	for i := 0; i < n; i++ {
		mod *= 10
	}
	return fmt.Sprintf("%0*d", n, v%mod)
}

// Code is the code for a step.
func Code(secret string, step int64) (string, error) {
	key, err := decode(secret)
	if err != nil {
		return "", err
	}
	return hotp(key, step, Digits), nil
}

// Verify checks a code typed at now. A code is accepted for its own step
// and Skew either side, but only for a step after last (the last step
// used), so each code works once. It returns the step it matched.
func Verify(secret, code string, now time.Time, last int64) (int64, bool) {
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	if len(code) != Digits {
		return 0, false
	}
	key, err := decode(secret)
	if err != nil {
		return 0, false
	}
	cur := Step(now)
	for s := cur - Skew; s <= cur+Skew; s++ {
		if s <= last {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(hotp(key, s, Digits)), []byte(code)) == 1 {
			return s, true
		}
	}
	return 0, false
}

// URI is the otpauth:// link an app reads (from a QR code, or tapped on
// the phone itself): issuer and account name label it in the app.
func URI(issuer, account, secret string) string {
	label := url.PathEscape(issuer + ":" + account)
	q := url.Values{"secret": {secret}, "issuer": {issuer}, "algorithm": {"SHA1"},
		"digits": {fmt.Sprint(Digits)}, "period": {fmt.Sprint(Period)}}
	return "otpauth://totp/" + label + "?" + q.Encode()
}
