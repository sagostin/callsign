package servers

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"callsign/models"
)

func TestProblems(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { at := now.Add(-d); return &at }
	is := func(what string, list []Listed, d *Database, want ...string) {
		t.Helper()
		got := Problems(list, d, now)
		if len(got) != len(want) {
			t.Errorf("%s: %d problems, want %d: %+v", what, len(got), len(want), got)
			return
		}
		for i, w := range want {
			if name, text, _ := strings.Cut(w, ": "); got[i].Name != name || !strings.Contains(got[i].Text, text) {
				t.Errorf("%s: %+v, want %q", what, got[i], w)
			}
		}
	}
	main := Listed{Server: models.Server{Name: "a"}, State: "working"}
	standby := func(change func(*Listed)) []Listed {
		s := Listed{Server: models.Server{Name: "b", Standby: true, FilesAt: ago(time.Minute), LastSeen: now}, State: "waiting", Database: &Copy{Connected: true}}
		change(&s)
		return []Listed{main, s}
	}
	// Alone, with names left from before.
	is("alone", []Listed{main, {Server: models.Server{Name: "old"}, State: "lost"}}, nil)
	is("a good standby", standby(func(*Listed) {}), nil)
	is("one being set up", standby(func(s *Listed) { s.FilesAt = nil }), nil)
	is("silent", standby(func(s *Listed) { s.State, s.Database.Connected = "lost", false }), nil, "server/b/down: hasn't been heard from")
	is("not following", standby(func(s *Listed) { s.Database.Connected = false }), nil, "server/b/database: doesn't follow")
	is("behind", standby(func(s *Listed) { s.Database.Behind = 200 << 20 }), nil, "server/b/database: 100 MB")
	is("broken", standby(func(s *Listed) { s.State, s.Database.Broken = "lost", true }), nil, "server/b/database: Set it up again")
	is("replaced", standby(func(s *Listed) { s.Note = "a took over" }), nil, "server/b/note: a took over")
	is("files", standby(func(s *Listed) { s.FilesProblem = "disk full" }), nil, "server/b/files: disk full")
	is("old files", standby(func(s *Listed) { s.FilesAt = ago(2 * time.Hour) }), nil, "server/b/files: 31 December 2026, 10:00 UTC")

	shared := func(change func(a, b *Listed)) []Listed {
		a := Listed{Server: models.Server{Name: "a", Address: "a:8090"}, State: "working", Tenants: 2, Safe: &Safe{On: "b", At: ago(time.Minute)}}
		b := Listed{Server: models.Server{Name: "b", Address: "b:8090"}, State: "working", Tenants: 1, Safe: &Safe{On: "a", At: ago(time.Minute)}}
		change(&a, &b)
		return []Listed{a, b}
	}
	is("sharing", shared(func(a, b *Listed) {}), &Database{})
	is("one lost", shared(func(a, b *Listed) { b.State, a.NoCalls, a.Safe.Problem = "lost", []string{"b"}, "it doesn't answer" }), nil,
		"server/b/down: Its tenants (1) can't")
	is("one stopped", shared(func(a, b *Listed) { b.State = "stopped" }), nil, "server/b/down: was stopped")
	is("one emptied and stopped", shared(func(a, b *Listed) { b.State, b.Tenants = "stopped", 0 }), nil)
	is("no calls", shared(func(a, b *Listed) { a.NoCalls = []string{"b"} }), nil, "server/a/calls: a can't send calls to b")
	is("copies", shared(func(a, b *Listed) { a.Safe.Problem, b.Safe.At = "no room", ago(2*time.Hour) }), nil,
		"server/a/files: no room", "server/b/files: brought up to date 31")
	both := shared(func(a, b *Listed) {})
	hosts := func(state string) []DatabaseHost { return []DatabaseHost{{"x", "main"}, {"y", state}} }
	is("database copied", both, &Database{Hosts: hosts("copy"), Copy: &Copy{Connected: true}})
	is("copy being set up", both, &Database{Hosts: hosts("other")})
	is("copy away", both, &Database{Hosts: hosts("lost"), Copy: &Copy{}}, "database: y doesn't answer")
	is("copy not following", both, &Database{Copy: &Copy{}}, "database: doesn't follow")
	is("old one back", both, &Database{Hosts: hosts("outdated")}, "database: out of date")
}

