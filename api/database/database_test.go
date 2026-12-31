package database

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"testing"
)

func primary(host, system string, timeline int64) State {
	return State{Host: host, System: system, Timeline: timeline}
}

func following(host string) State {
	return State{Host: host, System: "x", Timeline: 1, Following: true}
}
func gone(host string) State { return State{Host: host, Err: errors.New("no route")} }

func TestPick(t *testing.T) {
	for name, c := range map[string]struct {
		states  []State
		known   seen
		current string
		want    string // the host, or "!" and part of the error
	}{
		"the main one":                        {[]State{primary("a", "x", 1), following("b")}, seen{}, "", "a"},
		"listed second":                       {[]State{following("a"), primary("b", "x", 2)}, seen{}, "", "b"},
		"the copy took over":                  {[]State{gone("a"), primary("b", "x", 2)}, seen{"x", 1}, "a", "b"},
		"the old one is back":                 {[]State{primary("a", "x", 1), primary("b", "x", 2)}, seen{}, "", "b"},
		"only the old one answers":            {[]State{primary("a", "x", 1), gone("b")}, seen{"x", 2}, "b", "!out of date"},
		"no takeover yet":                     {[]State{gone("a"), following("b")}, seen{"x", 1}, "a", "!hasn't taken over"},
		"a new, empty database":               {[]State{gone("a"), primary("b", "y", 1)}, seen{}, "", "!never was a copy"},
		"another database":                    {[]State{gone("a"), primary("b", "y", 7)}, seen{"x", 1}, "a", "!another database"},
		"two that have nothing to do":         {[]State{primary("a", "x", 1), primary("b", "y", 3)}, seen{}, "", "!different databases"},
		"back at the first, a second time on": {[]State{primary("a", "x", 3), primary("b", "x", 2)}, seen{"x", 2}, "b", "a"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := pick(c.states, c.known, c.current)
			if want, bad := strings.CutPrefix(c.want, "!"); bad {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("got %v, %v", got.Host, err)
				}
			} else if err != nil || got.Host != want {
				t.Fatalf("got %q, %v", got.Host, err)
			}
		})
	}
}

func TestTheLatestIsRememberedAndOldConnectionsClosed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "database.json")
	open := func() *Set {
		d, err := New(Settings{Hosts: []string{"a", "b"}, Seen: path})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	d := open()
	now := map[string]State{"a": primary("a", "x", 1), "b": following("b")}
	d.ask = func(_ context.Context, h string) State { return now[h] }
	if err := d.Find(context.Background()); err != nil || d.Current() != "a" {
		t.Fatal(d.Current(), err)
	}
	mine, other := net.Pipe()
	defer other.Close()
	d.conns[mine] = "a"

	now = map[string]State{"a": primary("a", "x", 1), "b": primary("b", "x", 2)}
	if err := d.Look(context.Background()); err != nil || d.Current() != "b" {
		t.Fatal(d.Current(), err)
	}
	if _, err := mine.Write([]byte("x")); err == nil {
		t.Error("the connection to the old database is still open")
	}
	if !d.Outdated(now["a"]) || d.Outdated(now["b"]) {
		t.Error("which one is out of date")
	}

	// After a restart, with only the old one there.
	d = open()
	d.ask = func(_ context.Context, h string) State { return map[string]State{"a": now["a"], "b": gone("b")}[h] }
	if err := d.Look(context.Background()); err == nil || d.Current() != "" {
		t.Fatalf("used %q", d.Current())
	}
}
