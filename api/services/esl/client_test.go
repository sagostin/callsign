package esl

import (
	"bufio"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestSubscriptionCommand(t *testing.T) {
	cases := []struct {
		in   []string
		want string
	}{
		{[]string{"CHANNEL_CREATE", "DTMF"}, "event plain CHANNEL_CREATE DTMF"},
		// Subclasses go after CUSTOM, plain names before it, whatever the input order.
		{[]string{"CUSTOM", "CHANNEL_CREATE", "sofia::register_failure", "CHANNEL_DESTROY"},
			"event plain CHANNEL_CREATE CHANNEL_DESTROY CUSTOM sofia::register_failure"},
		// A bare CUSTOM subscribes to nothing and is dropped.
		{[]string{"CUSTOM", "CHANNEL_CREATE"}, "event plain CHANNEL_CREATE"},
		{nil, ""},
	}
	for _, c := range cases {
		if got := subscriptionCommand(c.in); got != c.want {
			t.Errorf("subscriptionCommand(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestMergeEvents(t *testing.T) {
	got := mergeEvents([]string{"A", "B"}, []string{"B", "C", " ", "A"})
	if strings.Join(got, ",") != "A,B,C" {
		t.Fatalf("got %v", got)
	}
}

// fakeFreeSWITCH accepts one inbound ESL client, authenticates it and reports
// the first event subscription command it receives.
func fakeFreeSWITCH(t *testing.T, ln net.Listener, subscribed chan<- string) {
	c, err := ln.Accept()
	if err != nil {
		return
	}
	defer c.Close()
	r := bufio.NewReader(c)
	readCmd := func() string {
		var lines []string
		for {
			l, err := r.ReadString('\n')
			if err != nil {
				return ""
			}
			l = strings.TrimRight(l, "\r\n")
			if l == "" {
				return strings.Join(lines, "\n")
			}
			lines = append(lines, l)
		}
	}
	ok := "Content-Type: command/reply\nReply-Text: +OK\n\n"
	c.Write([]byte("Content-Type: auth/request\n\n"))
	if !strings.HasPrefix(readCmd(), "auth ") {
		t.Error("expected auth")
		return
	}
	c.Write([]byte("Content-Type: command/reply\nReply-Text: +OK accepted\n\n"))
	cmd := readCmd()
	c.Write([]byte(ok))
	subscribed <- cmd
	// Hold the connection open until the client closes it.
	r.ReadString('\n')
}

func TestClientConnectsWhenFreeSWITCHStartsLate(t *testing.T) {
	addr := freeAddr(t)
	host, portStr, _ := net.SplitHostPort(addr)
	port, _ := strconv.Atoi(portStr)

	c := NewClient(host, port, "ClueCon")
	defer c.Close()
	c.SetSubscriptions("CHANNEL_CREATE", "CUSTOM", "sofia::register_failure")
	if err := c.Connect(); err == nil {
		t.Fatal("expected initial connect to fail: nothing is listening")
	}
	c.StartEventLoop()

	// FreeSWITCH comes up after the API.
	time.Sleep(300 * time.Millisecond)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	subscribed := make(chan string, 1)
	go fakeFreeSWITCH(t, ln, subscribed)

	select {
	case cmd := <-subscribed:
		want := "event plain CHANNEL_CREATE CUSTOM sofia::register_failure"
		if cmd != want {
			t.Fatalf("subscription = %q, want %q", cmd, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("client did not connect and subscribe after FreeSWITCH started")
	}

	deadline := time.Now().Add(2 * time.Second)
	for !c.IsConnected() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !c.IsConnected() {
		t.Fatal("client not reported as connected")
	}
}
