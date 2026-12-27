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
	state string         // more of the room's JSON, e.g. `"locked":true,`
	uuids []string       // the members' calls, when they matter
	sent  []string
}

func (f *fakeSwitch) answer(cmd string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, cmd)
	args := strings.Fields(cmd)
	if cmd == "conference json_list" {
		var all []string
		for name := range f.rooms {
			all = append(all, f.room(name))
		}
		return "[" + strings.Join(all, ",") + "]"
	}
	_, ok := f.rooms[args[1]]
	switch {
	case !ok:
		return "-ERR Conference " + args[1] + " not found\n"
	case strings.HasSuffix(cmd, " json_list"):
		return "[" + f.room(args[1]) + "]"
	case strings.HasSuffix(cmd, " kick 99"):
		return "-ERR Non-Existant ID 99\n"
	}
	return "+OK\n"
}

func (f *fakeSwitch) room(name string) string {
	var in []string
	for i := 0; i < f.rooms[name]; i++ {
		uuid := fmt.Sprintf("other-%d", i)
		if i < len(f.uuids) {
			uuid = f.uuids[i]
		}
		in = append(in, fmt.Sprintf(`{"type":"caller","id":%d,"uuid":%q,"flags":{"can_hear":true,"can_speak":true}}`, i+1, uuid))
	}
	return fmt.Sprintf(`{"conference_name":%q,%s"members":[%s]}`, name, f.state, strings.Join(in, ","))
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
	if err := db.AutoMigrate(&models.Tenant{}, &models.Conference{}, &models.ConferenceSession{}, &models.ConferenceParticipant{},
		&models.ModuleState{}, &models.SettingValue{}, &models.TenantProfile{}, &models.CallRecording{}, &models.Extension{}); err != nil {
		t.Fatal(err)
	}
	tenant := models.Tenant{Name: "A", Domain: "a.test", Enabled: true}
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
	return dialInUntil(t, s, pin, func() {})
}

// dialInUntil is dialIn, with something to do while in the conference.
func dialInUntil(t *testing.T, s *Service, pin string, meanwhile func()) []string {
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
			meanwhile()
		}
		event("Event-Name: CHANNEL_EXECUTE_COMPLETE", "Application-UUID: "+hdr["event-uuid"], "variable_conference_pin: "+pin)
	}
	select {
	case <-handled:
	case <-time.After(5 * time.Second):
		t.Fatal("Handle did not return")
	}
	return apps
}