func TestAlerts(t *testing.T) {
	db := open(t)
	if err := db.AutoMigrate(&models.ServerAlert{}, &models.User{}); err != nil {
		t.Fatal(err)
	}
	off := models.User{Username: "off", Email: "off@example.test", Role: models.RoleSystemAdmin}
	for _, u := range []*models.User{{Username: "one", Email: "one@example.test", Role: models.RoleSystemAdmin, Enabled: true},
		{Username: "tenant", Email: "tenant@example.test", Role: models.RoleTenantAdmin, Enabled: true}, &off} {
		if err := db.Create(u).Error; err != nil {
			t.Fatal(err)
		}
	}
	db.Model(&off).Update("enabled", false)
	var sent []string
	var refuse error
	a := &Alerts{DB: db, URL: "https://pbx.example", Send: func(to, subject, body string) error {
		if refuse != nil {
			return refuse
		}
		sent = append(sent, to+" | "+subject+" | "+body)
		return nil
	}}
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	down, files := Problem{"server/b/down", "b is down."}, Problem{"server/a/files", "no room."}
	// minutes passes them one at a time, and returns what was sent.
	minutes := func(n int, p ...Problem) string {
		sent = nil
		for range n {
			now = now.Add(time.Minute)
			a.follow(append([]Problem{}, p...), now)
		}
		return strings.Join(sent, "\n")
	}
	if got := minutes(4, down) + minutes(8); got != "" {
		t.Errorf("told of a short one: %s", got)
	}
	got := minutes(10, down)
	if len(sent) != 1 || !strings.HasPrefix(got, "one@example.test | CallSign: a problem with the servers | b is down.") || !strings.Contains(got, "https://pbx.example/system/infrastructure") {
		t.Errorf("sent %d: %s", len(sent), got)
	}
	// It comes and goes: still the same one.
	if got := minutes(3) + minutes(3, down) + minutes(4); got != "" {
		t.Errorf("told again: %s", got)
	}
	refuse = errors.New("mail server down")
	minutes(9, files)
	refuse = nil
	if got := minutes(3, files); len(sent) != 1 || !strings.Contains(got, "no room.") || !strings.Contains(got, "No longer the case:\n\n- b is down.") {
		t.Errorf("after the mail server was back: %d, %s", len(sent), got)
	}
	if got := minutes(8); len(sent) != 1 || !strings.Contains(got, "problem with the servers is over") {
		t.Errorf("over: %s", got)
	}
	var left int64
	if db.Model(&models.ServerAlert{}).Count(&left); left != 0 {
		t.Errorf("%d rows left", left)
	}
	// Seen just before nobody looked for an hour: that hour doesn't count.
	minutes(1, down)
	now = now.Add(time.Hour)
	if got := minutes(4, down); got != "" {
		t.Errorf("counted time nobody looked: %s", got)
	}
}

func TestStandbyTellsOfTheWorkingServer(t *testing.T) {
	ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	told := make(chan string, 9)
	m := &Member{name: "b", alertAfter: 60 * time.Millisecond, Tell: func(subject, body string) error { told <- subject + " | " + body; return nil }}
	up := make(chan bool, 1)
	up <- true
	working := true
	go m.watchWorking(ctx, 5*time.Millisecond, func(context.Context) (string, bool) {
		select {
		case working = <-up:
		default:
		}
		if !working {
			return "", false
		}
		return "a", true
	})
	time.Sleep(100 * time.Millisecond)
	next := func(want string) {
		t.Helper()
		select {
		case got := <-told:
			if !strings.Contains(got, want) {
				t.Errorf("told %q, want %q", got, want)
			}
		case <-ctx.Done():
			t.Fatalf("not told %q", want)
		}
	}
	if len(told) != 0 {
		t.Error("told while it works")
	}
	up <- false
	next("b, the standby, hasn't heard from a since")
	time.Sleep(100 * time.Millisecond)
	if len(told) != 0 {
		t.Error("told twice")
	}
	up <- true
	next("the working server is back")
}
