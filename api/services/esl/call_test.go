package esl

import (
	"bufio"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/fiorix/go-eventsocket/eventsocket"
)

// fakeChannel plays FreeSWITCH's side of an outbound socket: it reads
// commands and lets the test decide what to send back.
type fakeChannel struct {
	t *testing.T
	c net.Conn
	r *bufio.Reader
}

// readCommand reads one command block and returns its first line and headers.
func (f *fakeChannel) readCommand() (string, map[string]string) {
	f.t.Helper()
	first := ""
	hdr := map[string]string{}
	for {
		line, err := f.r.ReadString('\n')
		if err != nil {
			f.t.Fatalf("read command: %v", err)
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			if first == "" {
				continue
			}
			return first, hdr
		}
		if first == "" {
			first = line
			continue
		}
		if k, v, ok := strings.Cut(line, ": "); ok {
			hdr[strings.ToLower(k)] = v
		}
	}
}

func (f *fakeChannel) reply() {
	fmt.Fprint(f.c, "Content-Type: command/reply\nReply-Text: +OK\n\n")
}

func (f *fakeChannel) event(lines ...string) {
	body := strings.Join(lines, "\n") + "\n\n"
	fmt.Fprintf(f.c, "Content-Length: %d\nContent-Type: text/event-plain\n\n%s", len(body), body)
}

