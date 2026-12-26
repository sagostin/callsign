package logstream

import (
	"bufio"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
)

func TestBufferKeepsTheLatest(t *testing.T) {
	b := NewBuffer(3)
	for i := 1; i <= 5; i++ {
		b.Add(Entry{Source: SourceAPI, Level: Info, Message: fmt.Sprint("line ", i)})
	}
	got := b.Find(Filter{})
	if len(got) != 3 || got[0].Message != "line 3" || got[2].Message != "line 5" || got[2].Seq != 5 {
		t.Fatalf("got %+v", got)
	}
	if got := b.Find(Filter{Limit: 1}); len(got) != 1 || got[0].Message != "line 5" {
		t.Fatalf("limit: %+v", got)
	}
}

func TestBufferFilter(t *testing.T) {
	b := NewBuffer(10)
	b.Add(Entry{Source: SourceSwitch, Level: Debug, Message: "a"})
	b.Add(Entry{Source: SourceSwitch, Level: Error, Module: "sofia", Message: "Boom"})
	b.Add(Entry{Source: SourceAPI, Level: Warning, Call: "abc-1", Message: "c"})
	for name, c := range map[string]struct {
		f    Filter
		want int
	}{
		"level and worse": {Filter{Level: "warning"}, 2},
		"source":          {Filter{Source: SourceSwitch}, 2},
		"message":         {Filter{Search: "BOOM"}, 1},
		"module":          {Filter{Search: "sofia"}, 1},
		"call":            {Filter{Search: "abc-1"}, 1},
	} {
		if got := b.Find(c.f); len(got) != c.want {
			t.Errorf("%s: %d lines, want %d", name, len(got), c.want)
		}
	}
}

func TestSlowSubscriberDoesNotBlock(t *testing.T) {
	b := NewBuffer(10)
	b.Add(Entry{Message: "before"})
	history, lines, stop := b.Subscribe(1)
	if len(history) != 1 {
		t.Fatalf("history %+v", history)
	}
	b.Add(Entry{Message: "one"})
	b.Add(Entry{Message: "two"}) // dropped for this one
	if e := <-lines; e.Message != "one" {
		t.Fatalf("got %+v", e)
	}
	stop()
	b.Add(Entry{Message: "three"})
	select {
	case e := <-lines:
		t.Fatalf("a line after stop: %+v", e)
	default:
	}
}

func TestLongMessageIsCut(t *testing.T) {
	b := NewBuffer(1)
	b.Add(Entry{Message: strings.Repeat("é", maxMessage)})
	if m := b.Find(Filter{})[0].Message; len(m) > maxMessage+len("…") || strings.ToValidUTF8(m, "") != m {
		t.Fatalf("%d bytes", len(m))
	}
}

func TestHookHidesSecrets(t *testing.T) {
	b := NewBuffer(5)
	l := logrus.New()
	l.SetOutput(discard{})
	l.AddHook(b)
	l.WithFields(logrus.Fields{"type": "AUTH", "user": "sam", "smtp_password": "hunter2"}).Warn("Hello")
	e := b.Find(Filter{})[0]
	if e.Level != Warning || e.Module != "AUTH" || e.Message != "Hello smtp_password=[hidden] user=sam" {
		t.Fatalf("got %+v", e)
	}
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("never happened: " + what)
}

func TestSwitchStreamsAndReconnects(t *testing.T) {
	old := Retry
	Retry = 20 * time.Millisecond
	defer func() { Retry = old }()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	conns, commands := make(chan net.Conn, 2), make(chan string, 20)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				fmt.Fprint(c, "Content-Type: auth/request\n\n")
				r := bufio.NewReader(c)
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					if line = strings.TrimSpace(line); line == "" {
						continue
					}
					commands <- line
					fmt.Fprint(c, "Content-Type: command/reply\nReply-Text: +OK\n\n")
					if strings.HasPrefix(line, "log") {
						select {
						case conns <- c:
						default:
						}
					}
				}
			}()
		}
	}()
	expect := func(want string) {
		t.Helper()
		select {
		case got := <-commands:
			if got != want {
				t.Fatalf("sent %q, want %q", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("never sent %q", want)
		}
	}

	b := NewBuffer(50)
	s := &Switch{Addr: ln.Addr().String(), Password: "pw", Buffer: b}
	stop, ended := make(chan struct{}), make(chan struct{})
	go func() { s.Run(stop); close(ended) }()
	expect("auth pw")
	expect("log info")
	c := <-conns
	body := "2026-12-26 03:29:23.710047 96.87% [ERR] sofia.c:12 It broke\nbadly\n"
	fmt.Fprintf(c, "Content-Type: log/data\nContent-Length: %d\nLog-Level: 3\nLog-File: sofia.c\nUser-Data: call-1\n\n%s", len(body), body)
	waitFor(t, "the line", func() bool { return len(b.Find(Filter{Source: SourceSwitch})) == 1 })
	if e := b.Find(Filter{Source: SourceSwitch})[0]; e.Message != "It broke\nbadly" || e.Level != Error || e.Module != "sofia" || e.Call != "call-1" {
		t.Fatalf("got %+v", e)
	}

	// Debug is on while anyone wants it.
	one, two := s.WantDebug(), s.WantDebug()
	expect("log debug")
	one()
	one() // twice counts once
	two()
	expect("log info")

	// A dropped connection comes back, and is said once.
	c.Close()
	expect("auth pw")
	expect("log info")
	waitFor(t, "reconnected", s.Connected)
	if got := b.Find(Filter{Source: SourceAPI}); len(got) != 1 || got[0].Level != Warning {
		t.Fatalf("got %+v", got)
	}

	close(stop)
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("didn't stop")
	}
}

func TestSwitchSaysOnceThatItIsDown(t *testing.T) {
	old := Retry
	Retry = 5 * time.Millisecond
	defer func() { Retry = old }()
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()
	b := NewBuffer(50)
	s := &Switch{Addr: addr, Buffer: b}
	stop, ended := make(chan struct{}), make(chan struct{})
	go func() { s.Run(stop); close(ended) }()
	time.Sleep(100 * time.Millisecond)
	close(stop)
	<-ended
	if got := b.Find(Filter{}); len(got) != 1 {
		t.Fatalf("%d lines", len(got))
	}
}
