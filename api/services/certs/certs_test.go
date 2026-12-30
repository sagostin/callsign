package certs

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// issue makes a certificate for host, signed by a test authority, or by
// itself.
func issue(t *testing.T, host string, days int, self bool) (crt, key []byte) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: host}, DNSNames: []string{host},
		NotBefore: time.Now().AddDate(0, 0, -60), NotAfter: time.Now().AddDate(0, 0, days),
	}
	parent, signer := tpl, k
	if !self {
		parent = &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test authority"}}
		if signer, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader); err != nil {
			t.Fatal(err)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, parent, &k.PublicKey, signer)
	if err != nil {
		t.Fatal(err)
	}
	kb, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb})
}

func TestSync(t *testing.T) {
	const host = "pbx.example.com"
	from, to := t.TempDir(), filepath.Join(t.TempDir(), "tls")
	reloads, reloadErr := 0, error(nil)
	s := &Sharer{Host: host, From: from, To: to, Now: time.Now, Reload: func() error { reloads++; return reloadErr }}
	caddy := func(issuer string, crt, key []byte) {
		t.Helper()
		dir := filepath.Join(from, "caddy", "certificates", issuer, host)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		for ext, b := range map[string][]byte{".crt": crt, ".key": key} {
			if err := os.WriteFile(filepath.Join(dir, host+ext), b, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	sync := func(want bool) {
		t.Helper()
		if got, err := s.Sync(); err != nil || got != want {
			t.Fatalf("sync: %v %v, want %v", got, err, want)
		}
	}
	has := func(name string, crt, key []byte) {
		t.Helper()
		b, _ := os.ReadFile(filepath.Join(to, name))
		if string(b) != string(crt)+string(key) {
			t.Fatalf("%s isn't the expected certificate", name)
		}
	}

	// Caddy has nothing yet: nothing changes.
	if _, err := s.Sync(); err == nil || reloads != 0 {
		t.Fatalf("no certificate: %v, %d reloads", err, reloads)
	}

	// The one FreeSWITCH made itself is replaced, and only once.
	selfC, selfK := issue(t, "FreeSWITCH", 3000, true)
	if err := os.MkdirAll(to, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(to, "wss.pem"), append(selfC, selfK...), 0o644); err != nil {
		t.Fatal(err)
	}
	c1, k1 := issue(t, host, 30, false)
	caddy("first-ca", c1, k1)
	sync(true)
	has("tls.pem", c1, k1)
	has("wss.pem", c1, k1)
	if st, _ := os.Stat(filepath.Join(to, "tls.pem")); st.Mode().Perm() != 0o600 {
		t.Fatalf("the key is readable by others: %v", st.Mode())
	}
	sync(false)
	if reloads != 1 {
		t.Fatalf("%d reloads", reloads)
	}

	// Another authority's, valid longer, wins; a key that doesn't match its
	// certificate is Caddy halfway through, so the current one stays.
	c2, k2 := issue(t, host, 90, false)
	caddy("second-ca", c2, k1)
	sync(false)
	caddy("second-ca", c2, k2)
	reloadErr = errors.New("not connected")
	if _, err := s.Sync(); err == nil {
		t.Fatal("a failed reload went unreported")
	}
	// FreeSWITCH is told again, though the files are already right.
	reloadErr = nil
	sync(true)
	has("tls.pem", c2, k2)

	// An admin's own wildcard stays until it ends, though it covers the host.
	own, ownK := issue(t, "*.example.com", 10, false)
	if err := os.WriteFile(filepath.Join(to, "tls.pem"), append(own, ownK...), 0o600); err != nil {
		t.Fatal(err)
	}
	sync(false)
	has("tls.pem", own, ownK)
	s.Now = func() time.Time { return time.Now().AddDate(0, 0, 11) }
	sync(true)
	has("tls.pem", c2, k2)
}

func TestHost(t *testing.T) {
	for in, want := range map[string]string{
		"https://PBX.example.com": "pbx.example.com", "https://pbx.example.com:8443/x": "pbx.example.com",
		"http://pbx.example.com": "", "": "", "pbx.example.com": "",
	} {
		if got := Host(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
