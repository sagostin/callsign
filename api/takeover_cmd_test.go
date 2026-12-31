package main

import (
	"bufio"
	"callsign/config"
	"callsign/services/peer"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

type fakeStandby struct{ copy, promoted bool }

func (f *fakeStandby) following() (bool, error) { return f.copy, nil }
func (f *fakeStandby) ages() (*time.Time, *time.Time) {
	t := time.Now().Add(-90 * time.Second)
	return &t, nil
}
func (f *fakeStandby) promote() error { f.promoted = true; return nil }

func TestTakeover(t *testing.T) {
	works, waits := &peer.Status{Name: "main", Working: true}, &peer.Status{Name: "main"}
	for name, c := range map[string]struct {
		copy       bool
		other      *peer.Status
		yes, force bool
		typed      string
		took       bool
		says       string
	}{
		"not a standby":          {copy: false, yes: true, says: "isn't a standby"},
		"the other works":        {copy: true, other: works, yes: true, says: "main still works"},
		"forced":                 {copy: true, other: works, yes: true, force: true, took: true, says: "1m30s ago"},
		"the other waits":        {copy: true, other: waits, yes: true, took: true, says: "isn't known"},
		"the other is gone":      {copy: true, typed: "TAKEOVER\n", took: true, says: "Point the domains"},
		"not confirmed":          {copy: true, typed: "yes\n", says: "nothing was changed"},
		"nobody at the terminal": {copy: true, says: "nothing was changed"},
	} {
		t.Run(name, func(t *testing.T) {
			db, out := &fakeStandby{copy: c.copy}, &strings.Builder{}
			code := takeover(db, c.other, c.yes, c.force, strings.NewReader(c.typed), out)
			if db.promoted != c.took || (code == 0) != c.took || !strings.Contains(out.String(), c.says) {
				t.Fatalf("promoted %v, code %d: %s", db.promoted, code, out)
			}
		})
	}
}

func TestPeerAddress(t *testing.T) {
	for in, want := range map[string]string{"192.0.2.7": "192.0.2.7:8090", "pbx2.example.com:9443": "pbx2.example.com:9443", "2001:db8::7": "[2001:db8::7]:8090", "[2001:db8::7]": "[2001:db8::7]:8090"} {
		if got := peerAddress(&config.Config{PeerAddress: in}); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}

// FreeSWITCH doesn't answer the command that ends it, and a server that was
// replaced must stop all the same.
func TestSendSwitchDoesntHang(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	got := make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		r := bufio.NewReader(c)
		line := func() string { s, _ := r.ReadString('\n'); r.ReadString('\n'); return strings.TrimSpace(s) }
		c.Write([]byte("Content-Type: auth/request\n\n"))
		line()
		c.Write([]byte("Content-Type: command/reply\nReply-Text: +OK accepted\n\n"))
		got <- line() // and nothing more
	}()
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	n, _ := strconv.Atoi(port)
	cfg := &config.Config{FreeSwitchHost: host, FreeSwitchPort: n, FreeSwitchPassword: "x"}
	began := time.Now()
	if err := sendSwitch(cfg, "fsctl shutdown now restart"); err != nil || time.Since(began) > 5*time.Second {
		t.Fatal(err, time.Since(began))
	}
	if cmd := <-got; cmd != "api fsctl shutdown now restart" {
		t.Fatal(cmd)
	}
}