// startCall runs handler on the API side of a socket connection and returns
// the FreeSWITCH side, with the call's setup commands already answered.
func startCall(t *testing.T, handler func(*Call)) *fakeChannel {
	t.Helper()
	addr := freeAddr(t)
	go eventsocket.ListenAndServe(addr, func(conn *eventsocket.Connection) {
		handler(NewCall(conn, &eventsocket.Event{Header: eventsocket.EventHeader{transferSource: "first"}}))
	})
	var c net.Conn
	var err error
	for i := 0; i < 100; i++ {
		if c, err = net.Dial("tcp", addr); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	f := &fakeChannel{t: t, c: c, r: bufio.NewReader(c)}
	for _, want := range []string{"myevents", "linger 10"} {
		if got, _ := f.readCommand(); got != want {
			t.Fatalf("setup: got %q, want %q", got, want)
		}
		f.reply()
	}
	return f
}

// Execute must wait for the application's CHANNEL_EXECUTE_COMPLETE, not the
// "+OK" reply, and return that event's variables. Unrelated events that
// arrive meanwhile (more than the library's 16-slot buffer) must not stall it.
func TestExecuteWaitsForCompletion(t *testing.T) {
	type result struct {
		digits string
		err    error
		at     time.Time
	}
	done := make(chan result, 1)
	f := startCall(t, func(c *Call) {
		ev, err := c.Execute("read", "1 4 x.wav digits 5000 #", true)
		r := result{err: err, at: time.Now()}
		if ev != nil {
			r.digits = ev.Get("Variable_digits")
		}
		done <- r
	})

	cmd, hdr := f.readCommand()
	if cmd != "sendmsg" || hdr["execute-app-name"] != "read" || hdr["event-uuid"] == "" {
		t.Fatalf("unexpected command %q %v", cmd, hdr)
	}
	f.reply()

	// Noise the module never reads, beyond the library's buffer size.
	for i := 0; i < 40; i++ {
		f.event("Event-Name: CHANNEL_STATE", fmt.Sprintf("Channel-State-Number: %d", i))
	}
	// A completion for some other application must not end the wait.
	f.event("Event-Name: CHANNEL_EXECUTE_COMPLETE", "Application-UUID: someone-else")

	select {
	case r := <-done:
		t.Fatalf("Execute returned before the application finished: %+v", r)
	case <-time.After(150 * time.Millisecond):
	}

	sent := time.Now()
	f.event("Event-Name: CHANNEL_EXECUTE_COMPLETE",
		"Application-UUID: "+hdr["event-uuid"],
		"Application: read",
		"variable_digits: 1234")

	select {
	case r := <-done:
		if r.err != nil {
			t.Fatal(r.err)
		}
		if r.digits != "1234" {
			t.Fatalf("digits = %q, want 1234", r.digits)
		}
		if r.at.Before(sent) {
			t.Fatal("returned before completion was sent")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Execute never returned")
	}
}

// Without wait, Execute returns on the reply (used for final hangups).
func TestExecuteWithoutWait(t *testing.T) {
	done := make(chan error, 1)
	f := startCall(t, func(c *Call) {
		_, err := c.Execute("hangup", "NORMAL_CLEARING", false)
		done <- err
	})
	if _, hdr := f.readCommand(); hdr["event-uuid"] != "" {
		t.Fatalf("no-wait execute should not ask for a completion id: %v", hdr)
	}
	f.reply()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no-wait Execute blocked")
	}
}

// If the socket closes while an application runs, Execute returns
// ErrCallEnded instead of hanging.
func TestExecuteEndsWhenSocketCloses(t *testing.T) {
	done := make(chan error, 1)
	f := startCall(t, func(c *Call) {
		ev, err := c.Execute("playback", "x.wav", true)
		if ev == nil || ev.Get("Variable_digits") != "" {
			t.Error("want an empty, non-nil event on error")
		}
		done <- err
	})
	f.readCommand()
	f.reply()
	f.c.Close()
	select {
	case err := <-done:
		if err != ErrCallEnded {
			t.Fatalf("err = %v, want ErrCallEnded", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Execute hung after the socket closed")
	}
}

// Unclaimed events reach ReadEvent; hangup is tracked.
func TestReadEventAndHangup(t *testing.T) {
	got := make(chan string, 2)
	hung := make(chan bool, 1)
	f := startCall(t, func(c *Call) {
		for i := 0; i < 2; i++ {
			ev, err := c.ReadEvent()
			if err != nil {
				got <- "err: " + err.Error()
				continue
			}
			got <- ev.Get("Event-Name")
		}
		hung <- c.HungUp()
	})
	f.event("Event-Name: DTMF", "DTMF-Digit: 5")
	f.event("Event-Name: CHANNEL_HANGUP", "Hangup-Cause: NORMAL_CLEARING")
	for _, want := range []string{"DTMF", "CHANNEL_HANGUP"} {
		select {
		case name := <-got:
			if name != want {
				t.Fatalf("got %q, want %q", name, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("ReadEvent timed out")
		}
	}
	if !<-hung {
		t.Fatal("HungUp() = false after CHANNEL_HANGUP")
	}
}

func TestBridgeResult(t *testing.T) {
	ev := func(kv ...string) *eventsocket.Event {
		e := &eventsocket.Event{Header: eventsocket.EventHeader{}}
		for i := 0; i+1 < len(kv); i += 2 {
			e.Header[kv[i]] = kv[i+1]
		}
		return e
	}
	cases := []struct {
		name string
		ev   *eventsocket.Event
		err  error
		want string
	}{
		{"answered", ev("Variable_originate_disposition", "ANSWER"), nil, "SUCCESS"},
		{"busy", ev("Variable_originate_disposition", "USER_BUSY"), nil, "USER_BUSY"},
		{"not registered via dialstatus", ev("Variable_dialstatus", "USER_NOT_REGISTERED"), nil, "USER_NOT_REGISTERED"},
		{"disposition wins", ev("Variable_originate_disposition", "NO_ANSWER", "Variable_hangup_cause", "NORMAL_CLEARING"), nil, "NO_ANSWER"},
		{"caller hung up", ev(), ErrCallEnded, "ORIGINATOR_CANCEL"},
		{"other error", nil, errTest, "NETWORK_ERROR"},
		{"no info", ev(), nil, "NORMAL_CLEARING"},
	}
	for _, c := range cases {
		if got := BridgeResult(c.ev, c.err); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

var errTest = fmt.Errorf("boom")

// Apps queued after the caller hung up are acknowledged but never run.
// Once the channel's hangup is complete, waiting Executes must return
// ErrCallEnded instead of blocking until the socket's linger runs out,
// and later ones must return at once. The app running at hangup time still
// gets its real completion.
func TestExecuteAfterHangup(t *testing.T) {
	type res struct {
		secs string
		err  error
	}
	rec, after, later := make(chan res, 1), make(chan error, 1), make(chan error, 1)
	f := startCall(t, func(c *Call) {
		ev, err := c.Execute("record", "/tmp/x.wav 60", true)
		rec <- res{ev.Get("Variable_record_seconds"), err}
		_, err = c.Execute("playback", "goodbye.wav", true) // queued after hangup
		after <- err
		_, err = c.Execute("playback", "again.wav", true)
		later <- err
	})
	_, hdr := f.readCommand()
	f.reply()
	f.event("Event-Name: CHANNEL_HANGUP", "Hangup-Cause: NORMAL_CLEARING")
	f.event("Event-Name: CHANNEL_EXECUTE_COMPLETE", "Application-UUID: "+hdr["event-uuid"], "variable_record_seconds: 6")
	if r := <-rec; r.err != nil || r.secs != "6" {
		t.Fatalf("record = %+v, want 6 seconds", r)
	}
	f.readCommand() // goodbye: acknowledged, never run
	f.reply()
	f.event("Event-Name: CHANNEL_HANGUP_COMPLETE")
	select {
	case err := <-after:
		if err != ErrCallEnded {
			t.Fatalf("queued-after-hangup err = %v, want ErrCallEnded", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Execute blocked after hangup complete")
	}
	select {
	case err := <-later:
		if err != ErrCallEnded {
			t.Fatalf("later err = %v, want ErrCallEnded", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Execute after hangup complete did not return at once")
	}
}

// A phone transfers the call while the module's bridge is up. The module
// must stop there, and its socket must stay open until the call ends:
// closing it hangs up the transferred call.
func TestTransferredCallKeepsSocketOpen(t *testing.T) {
	errs := make(chan error, 3)
	hungUp := make(chan bool, 1)
	f := startCall(t, func(c *Call) {
		_, err := c.Execute("bridge", "user/1001@x", true)
		errs <- err
		hungUp <- c.HungUp()
		_, err = c.Execute("set", "a=b", true)
		errs <- err
		_, err = c.Execute("hangup", "", false)
		errs <- err
		c.HandOff("transfer", "1003 XML x")
		c.Close()
	})
	_, hdr := f.readCommand()
	f.reply()
	// The transfer that brought the call here isn't a new one.
	f.event("Event-Name: CHANNEL_BRIDGE", transferSource+": first")
	f.event("Event-Name: CHANNEL_EXECUTE_COMPLETE", "Application-UUID: "+hdr["event-uuid"], transferSource+": second")

	if err := <-errs; err != nil {
		t.Fatalf("bridge: %v", err)
	}
	if !<-hungUp {
		t.Error("the call should be over for the module")
	}
	for _, app := range []string{"set", "hangup"} {
		if err := <-errs; err != ErrCallEnded {
			t.Errorf("%s on a transferred call: %v, want ErrCallEnded", app, err)
		}
	}

	f.c.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	if b, err := f.r.ReadByte(); err == nil {
		t.Fatalf("sent %q on a transferred call", b)
	} else if ne, ok := err.(net.Error); !ok || !ne.Timeout() {
		t.Fatalf("socket closed while the transferred call was up: %v", err)
	}
	f.c.SetReadDeadline(time.Now().Add(2 * time.Second))
	f.event("Event-Name: CHANNEL_HANGUP_COMPLETE", transferSource+": second")
	if cmd, _ := f.readCommand(); cmd != "exit" {
		t.Fatalf("after the hangup: got %q, want exit", cmd)
	}
}

// The module's own hand-off closes the socket at once, even when the news
// of its transfer has already come in.
func TestHandOffReleasesAtOnce(t *testing.T) {
	f := startCall(t, func(c *Call) { c.HandOff("transfer", "1003 XML x") })
	if _, hdr := f.readCommand(); hdr["execute-app-name"] != "transfer" {
		t.Fatalf("got %v, want the transfer", hdr)
	}
	f.event("Event-Name: CHANNEL_CALLSTATE", transferSource+": second")
	f.reply()
	f.c.SetReadDeadline(time.Now().Add(2 * time.Second))
	if cmd, _ := f.readCommand(); cmd != "exit" {
		t.Fatalf("got %q, want exit", cmd)
	}
}

// FreeSWITCH runs ${command()} in an application's argument, and ours carry
// names and prefixes that tenants save.
func TestExecuteNeverRunsCommands(t *testing.T) {
	ch := startCall(t, func(c *Call) {
		c.Execute("set", "effective_caller_id_name=${uuid_kill x}${sip_from_user}", false)
	})
	for i := 0; i < 5; i++ {
		_, h := ch.readCommand()
		if arg, ok := h["execute-app-arg"]; ok {
			if arg != "effective_caller_id_name=%{uuid_kill x}${sip_from_user}" {
				t.Errorf("sent %q", arg)
			}
			return
		}
		ch.reply()
	}
	t.Fatal("no execute was sent")
}
