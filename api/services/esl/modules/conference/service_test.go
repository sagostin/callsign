package conference

import (
	"bufio"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"callsign/models"
	"callsign/services/esl"

	"github.com/fiorix/go-eventsocket/eventsocket"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// readBlock reads one ESL command (lines up to a blank one).
func readBlock(r *bufio.Reader) ([]string, error) {
	var lines []string
	for {
		l, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		if l = strings.TrimRight(l, "\r\n"); l == "" {
			if len(lines) > 0 {
				return lines, nil
			}
			continue
		}
		lines = append(lines, l)
	}
}

// fakeSwitch answers the API's own ESL connection the way FreeSWITCH does:
// rooms are known by their bare name only.
type fakeSwitch struct {
	mu    sync.Mutex
	rooms map[string]int // members by room
	sent  []string
}

func (f *fakeSwitch) answer(cmd string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, cmd)
	args := strings.Fields(cmd)
	n, ok := f.rooms[args[1]]
	switch {
	case !ok:
		return "-ERR Conference " + args[1] + " not found\n"
	case strings.HasSuffix(cmd, " list count"):
		return fmt.Sprint(n)
	case strings.HasSuffix(cmd, " kick 99"):
		return "-ERR Non-Existant ID 99\n"
	}
	return "+OK\n"
}

func (f *fakeSwitch) commands() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.sent...)
}

func newService(t *testing.T, sw *fakeSwitch, conf models.Conference) *Service {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.TempDir()+"/t.db"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Tenant{}, &models.Conference{}, &models.ConferenceSession{}, &models.ConferenceParticipant{}); err != nil {
		t.Fatal(err)
	}
	tenant := models.Tenant{Name: "A", Domain: "a.test"}
	if err := db.Create(&tenant).Error; err != nil {
		t.Fatal(err)
	}
	conf.TenantID, conf.Name, conf.Extension, conf.Enabled = tenant.ID, "Room", "3000", true
	if err := db.Create(&conf).Error; err != nil {
		t.Fatal(err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		r := bufio.NewReader(c)
		fmt.Fprint(c, "Content-Type: auth/request\n\n")
		readBlock(r)
		fmt.Fprint(c, "Content-Type: command/reply\nReply-Text: +OK accepted\n\n")
		for {
			cmd, err := readBlock(r)
			if err != nil {
				return
			}
			out := sw.answer(strings.TrimPrefix(cmd[0], "api "))
			fmt.Fprintf(c, "Content-Type: api/response\nContent-Length: %d\n\n%s", len(out), out)
		}
	}()
	client := esl.NewClient("127.0.0.1", ln.Addr().(*net.TCPAddr).Port, "x")
	if err := client.Connect(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)

	m := esl.NewManager(nil, db)
	m.Client = client
	s := New(db)
	if err := s.Init(m); err != nil {
		t.Fatal(err)
	}
	return s
}

// dialIn runs one call through Handle, entering pin when asked, and returns
// the applications run on it. The caller hangs up once in the conference.
func dialIn(t *testing.T, s *Service, pin string) []string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	handled := make(chan struct{})
	go eventsocket.ListenAndServe(addr, func(conn *eventsocket.Connection) {
		info := &eventsocket.Event{Header: eventsocket.EventHeader{
			"Unique-Id":                 "call-1",
			"Caller-Destination-Number": "3000",
			"Variable_domain_name":      "a.test",
			"Variable_tenant_id":        "1",
		}}
		s.Handle(esl.NewCall(conn, info), info)
		close(handled)
	})
	var c net.Conn
	for i := 0; i < 100; i++ {
		if c, err = net.Dial("tcp", addr); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))

	event := func(lines ...string) {
		body := strings.Join(lines, "\n") + "\n\n"
		fmt.Fprintf(c, "Content-Length: %d\nContent-Type: text/event-plain\n\n%s", len(body), body)
	}
	var apps []string
	r := bufio.NewReader(c)
	for {
		cmd, err := readBlock(r)
		if err != nil {
			t.Fatalf("call ended early after %q: %v", apps, err)
		}
		fmt.Fprint(c, "Content-Type: command/reply\nReply-Text: +OK\n\n")
		if cmd[0] == "exit" {
			break
		}
		if cmd[0] != "sendmsg" {
			continue
		}
		hdr := map[string]string{}
		for _, l := range cmd[1:] {
			k, v, _ := strings.Cut(l, ": ")
			hdr[strings.ToLower(k)] = v
		}
		app := hdr["execute-app-name"]
		if app != "set" && app != "answer" {
			apps = append(apps, strings.TrimSpace(app+" "+hdr["execute-app-arg"]))
		}
		if app == "conference" {
			event("Event-Name: CHANNEL_HANGUP_COMPLETE")
			continue
		}
		event("Event-Name: CHANNEL_EXECUTE_COMPLETE", "Application-UUID: "+hdr["event-uuid"], "variable_pin: "+pin)
	}
	select {
	case <-handled:
	case <-time.After(5 * time.Second):
		t.Fatal("Handle did not return")
	}
	return apps
}

