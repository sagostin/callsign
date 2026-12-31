// Package push shows calls on devices whose app is closed, through the
// browser makers' push services (Web Push: RFC 8030, 8291 and 8292).
package push

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"callsign/utils/egress"

	"github.com/golang-jwt/jwt/v5"
)

// ErrGone: the device doesn't take messages any more (the app was removed,
// or notifications turned off).
var ErrGone = errors.New("the device no longer takes notifications")

// maxMessage is what every push service takes, encrypted.
const maxMessage = 3800

var b64 = base64.RawURLEncoding

// decode reads base64 as browsers send it, padded or not.
func decode(s string) ([]byte, error) { return b64.DecodeString(strings.TrimRight(s, "=")) }

// Check refuses a subscription that can't work: only https addresses that
// aren't on the server's own network, and well-formed keys.
func Check(endpoint, p256dh, auth string) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || len(endpoint) > 2000 {
		return errors.New("the push address must be an https address")
	}
	if err := egress.CheckURL(endpoint); err != nil {
		return err
	}
	key, err := decode(p256dh)
	if err == nil {
		_, err = ecdh.P256().NewPublicKey(key)
	}
	secret, serr := decode(auth)
	if err != nil || serr != nil || len(secret) != 16 {
		return errors.New("the push keys aren't valid")
	}
	return nil
}

// encrypt seals a message for a device: only its browser can read it, not
// the push service. as and salt are new for each message.
func encrypt(msg []byte, p256dh, auth string, as *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	if len(msg) > maxMessage {
		return nil, errors.New("message too long")
	}
	uaRaw, err := decode(p256dh)
	if err != nil {
		return nil, err
	}
	secret, err := decode(auth)
	if err != nil {
		return nil, err
	}
	ua, err := ecdh.P256().NewPublicKey(uaRaw)
	if err != nil {
		return nil, err
	}
	shared, err := as.ECDH(ua)
	if err != nil {
		return nil, err
	}
	asRaw := as.PublicKey().Bytes()
	ikm, err := hkdf.Key(sha256.New, shared, secret, "WebPush: info\x00"+string(uaRaw)+string(asRaw), 32)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	out := append([]byte{}, salt...)
	out = binary.BigEndian.AppendUint32(out, 4096)
	out = append(out, byte(len(asRaw)))
	out = append(out, asRaw...)
	return gcm.Seal(out, nonce, append(append([]byte{}, msg...), 2), nil), nil // 2 ends the last record
}

// newKey makes the server's key pair, as text to store.
func newKey() (string, error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", err
	}
	der, err := x509.MarshalECPrivateKey(k)
	return b64.EncodeToString(der), err
}

func readKey(s string) (*ecdsa.PrivateKey, string, error) {
	der, err := b64.DecodeString(s)
	if err != nil {
		return nil, "", err
	}
	k, err := x509.ParseECPrivateKey(der)
	if err != nil {
		return nil, "", err
	}
	pub, err := k.PublicKey.ECDH()
	if err != nil {
		return nil, "", err
	}
	return k, b64.EncodeToString(pub.Bytes()), nil
}

// message is one push. topic replaces an earlier one that hasn't arrived.
type message struct {
	endpoint, p256dh, auth, topic string
	body                          []byte
	ttl                           time.Duration
}

// deliver hands a message to the device's push service.
func deliver(ctx context.Context, client *http.Client, key *ecdsa.PrivateKey, public, contact string, m message) error {
	as, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	body, err := encrypt(m.body, m.p256dh, m.auth, as, salt)
	if err != nil {
		return err
	}
	u, err := url.Parse(m.endpoint)
	if err != nil {
		return err
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodES256, jwt.MapClaims{
		"aud": u.Scheme + "://" + u.Host, "exp": time.Now().Add(12 * time.Hour).Unix(), "sub": contact,
	}).SignedString(key)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "vapid t="+token+", k="+public)
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", strconv.Itoa(int(m.ttl.Seconds())))
	req.Header.Set("Urgency", "high")
	if m.topic != "" {
		req.Header.Set("Topic", m.topic)
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
		return ErrGone
	case res.StatusCode >= 300:
		why, _ := io.ReadAll(io.LimitReader(res.Body, 200))
		return fmt.Errorf("the push service answered %d: %s", res.StatusCode, strings.TrimSpace(string(why)))
	}
	return nil
}
