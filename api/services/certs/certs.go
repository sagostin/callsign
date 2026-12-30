// Package certs gives FreeSWITCH the certificate the website uses, so phones
// can connect over TLS and nobody has to copy files when it's renewed.
package certs

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	log "github.com/sirupsen/logrus"
)

// The files FreeSWITCH reads, each the certificate and then its key: SIP over
// TLS, and the browser port.
var files = []string{"tls.pem", "wss.pem"}

// Sharer copies the certificate for Host from the web proxy's folder.
type Sharer struct {
	Host   string // the PBX's own web address, e.g. pbx.example.com
	From   string // Caddy's data folder
	To     string // FreeSWITCH's tls folder
	Reload func() error
	Now    func() time.Time

	pending bool // written, but FreeSWITCH hasn't loaded it
}

// Host is the name in the PBX's public address, "" when it isn't https.
func Host(publicURL string) string {
	u, err := url.Parse(publicURL)
	if err != nil || u.Scheme != "https" {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// Run looks now and then every few minutes: Caddy gets the first one shortly
// after it starts, and renews it about a month before it ends.
func (s *Sharer) Run(ctx context.Context) {
	last := ""
	for {
		msg := ""
		if changed, err := s.Sync(); err != nil {
			msg = err.Error()
			if msg != last {
				log.Warnf("The website's certificate wasn't given to FreeSWITCH: %v", err)
			}
		} else if changed {
			log.Infof("FreeSWITCH now uses the website's certificate for %s", s.Host)
		}
		last = msg
		wait := 10 * time.Minute
		if msg != "" {
			wait = time.Minute
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// Sync copies the certificate if FreeSWITCH doesn't have it yet, and says
// whether it loaded a new one.
func (s *Sharer) Sync() (bool, error) {
	pem, err := s.newest()
	if err != nil {
		return false, err
	}
	for _, name := range files {
		path := filepath.Join(s.To, name)
		old, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
		if bytes.Equal(old, pem) || !s.replaceable(old) {
			continue
		}
		if err := write(path, pem); err != nil {
			return false, err
		}
		s.pending = true
	}
	if !s.pending {
		return false, nil
	}
	if err := s.Reload(); err != nil {
		return false, fmt.Errorf("it's in place, but FreeSWITCH didn't load it: %w", err)
	}
	s.pending = false
	return true, nil
}

// newest is Caddy's certificate for the host with the latest end, as one file.
func (s *Sharer) newest() ([]byte, error) {
	found, err := filepath.Glob(filepath.Join(s.From, "caddy", "certificates", "*", s.Host, s.Host+".crt"))
	if err != nil {
		return nil, err
	}
	var best []byte
	var until time.Time
	for _, crt := range found {
		cert, err := os.ReadFile(crt)
		if err != nil {
			return nil, err
		}
		key, err := os.ReadFile(strings.TrimSuffix(crt, ".crt") + ".key")
		if err != nil {
			return nil, err
		}
		// Caddy may be between writing the two: they must match.
		if _, err := tls.X509KeyPair(cert, key); err != nil {
			continue
		}
		pem := append(append(bytes.TrimSpace(cert), '\n'), key...)
		leaf := first(pem)
		if leaf == nil || !leaf.NotAfter.After(s.Now()) || !leaf.NotAfter.After(until) {
			continue
		}
		best, until = pem, leaf.NotAfter
	}
	if best == nil {
		return nil, fmt.Errorf("the web proxy has none for %s yet", s.Host)
	}
	return best, nil
}

// replaceable says whether what's there may be replaced: nothing, the one
// FreeSWITCH made itself, or an earlier one for just this host. One an admin
// put there, such as a wildcard that covers tenants too, stays until it ends.
func (s *Sharer) replaceable(pem []byte) bool {
	leaf := first(pem)
	return leaf == nil || bytes.Equal(leaf.RawIssuer, leaf.RawSubject) ||
		(len(leaf.DNSNames) == 1 && strings.EqualFold(leaf.DNSNames[0], s.Host)) || !leaf.NotAfter.After(s.Now())
}

// first is the certificate a server using this file shows, nil if there's none.
func first(pem []byte) *x509.Certificate {
	pair, err := tls.X509KeyPair(pem, pem)
	if err != nil {
		return nil
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return nil
	}
	return leaf
}

// write replaces a file in one step, readable by whoever runs FreeSWITCH
// (the folder's owner) and nobody else: it holds the private key.
func write(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".callsign-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if info, err := os.Stat(dir); err == nil {
		if st, ok := info.Sys().(*syscall.Stat_t); ok && os.Geteuid() == 0 {
			if err := os.Chown(tmp.Name(), int(st.Uid), int(st.Gid)); err != nil {
				return err
			}
		}
	}
	return os.Rename(tmp.Name(), path)
}
