// Package peer is the link between a working server and its standby: each
// tells the other how it is, and the standby copies the working one's files.
// See docs/MULTI_SERVER_DESIGN.md.
package peer

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"sync/atomic"
	"time"

	log "github.com/sirupsen/logrus"
)

// Status is what a server tells the other one about itself.
type Status struct {
	Name      string    `json:"name"`
	Working   bool      `json:"working"`
	StartedAt time.Time `json:"started_at"`
	// System is the database's own id, the same in a copy of it. Timeline
	// goes up each time a copy is made a database of its own, so of two that
	// both work, the higher one took over.
	System   string `json:"system"`
	Timeline int64  `json:"timeline"`
	// Following is whether the database is a copy that keeps up with another.
	Following bool   `json:"following"`
	Note      string `json:"note,omitempty"` // why it waits, when that needs someone
	// Files is the last complete copy of the files.
	Files        *time.Time `json:"files,omitempty"`
	FilesProblem string     `json:"files_problem,omitempty"`
}

// Link is this server's end.
type Link struct {
	address string // the other server, host:port
	tls     *tls.Config
	http    *http.Client
	files   *http.Client
	roots   []Root
	mine    func() Status
	heard   func(Status)
	// API answers what other servers send on, when several share the load.
	API http.Handler
	api *http.Transport

	tenants *atomic.Pointer[Tenants] // this server's, once it has started
	copies  *atomic.Pointer[Copies]  // those it keeps of others'
}

// New makes the end of the link that talks to address. Both servers prove
// themselves with a key made from the secrets they share, so there is no
// certificate to look after.
func New(address, key, salt string, roots []Root, mine func() Status, heard func(Status)) (*Link, error) {
	if _, _, err := net.SplitHostPort(address); err != nil && address != "" {
		return nil, fmt.Errorf("PEER_ADDRESS: %w", err)
	}
	conf, err := identity(key, salt)
	if err != nil {
		return nil, err
	}
	transport := func(wait time.Duration) *http.Transport {
		return &http.Transport{
			TLSClientConfig: conf, TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: wait,
			DialContext:     (&net.Dialer{Timeout: 3 * time.Second}).DialContext,
			IdleConnTimeout: time.Minute, MaxIdleConnsPerHost: workers,
		}
	}
	api := transport(10 * time.Minute) // some things take their time
	api.DisableCompression = true      // passed on as it is
	return &Link{address: address, tls: conf, api: api, tenants: new(atomic.Pointer[Tenants]), copies: new(atomic.Pointer[Copies]), roots: roots, mine: mine, heard: heard,
		http:  &http.Client{Transport: transport(5 * time.Second), Timeout: 8 * time.Second},
		files: &http.Client{Transport: transport(time.Minute)},
	}, nil
}

// identity is the TLS setup of both ends: one key, made from the shared
// secrets, that each requires of the other.
func identity(key, salt string) (*tls.Config, error) {
	seed, err := hkdf.Key(sha256.New, []byte(key), []byte(salt), "callsign servers", ed25519.SeedSize)
	if err != nil {
		return nil, err
	}
	priv := ed25519.NewKeyFromSeed(seed)
	pub := priv.Public().(ed25519.PublicKey)
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "callsign server"},
		NotBefore: time.Unix(0, 0), NotAfter: time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)}
	der, err := x509.CreateCertificate(nil, cert, cert, pub, priv)
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: priv}},
		ClientAuth:   tls.RequireAnyClientCert,
		// Checked by VerifyConnection instead: there is no authority and no
		// name, only the key.
		InsecureSkipVerify: true,
		VerifyConnection: func(s tls.ConnectionState) error {
			if len(s.PeerCertificates) > 0 {
				if k, ok := s.PeerCertificates[0].PublicKey.(ed25519.PublicKey); ok && k.Equal(pub) {
					return nil
				}
			}
			return errors.New("the other server has other secrets (ENCRYPTION_KEY and ENCRYPTION_SALT)")
		},
		SessionTicketsDisabled: true,
	}, nil
}

// Listen answers the other server on addr.
func (l *Link) Listen(addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	go l.serve(ln)
	return nil
}

func (l *Link) serve(ln net.Listener) {
	mux := http.NewServeMux()
	if l.API != nil {
		mux.Handle("/api/", l.API)
	}
	mux.HandleFunc("POST /status", func(w http.ResponseWriter, r *http.Request) {
		var theirs Status
		if json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&theirs) != nil {
			http.Error(w, "bad status", http.StatusBadRequest)
			return
		}
		if l.mine == nil { // not one of a standby pair
			http.NotFound(w, r)
			return
		}
		l.heard(theirs)
		_ = json.NewEncoder(w).Encode(l.mine())
	})
	mux.HandleFunc("GET /files", l.list)
	mux.HandleFunc("GET /file", l.send)
	l.answerTenants(mux)
	s := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	if err := s.Serve(tls.NewListener(ln, l.tls)); err != nil {
		log.Errorf("The other server can't reach this one any more: %v", err)
	}
}

// At is the same link to another address.
func (l *Link) At(address string) *Link {
	to := *l
	to.address = address
	return &to
}

// Do sends a request on to the other server's API.
func (l *Link) Do(req *http.Request) (*http.Response, error) {
	req.URL.Scheme, req.URL.Host = "https", l.address
	resp, err := l.api.RoundTrip(req)
	if err != nil {
		return nil, plain(err)
	}
	return resp, nil
}

// Dial opens a connection of its own to the other server, for a socket.
func (l *Link) Dial(ctx context.Context) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return (&tls.Dialer{Config: l.tls}).DialContext(ctx, "tcp", l.address)
}

// Ask tells the other server how this one is, and returns how it is.
func (l *Link) Ask(ctx context.Context) (Status, error) {
	var theirs Status
	body, err := json.Marshal(l.mine())
	if err != nil {
		return theirs, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", "https://"+l.address+"/status", bytes.NewReader(body))
	if err != nil {
		return theirs, err
	}
	resp, err := l.http.Do(req)
	if err != nil {
		return theirs, plain(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return theirs, fmt.Errorf("it answered %s", resp.Status)
	}
	return theirs, json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&theirs)
}

func (l *Link) get(ctx context.Context, path string, q url.Values) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", "https://"+l.address+path+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := l.files.Do(req)
	if err != nil {
		return nil, plain(err)
	}
	return resp, nil
}

// plain is a request's error without its address, which can hold a file name.
func plain(err error) error {
	var u *url.Error
	if errors.As(err, &u) {
		return u.Err
	}
	return err
}