func TestParticipantLimit(t *testing.T) {
	const joined = "conference a.test-3000@default"
	const full = "playback conference/conf-conference_is_full.wav"
	pins := models.Conference{MaxMembers: 2, PIN: "1111", ModeratorPIN: "9999"}
	cases := []struct {
		name string
		conf models.Conference
		in   int
		pin  string
		want string
	}{
		{"empty room", models.Conference{MaxMembers: 2}, 0, "", joined},
		{"last place", models.Conference{MaxMembers: 2}, 1, "", joined},
		{"full", models.Conference{MaxMembers: 2}, 2, "", full},
		{"over full", models.Conference{MaxMembers: 2}, 3, "", full},
		{"no limit", models.Conference{}, 50, "", joined},
		{"full, custom profile", models.Conference{MaxMembers: 2, ProfileName: "wideband"}, 2, "", full},
		{"custom profile", models.Conference{MaxMembers: 2, ProfileName: "wideband"}, 1, "", "conference a.test-3000@wideband"},
		{"full, participant PIN", pins, 2, "1111", full},
		{"full, moderator PIN", pins, 2, "9999", joined},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sw := &fakeSwitch{rooms: map[string]int{}}
			if c.in > 0 {
				sw.rooms["a.test-3000"] = c.in
			}
			s := newService(t, sw, c.conf)
			apps := dialIn(t, s, c.pin)
			var got string
			for _, a := range apps {
				if strings.HasPrefix(a, "conference ") || strings.HasPrefix(a, "playback ") {
					got = a
					break
				}
			}
			if got != c.want {
				t.Fatalf("ran %q, want %q", apps, c.want)
			}

			var names []string
			s.db.Model(&models.ConferenceSession{}).Pluck("conference_name", &names)
			if c.want == full {
				if len(names) != 0 {
					t.Errorf("a refused caller opened a session: %q", names)
				}
			} else if len(names) != 1 || names[0] != "a.test-3000" {
				t.Errorf("session names = %q, want the bare room name", names)
			}
		})
	}
}

// Live control reaches the room by its bare name, also when given the name
// older sessions were stored with, and reports what the switch refuses.
func TestControlUsesBareName(t *testing.T) {
	sw := &fakeSwitch{rooms: map[string]int{"a.test-3000": 1}}
	s := newService(t, sw, models.Conference{})
	for _, name := range []string{"a.test-3000", "a.test-3000@default"} {
		if err := s.MuteMember(name, 7); err != nil {
			t.Errorf("mute in %s: %v", name, err)
		}
		if err := s.LockConference(name); err != nil {
			t.Errorf("lock %s: %v", name, err)
		}
	}
	want := []string{
		"conference a.test-3000 mute 7", "conference a.test-3000 lock",
		"conference a.test-3000 mute 7", "conference a.test-3000 lock",
	}
	if got := sw.commands(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("sent %q, want %q", got, want)
	}
	if err := s.KickMember("a.test-3000", 99); err == nil {
		t.Error("kicking a member who isn't there reported success")
	}
	if _, err := s.GetLiveConference("a.test-4000"); err == nil {
		t.Error("a room nobody is in reported as live")
	}
}

// The layout is what a running switch replies; names and numbers are made up.
func TestParseConferenceList(t *testing.T) {
	const members = "3;null/x;340ff1d6;Front Desk;1001;hear|speak|talking|floor;0;0;100\n" +
		"4;null/y;5b0c;Bob;1002;hear;0;0;300\n"
	out := "+OK Conference a.test-3000 (2 members rate: 16000 locked flags: locked|running|answered|dynamic)\n" + members +
		"+OK Conference b.test-3000 (1 member rate: 16000 flags: running|answered)\n" +
		"5;null/z;77aa;Eve;1003;speak;0;0;100\n"

	got := parseConferenceList(out)
	if len(got) != 2 || got[0].Name != "a.test-3000" || got[1].Name != "b.test-3000" {
		t.Fatalf("rooms = %+v", got)
	}
	if got[0].MemberCount != 2 || len(got[0].Members) != 2 || !got[0].Locked {
		t.Errorf("first room = %+v", got[0])
	}
	if got[1].MemberCount != 1 || got[1].Locked || len(got[1].Members) != 1 || !got[1].Members[0].Deaf {
		t.Errorf("second room = %+v", got[1])
	}
	want := models.LiveConferenceMember{ID: 3, UUID: "340ff1d6", CallerIDName: "Front Desk", CallerIDNumber: "1001",
		Talking: true, Floor: true, EnergyLevel: 100}
	info := parseConferenceMembers("a.test-3000", members)
	if info.MemberCount != 2 || info.Members[0] != want {
		t.Errorf("members = %+v, want first %+v", info.Members, want)
	}
	if !info.Members[1].Muted || info.Members[1].Deaf {
		t.Errorf("second member = %+v, want muted only", info.Members[1])
	}
	if got := parseConferenceList("+OK No active conferences.\n"); len(got) != 0 {
		t.Errorf("no conferences parsed as %+v", got)
	}
}
