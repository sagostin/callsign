package handlers

import (
	"strings"
	"sync"
	"testing"
	"time"
)

type fsRecorder struct {
	mu   sync.Mutex
	cmds []string
	gone map[string]int // gateway -> status polls until "Invalid Gateway"

	profiles   map[string]bool // listed by "sofia status"
	slowStop   map[string]int  // profile -> status polls it stays listed after a stop
	failStarts map[string]int  // profile -> starts that fail to bind (never listed)
}

func withFakeFS(t *testing.T) *fsRecorder {
	r := &fsRecorder{gone: map[string]int{}, profiles: map[string]bool{}, slowStop: map[string]int{}, failStarts: map[string]int{}}
	origAPI, origConn := fsAPIFunc, fsConnected
	origPoll, origStop, origBind := profilePollInterval, profileStopWait, profileBindWindow
	profilePollInterval, profileStopWait, profileBindWindow = time.Millisecond, 200*time.Millisecond, 20*time.Millisecond
	fsAPIFunc = func(_ *Handler, cmd string) (string, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		if cmd == "sofia status" {
			out := "Name\tType\tData\tState\n"
			for name, listed := range r.profiles {
				if !listed {
					continue
				}
				out += "  " + name + "\tprofile\tsip:mod_sofia@10.0.0.1:5060\tRUNNING (0)\n"
				if r.slowStop[name] < 0 { // stopping: listed for a few more polls
					if r.slowStop[name]++; r.slowStop[name] == 0 {
						r.profiles[name] = false
					}
				}
			}
			return out + "1 profile\n", nil
		}
		if name, ok := strings.CutPrefix(cmd, "sofia profile "); ok {
			name, verb, _ := strings.Cut(name, " ")
			switch verb {
			case "stop":
				if n := r.slowStop[name]; n > 0 {
					r.slowStop[name] = -n
				} else {
					r.profiles[name] = false
				}
			case "start":
				if r.failStarts[name] > 0 {
					r.failStarts[name]--
				} else {
					r.profiles[name] = true
				}
			}
		}
		if strings.HasPrefix(cmd, "sofia status gateway ") {
			name := strings.TrimPrefix(cmd, "sofia status gateway ")
			if r.gone[name] > 0 {
				r.gone[name]--
				return "Name gw1\nState REGED\n", nil
			}
			return "Invalid Gateway!\n", nil
		}
		r.cmds = append(r.cmds, cmd)
		return "+OK\n", nil
	}
	fsConnected = func(*Handler) bool { return true }
	t.Cleanup(func() {
		fsAPIFunc, fsConnected = origAPI, origConn
		profilePollInterval, profileStopWait, profileBindWindow = origPoll, origStop, origBind
	})
	t.Cleanup(profileChanges.Wait) // runs first: changes finish against the fake
	return r
}

func (r *fsRecorder) wait(t *testing.T, n int) []string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		if len(r.cmds) >= n {
			out := append([]string(nil), r.cmds...)
			r.mu.Unlock()
			return out
		}
		r.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	t.Fatalf("got %d commands %v, want %d", len(r.cmds), r.cmds, n)
	return nil
}

func eq(t *testing.T, got, want []string) {
	t.Helper()
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("commands\n got: %v\nwant: %v", got, want)
	}
}

func TestGatewayUpdateKillsBeforeRescan(t *testing.T) {
	r := withFakeFS(t)
	r.gone["carrier"] = 2 // still loaded for two polls after killgw
	h := &Handler{}
	h.applyGatewayChange(&gatewayRef{"carrier", "external"}, &gatewayRef{"carrier2", "external2"})
	eq(t, r.wait(t, 2), []string{"sofia profile external killgw carrier", "sofia profile external2 rescan"})
}

func TestGatewayCreateAndDelete(t *testing.T) {
	r := withFakeFS(t)
	h := &Handler{}
	h.applyGatewayChange(nil, &gatewayRef{"gw", "external"})
	eq(t, r.wait(t, 1), []string{"sofia profile external rescan"})

	r2 := withFakeFS(t)
	h.applyGatewayChange(&gatewayRef{"gw", "external"}, nil)
	eq(t, r2.wait(t, 1), []string{"sofia profile external killgw gw"})
}