func TestParticipantLimit(t *testing.T) {
	const joined = "conference a.test-3000@room-1"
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
				if strings.HasPrefix(a, "conference ") || a == full {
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

// Cut down from what a running switch replies; names and numbers are made up.
func TestParseRooms(t *testing.T) {
	got, err := parseRooms(`[{"conference_name":"a.test-3000","member_count":2,"run_time":70,"locked":true,"wait_mod":true,"recording":true,
		"members":[{"type":"recording_node","record_path":"/r/x.wav","join_time":1798350040},
		{"type":"caller","id":3,"flags":{"can_hear":true,"can_speak":true,"talking":true,"has_floor":true,"is_moderator":true},
		 "uuid":"340f","caller_id_name":"Front Desk","caller_id_number":"1001","join_time":70,"energy":100},
		{"type":"caller","id":4,"flags":{"can_hear":true,"can_speak":false},"uuid":"5b0c","caller_id_name":"Bob","caller_id_number":"1002","join_time":4}]},
		{"conference_name":"b.test-3000","wait_mod":true,"members":[{"type":"caller","id":5,"flags":{"can_speak":true},"uuid":"77aa"}]}]`)
	if err != nil || len(got) != 2 {
		t.Fatalf("rooms = %+v, %v", got, err)
	}
	a, b := got[0], got[1]
	if a.Name != "a.test-3000" || a.MemberCount != 2 || len(a.Members) != 2 || !a.Locked || !a.Recording || a.RunTime != 70 || a.WaitingForModerator {
		t.Errorf("first room = %+v", a)
	}
	want := models.LiveConferenceMember{ID: 3, UUID: "340f", CallerIDName: "Front Desk", CallerIDNumber: "1001",
		Talking: true, Floor: true, Moderator: true, EnergyLevel: 100, Seconds: 70}
	if a.Members[0] != want {
		t.Errorf("first member = %+v, want %+v", a.Members[0], want)
	}
	if !a.Members[1].Muted || a.Members[1].Deaf {
		t.Errorf("second member = %+v, want muted only", a.Members[1])
	}
	if !b.WaitingForModerator || !b.Members[0].Deaf || b.Locked {
		t.Errorf("second room = %+v", b)
	}
	if got, err := parseRooms("[]"); err != nil || len(got) != 0 {
		t.Errorf("no rooms parsed as %+v, %v", got, err)
	}
}

func played(apps []string) string {
	var out []string
	for _, a := range apps {
		if !strings.HasPrefix(a, "read ") && !strings.HasPrefix(a, "hangup") {
			out = append(out, a)
		}
	}
	return strings.Join(out, ", ")
}

func TestEntering(t *testing.T) {
	const joined = "conference a.test-3000@room-1"
	const denied = "playback ivr/ivr-access_denied.wav"
	wrong := strings.Repeat("playback ivr/ivr-that_was_an_invalid_entry.wav, ", 3)
	cases := []struct {
		name  string
		conf  models.Conference
		in    int
		state string
		pin   string
		want  string
	}{
		{"moderator PIN only, none entered", models.Conference{ModeratorPIN: "9999"}, 0, "", "", joined},
		{"moderator PIN only, wrong one", models.Conference{ModeratorPIN: "9999"}, 0, "", "1", wrong + denied},
		{"PIN, none entered", models.Conference{PIN: "1111"}, 0, "", "", wrong + denied},
		{"locked", models.Conference{}, 1, `"locked":true,`, "", "playback conference/conf-is-locked.wav"},
		{"one there", models.Conference{AnnounceCount: true}, 1, "", "", "playback conference/conf-one_other_person_conference.wav, " + joined},
		{"three there", models.Conference{AnnounceCount: true}, 3, "", "", "say en number pronounced 3, playback conference/conf-other_persons_conference.wav, " + joined},
		{"first in", models.Conference{AnnounceCount: true}, 0, "", "", joined},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sw := &fakeSwitch{rooms: map[string]int{}, state: c.state}
			if c.in > 0 {
				sw.rooms["a.test-3000"] = c.in
			}
			s := newService(t, sw, models.Conference{})
			// Not in newService: GORM would insert the default for false.
			if err := s.db.Model(&models.Conference{}).Where("id = 1").Updates(map[string]interface{}{
				"pin": c.conf.PIN, "moderator_pin": c.conf.ModeratorPIN, "announce_count": c.conf.AnnounceCount}).Error; err != nil {
				t.Fatal(err)
			}
			if got := played(dialIn(t, s, c.pin)); got != c.want {
				t.Errorf("ran %q, want %q", got, c.want)
			}
		})
	}
}

// Sessions had no room, no people and no end but the last caller's.
func TestSessionHistory(t *testing.T) {
	s := newService(t, &fakeSwitch{rooms: map[string]int{}}, models.Conference{ModeratorPIN: "9999"})
	var conf models.Conference
	s.db.First(&conf)
	get := func() (out models.ConferenceSession) {
		s.db.Preload("Participants").Order("id DESC").First(&out)
		return
	}
	apps := dialInUntil(t, s, "9999", func() {
		if ses := get(); ses.ConferenceID != conf.ID || ses.MemberCount != 1 || ses.EndTime != nil || len(ses.Participants) != 1 || !ses.Participants[0].Moderator {
			t.Errorf("while in: %+v", ses)
		}
		other, err := s.join(&conf, "a.test-3000", &models.ConferenceParticipant{UUID: "call-2"})
		if err != nil {
			t.Fatal(err)
		}
		s.leave(other, "call-2")
		if ses := get(); ses.ID != other.ID || ses.MemberCount != 1 || ses.EndTime != nil {
			t.Errorf("after one of two left: %+v", ses)
		}
	})
	if last := apps[len(apps)-1]; !strings.HasPrefix(last, "hangup") {
		t.Errorf("last ran %q: a call removed from the room stays up", last)
	}
	ses := get()
	if ses.EndTime == nil || ses.MemberCount != 0 || ses.MaxMembers != 2 || ses.TotalJoins != 2 || ses.Participants[0].LeaveTime == nil {
		t.Errorf("after the last left: %+v", ses)
	}
	if next, err := s.join(&conf, "a.test-3000", &models.ConferenceParticipant{UUID: "call-3"}); err != nil || next.ID == ses.ID {
		t.Errorf("the next meeting went into the ended session: %+v, %v", next, err)
	}
}

