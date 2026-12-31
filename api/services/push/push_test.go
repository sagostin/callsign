package push

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"callsign/models"

	"github.com/golang-jwt/jwt/v5"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// The example in RFC 8291, section 5 and appendix A.
func TestEncryptAsPublished(t *testing.T) {
	raw := func(s string) []byte {
		b, err := decode(s)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	as, err := ecdh.P256().NewPrivateKey(raw("yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := encrypt([]byte("When I grow up, I want to be a watermelon"),
		"BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4",
		"BTBZMqHH6r4Tts7J_aSIgg", as, raw("DGv6ra1nlYgDCS1FRnbzlw"))
	if err != nil {
		t.Fatal(err)
	}
	const want = "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIg" +
		"Dll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	if b64.EncodeToString(got) != want {
		t.Errorf("got  %s\nwant %s", b64.EncodeToString(got), want)
	}
}

// device is a browser: it can read what was sealed for it.
type device struct {
	key  *ecdh.PrivateKey
	auth []byte
}

func newDevice(t *testing.T) device {
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	a := make([]byte, 16)
	rand.Read(a)
	return device{k, a}
}

func (d device) read(t *testing.T, body []byte) (n Note) {
	t.Helper()
	salt, peer, sealed := body[:16], body[21:86], body[86:]
	pub, err := ecdh.P256().NewPublicKey(peer)
	if err != nil {
		t.Fatal(err)
	}
	shared, _ := d.key.ECDH(pub)
	ikm, _ := hkdf.Key(sha256.New, shared, d.auth, "WebPush: info\x00"+string(d.key.PublicKey().Bytes())+string(peer), 32)
	cek, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, sealed, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(bytes.TrimSuffix(plain, []byte{2}), &n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSendAndTidy(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.PushSubscription{}, &models.PushKey{}, &models.AuthSession{}); err != nil {
		t.Fatal(err)
	}
	d, status := newDevice(t), 201
	var got []Note
	s := New(db, "https://pbx.example")
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		public, _ := s.PublicKey()
		token := strings.TrimSuffix(strings.TrimPrefix(r.Header.Get("Authorization"), "vapid t="), ", k="+public)
		claims := jwt.MapClaims{}
		_, err := jwt.ParseWithClaims(token, claims, func(*jwt.Token) (interface{}, error) { return &s.key.PublicKey, nil }, jwt.WithValidMethods([]string{"ES256"}))
		if err != nil || claims["aud"] != "https://"+r.Host || claims["sub"] != "https://pbx.example" {
			t.Errorf("signature: %v %v", err, claims)
		}
		if ttl := r.Header.Get("TTL"); ttl != "30" && ttl != "86400" || r.Header.Get("Urgency") != "high" {
			t.Errorf("headers: %v", r.Header)
		}
		body, _ := io.ReadAll(r.Body)
		got = append(got, d.read(t, body))
		w.WriteHeader(status)
	}))
	defer srv.Close()
	s.client = srv.Client()

	now := time.Now().UTC()
	ses := models.AuthSession{Key: "s1", ExpiresAt: now.Add(time.Hour), IdleUntil: now.Add(time.Hour)}
	db.Create(&ses)
	sub := &models.PushSubscription{TenantID: 1, ExtensionID: 1, ClientRegistrationID: 1, SessionKey: "s1",
		Endpoint: srv.URL + "/x", P256dh: b64.EncodeToString(d.key.PublicKey().Bytes()), Auth: b64.EncodeToString(d.auth)}
	db.Create(sub)
	left := func() (n int64) { db.Model(&models.PushSubscription{}).Count(&n); return }

	want := Note{Type: Call, ID: "abc", Name: "Zoë", Number: "+15125550100"}
	if err := s.Send(sub, want, 30*time.Second); err != nil || len(got) != 1 || got[0] != want {
		t.Fatalf("%v %+v", err, got)
	}
	// The key is kept: a new one would cut every device off.
	first, _ := s.PublicKey()
	if again, _ := New(db, "").PublicKey(); again != first {
		t.Error("the key changed after a restart")
	}
	status = 500
	if err := s.Send(sub, want, 30*time.Second); err == nil || left() != 1 {
		t.Errorf("a failure: %v, %d left", err, left())
	}
	status = 410
	if err := s.Send(sub, want, 30*time.Second); !errors.Is(err, ErrGone) || left() != 0 {
		t.Errorf("a removed app: %v, %d left", err, left())
	}

	// A live sign-in's stays, one that was ended goes quietly.
	status, got = 201, nil
	sub.ID = 0
	db.Create(sub)
	if s.tidy(now); left() != 1 {
		t.Fatal("a live one was removed")
	}
	db.Model(&ses).Update("revoked_at", now)
	if s.tidy(now); left() != 0 || len(got) != 0 {
		t.Errorf("signed out: %d left, told %v", left(), got)
	}
	// One that ran out says so.
	db.Model(&ses).Updates(map[string]interface{}{"revoked_at": nil, "expires_at": now.Add(-time.Minute)})
	sub.ID = 0
	db.Create(sub)
	if s.tidy(now); left() != 0 || len(got) != 1 || got[0].Type != SignIn {
		t.Errorf("ran out: %d left, told %v", left(), got)
	}
}

func TestCheck(t *testing.T) {
	d := newDevice(t)
	key, auth := b64.EncodeToString(d.key.PublicKey().Bytes()), b64.EncodeToString(d.auth)
	if err := Check("https://push.example/x", key, auth); err != nil {
		t.Error(err)
	}
	for _, bad := range [][3]string{{"http://push.example/x", key, auth}, {"https://127.0.0.1/x", key, auth}, {"https://10.0.0.1/", key, auth},
		{"https://localhost/x", key, auth}, {"", key, auth}, {"https://push.example/x", "AAAA", auth}, {"https://push.example/x", key, "AAAA"}} {
		if Check(bad[0], bad[1], bad[2]) == nil {
			t.Errorf("accepted %v", bad)
		}
	}
}

func TestDeliverGivesUp(t *testing.T) {
	d := newDevice(t)
	text, _ := newKey()
	key, public, err := readKey(text)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err = deliver(ctx, http.DefaultClient, key, public, "https://a.example", message{endpoint: "https://push.example/x",
		p256dh: b64.EncodeToString(d.key.PublicKey().Bytes()), auth: b64.EncodeToString(d.auth), body: []byte("{}")})
	if !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}
