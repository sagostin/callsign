package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"callsign/database"
)

type fakeDatabases struct {
	states   []database.State
	promoted string
}

func (f *fakeDatabases) States(context.Context) []database.State { return f.states }
func (f *fakeDatabases) Outdated(s database.State) bool          { return s.Timeline == 1 && !s.Following }
func (f *fakeDatabases) Promote(_ context.Context, h string) error {
	f.promoted = h
	return nil
}

func TestTakeoverDatabase(t *testing.T) {
	at := time.Now().Add(-time.Minute)
	lost := database.State{Host: "a", Err: errors.New("gone")}
	copy := database.State{Host: "b", Following: true, Timeline: 2, Changed: &at}
	works := database.State{Host: "a", Timeline: 2}
	old := database.State{Host: "a", Timeline: 1}
	for name, c := range map[string]struct {
		states     []database.State
		yes, force bool
		typed      string
		code       int
		promoted   string
		says       string
	}{
		"lost":            {[]database.State{lost, copy}, false, false, "TAKEOVER\n", 0, "b", "1m0s ago"},
		"not confirmed":   {[]database.State{lost, copy}, false, false, "yes\n", 1, "", "nothing was changed"},
		"still works":     {[]database.State{works, copy}, true, false, "", 1, "", "stop it first"},
		"by force":        {[]database.State{works, copy}, true, true, "", 0, "b", "b is the main database now"},
		"an old one back": {[]database.State{old, copy}, true, false, "", 0, "b", "a: out of date"},
		"no copy":         {[]database.State{lost, {Host: "b", Err: errors.New("gone")}}, true, true, "", 1, "", "no copy"},
	} {
		t.Run(name, func(t *testing.T) {
			f := &fakeDatabases{states: c.states}
			var out bytes.Buffer
			if code := takeoverDatabase(f, c.yes, c.force, strings.NewReader(c.typed), &out); code != c.code || f.promoted != c.promoted || !strings.Contains(out.String(), c.says) {
				t.Errorf("code %d, promoted %q:\n%s", code, f.promoted, out.String())
			}
		})
	}
}