// After a restart of the API nobody stores that callers left.
func TestSweepClosesWhatWasLeftOpen(t *testing.T) {
	sw := &fakeSwitch{rooms: map[string]int{"a.test-3000": 1}, uuids: []string{"here"}}
	s := newService(t, sw, models.Conference{})
	var conf models.Conference
	s.db.First(&conf)
	var ses *models.ConferenceSession
	for _, u := range []string{"here", "gone"} {
		var err error
		if ses, err = s.join(&conf, "a.test-3000", &models.ConferenceParticipant{UUID: u}); err != nil {
			t.Fatal(err)
		}
	}
	in := func() (n int64, ended bool) {
		s.db.Model(&models.ConferenceParticipant{}).Where("leave_time IS NULL").Count(&n)
		var got models.ConferenceSession
		s.db.First(&got, ses.ID)
		return n, got.EndTime != nil
	}
	s.sweep(time.Now())
	if n, ended := in(); n != 2 || ended {
		t.Errorf("someone still joining was closed: %d in, ended %v", n, ended)
	}
	s.sweep(time.Now().Add(time.Hour))
	if n, ended := in(); n != 1 || ended {
		t.Errorf("after one left: %d in, ended %v", n, ended)
	}
	sw.mu.Lock()
	delete(sw.rooms, "a.test-3000")
	sw.mu.Unlock()
	s.sweep(time.Now().Add(time.Hour))
	if n, ended := in(); n != 0 || !ended {
		t.Errorf("after all left: %d in, ended %v", n, ended)
	}
}

func TestRecordingARoom(t *testing.T) {
	sw := &fakeSwitch{rooms: map[string]int{"a.test-3000": 1}}
	s := newService(t, sw, models.Conference{})
	if err := s.StartRecording("a.test-3000"); err != ErrNotInUse {
		t.Errorf("no session: %v", err)
	}
	var conf models.Conference
	s.db.First(&conf)
	ses, err := s.join(&conf, "a.test-3000", &models.ConferenceParticipant{UUID: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.startRecording("a.test-3000", models.RecordingAutomatic); err != nil {
		t.Fatal(err)
	}
	var rec models.CallRecording
	if err := s.db.First(&rec).Error; err != nil || !rec.InProgress || rec.ConferenceID == nil || *rec.ConferenceID != conf.ID ||
		!strings.HasPrefix(rec.FilePath, models.CallRecordingsRoot+"/a.test/") {
		t.Fatalf("recording = %+v, %v", rec, err)
	}
	if cmds := strings.Join(sw.commands(), "\n"); !strings.Contains(cmds, "conference a.test-3000 recording start "+rec.FilePath) {
		t.Errorf("sent %q", cmds)
	}
	if err := s.StartRecording("a.test-3000"); err != ErrAlreadyRecording {
		t.Errorf("a second recording: %v", err)
	}
	s.leave(ses, "x")
	time.Sleep(fileGrace + 300*time.Millisecond)
	s.db.First(&rec, rec.ID)
	if rec.InProgress {
		t.Error("the recording is still going after the room emptied")
	}
}
