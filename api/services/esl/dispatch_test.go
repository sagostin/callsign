package esl

import (
	"bufio"
	"net"
	"strings"
	"testing"
	"time"

	"callsign/config"

	"github.com/fiorix/go-eventsocket/eventsocket"
)

type fakeModule struct {
	*BaseService
	got chan *eventsocket.Event
}

func (f *fakeModule) Handle(call *Call, info *eventsocket.Event) {
	f.got <- info
	call.Close()
}

func newFake(name string) *fakeModule {
	return &fakeModule{BaseService: NewBaseService(name), got: make(chan *eventsocket.Event, 1)}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	return addr
}

// dialAsFreeSWITCH connects like FreeSWITCH's socket app and answers the
// dispatcher's "connect" with the given headers.
func dialAsFreeSWITCH(t *testing.T, addr string, headers string) {
	t.Helper()
	// Start returns before the listener is guaranteed up; retry briefly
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
	r := bufio.NewReader(c)
	line, _ := r.ReadString('\n')
	if strings.TrimSpace(line) != "connect" {
		t.Fatalf("expected connect, got %q", line)
	}
	r.ReadString('\n')
	c.Write([]byte("Content-Type: command/reply\nReply-Text: +OK\n" + headers + "\n"))
	// Acknowledge the Call's setup commands (myevents, linger) and anything else.
	go func() {
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			if strings.TrimSpace(line) == "" {
				c.Write([]byte("Content-Type: command/reply\nReply-Text: +OK\n\n"))
			}
		}
	}()
}

func TestDispatchRoutesByCallsignApp(t *testing.T) {
	reg := NewModuleRegistry()
	cc, q, conf := newFake("callcontrol"), newFake("queue"), newFake("conference")
	for _, m := range []Service{cc, q, conf} {
		if err := reg.Register(m); err != nil {
			t.Fatal(err)
		}
	}
	addr := freeAddr(t)
	if err := reg.StartAll(addr); err != nil {
		t.Fatal(err)
	}
	defer reg.StopAll()

	cases := []struct {
		headers string
		want    *fakeModule
	}{
		// Explicit selection, as generated dialplan does it.
		{"Unique-ID: a\nvariable_callsign_app: queue\nvariable_domain_name: ex.com\n", q},
		{"Unique-ID: b\nvariable_callsign_app: conference\n", conf},
		// Legacy XML without callsign_app: inferred from channel variables.
		{"Unique-ID: c\nvariable_queue_name: sales\n", q},
		{"Unique-ID: d\nCaller-Destination-Number: 1001\n", cc},
	}
	for _, c := range cases {
		dialAsFreeSWITCH(t, addr, c.headers)
		select {
		case info := <-c.want.got:
			if info.Get("Unique-Id") == "" {
				t.Errorf("module %s got connect reply without Unique-Id", c.want.Name())
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("module %s did not receive call for headers %q", c.want.Name(), c.headers)
		}
	}

	// The domain variable from the first case must be readable with the
	// library's key casing (modules rely on this).
	dialAsFreeSWITCH(t, addr, "variable_callsign_app: queue\nvariable_domain_name: ex.com\n")
	if got := (<-q.got).Get("Variable_domain_name"); got != "ex.com" {
		t.Fatalf("Variable_domain_name = %q", got)
	}
}

func TestStartAllReportsBindError(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	reg := NewModuleRegistry()
	if err := reg.StartAll(l.Addr().String()); err == nil {
		t.Fatal("expected error when the address is already in use")
	}
}

func TestManagerRetriesOutboundListener(t *testing.T) {
	held, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := held.Addr().String()
	m := &Manager{Config: &config.Config{ESLOutboundAddr: addr}, Modules: NewModuleRegistry()}
	m.Modules.Register(newFake("callcontrol"))
	if err := m.Modules.StartAll(addr); err == nil {
		t.Fatal("expected bind error while the port is held")
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() { m.retryModules(stop); close(done) }()
	held.Close() // the "previous process" lets go

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		close(stop)
		t.Fatal("listener not recovered after the port was freed")
	}
	t.Cleanup(func() { m.Modules.StopAll() })
	dialAsFreeSWITCH(t, addr, "Variable_callsign_app: callcontrol\n")
}