func TestProfileLifecycle(t *testing.T) {
	h := &Handler{}
	cases := []struct {
		name        string
		old, new    *profileRef
		want        []string
		wantRestart bool
	}{
		{"create", nil, &profileRef{"office", true}, []string{"reloadxml", "sofia profile office start"}, false},
		{"create disabled", nil, &profileRef{"office", false}, []string{"reloadxml"}, false},
		{"settings change", &profileRef{"office", true}, &profileRef{"office", true}, []string{"reloadxml", "sofia profile office rescan"}, true},
		{"rename", &profileRef{"office", true}, &profileRef{"branch", true}, []string{"sofia profile office stop", "reloadxml", "sofia profile branch start"}, false},
		{"disable", &profileRef{"office", true}, &profileRef{"office", false}, []string{"sofia profile office stop", "reloadxml"}, false},
		{"enable", &profileRef{"office", false}, &profileRef{"office", true}, []string{"reloadxml", "sofia profile office start"}, false},
		{"delete", &profileRef{"office", true}, nil, []string{"sofia profile office stop", "reloadxml"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := withFakeFS(t)
			if got := h.applyProfileChange(c.old, c.new); got != c.wantRestart {
				t.Errorf("restartRequired = %v, want %v", got, c.wantRestart)
			}
			eq(t, r.wait(t, len(c.want)), c.want)
		})
	}
}

func TestValidSofiaName(t *testing.T) {
	for _, ok := range []string{"external", "carrier_1", "voip.ms-a"} {
		if err := validSofiaName("gateway", ok); err != nil {
			t.Errorf("%q rejected: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "a b", "gw\napi shutdown", "x;y", strings.Repeat("a", 65)} {
		if err := validSofiaName("gateway", bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestProfileStopWaitsForMinimumUptime(t *testing.T) {
	var slept []time.Duration
	origSleep := profileRetrySleep
	profileRetrySleep = func(d time.Duration) { slept = append(slept, d) }
	t.Cleanup(func() { profileRetrySleep = origSleep })

	r := withFakeFS(t)
	stops := 0
	base := fsAPIFunc
	fsAPIFunc = func(h *Handler, cmd string) (string, error) {
		if cmd == "sofia profile office stop" {
			stops++
			if stops == 1 {
				base(h, cmd)
				return "Profile office must be up for at least 10 seconds to stop/restart.\nPlease wait 6 seconds\n", nil
			}
		}
		return base(h, cmd)
	}
	(&Handler{}).applyProfileChange(&profileRef{"office", true}, nil)
	eq(t, r.wait(t, 3), []string{"sofia profile office stop", "sofia profile office stop", "reloadxml"})
	if len(slept) != 1 || slept[0] != 7*time.Second {
		t.Fatalf("slept %v, want [7s]", slept)
	}
}

func TestSofiaTooYoungMessage(t *testing.T) {
	for msg, want := range map[string]string{
		"Profile x must be up for at least 10 seconds to stop/restart.\nPlease wait 6 seconds\n": "6",
		"Profile x must be up for at least 10 seconds to stop/restart.\nPlease wait 1 second\n":  "1",
	} {
		m := sofiaTooYoungRe.FindStringSubmatch(msg)
		if m == nil || m[1] != want {
			t.Errorf("%q: got %v, want %s", msg, m, want)
		}
	}
	if sofiaTooYoungRe.MatchString("stopping: office") {
		t.Error("matched a normal stop reply")
	}
}

func TestProfileRestart(t *testing.T) {
	cases := []struct {
		name               string
		running            bool
		slowStop, badBinds int
		want               []string
		wantErr            bool
	}{
		{"running", true, 0, 0, []string{"sofia profile office stop", "reloadxml", "sofia profile office start"}, false},
		{"slow to stop", true, 4, 0, []string{"sofia profile office stop", "reloadxml", "sofia profile office start"}, false},
		{"ports still in use once", true, 0, 1, []string{"sofia profile office stop", "reloadxml", "sofia profile office start", "sofia profile office start"}, false},
		{"ports never free", true, 0, 9, []string{"sofia profile office stop", "reloadxml", "sofia profile office start", "sofia profile office start", "sofia profile office start"}, true},
		{"stopped", false, 0, 0, []string{"reloadxml", "sofia profile office start"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := withFakeFS(t)
			r.profiles["office"] = c.running
			r.slowStop["office"] = c.slowStop
			r.failStarts["office"] = c.badBinds
			err := (&Handler{}).restartProfile("office")
			if (err != nil) != c.wantErr {
				t.Fatalf("err = %v, want error %v", err, c.wantErr)
			}
			eq(t, r.wait(t, len(c.want)), c.want)
			if r.profiles["office"] == c.wantErr {
				t.Fatalf("profile listed = %v at the end", r.profiles["office"])
			}
		})
	}
}

// A profile renamed onto the same ports is started only once the old one
// has gone.
func TestProfileRenameWaitsForOldProfile(t *testing.T) {
	r := withFakeFS(t)
	r.profiles["office"] = true
	r.slowStop["office"] = 3
	(&Handler{}).applyProfileChange(&profileRef{"office", true}, &profileRef{"branch", true})
	eq(t, r.wait(t, 3), []string{"sofia profile office stop", "reloadxml", "sofia profile branch start"})
	deadline := time.Now().Add(time.Second)
	for {
		r.mu.Lock()
		done := r.profiles["branch"] && !r.profiles["office"]
		r.mu.Unlock()
		if done {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("branch not running, or office still listed")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
