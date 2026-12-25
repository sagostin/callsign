package livemedia

import (
	"encoding/binary"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"callsign/models"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const callA = "7e1a0c55-0000-4000-8000-0000000000a1"
const callB = "7e1a0c55-0000-4000-8000-0000000000b2"

// fakeESL answers like FreeSWITCH and records the commands.
type fakeESL struct {
	mu    sync.Mutex
	cmds  []string
	alive map[string]bool
	fail  string // a start reply that isn't +OK
}

func (f *fakeESL) API(cmd string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cmds = append(f.cmds, cmd)
	switch {
	case strings.HasPrefix(cmd, "uuid_exists "):
		return fmt.Sprint(f.alive[strings.TrimPrefix(cmd, "uuid_exists ")]), nil
	case strings.Contains(cmd, " start ") && f.fail != "":
		return f.fail, nil
	}
	return "+OK Success", nil
}

func (f *fakeESL) last() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.cmds) == 0 {
		return ""
	}
	return f.cmds[len(f.cmds)-1]
}

func (f *fakeESL) all() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.cmds...)
}

// timers holds the manager's delayed functions until a test runs them.
type timers struct {
	mu  sync.Mutex
	fns []func()
}

func (t *timers) after(_ time.Duration, fn func()) *time.Timer {
	t.mu.Lock()
	t.fns = append(t.fns, fn)
	t.mu.Unlock()
	return time.NewTimer(time.Hour)
}

func (t *timers) runAll() {
	t.mu.Lock()
	fns := t.fns
	t.fns = nil
	t.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

type fixture struct {
	db  *gorm.DB
	esl *fakeESL
	m   *Manager
	tm  *timers
	now time.Time
}

func newFixture(t *testing.T, tenantMax, serverMax int) *fixture {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.LiveStream{}); err != nil {
		t.Fatal(err)
	}
	f := &fixture{db: db, esl: &fakeESL{alive: map[string]bool{}}, tm: &timers{}, now: time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)}
	f.m = New(Config{DB: db, ESL: f.esl, URL: "ws://127.0.0.1:8080/api/live-media", ServerMax: serverMax,
		TenantMax: func(uint) int { return tenantMax }})
	f.m.now = func() time.Time { return f.now }
	f.m.after = f.tm.after
	return f
}

var startRe = regexp.MustCompile(`^uuid_ws_bridge (\S+) start ws://127\.0\.0\.1:8080/api/live-media/([0-9a-f]{64}) stereo 16000 \{"tenant_id":(\d+)\}$`)

// token reads the token from the last start command.
func (f *fixture) token(t *testing.T) string {
	t.Helper()
	m := startRe.FindStringSubmatch(f.esl.last())
	if m == nil {
		t.Fatalf("last command isn't a start: %q", f.esl.last())
	}
	return m[2]
}

func (f *fixture) state(callUUID string) string {
	var r models.LiveStream
	if f.db.Where("call_uuid = ?", callUUID).First(&r).Error != nil {
		return "none"
	}
	return r.State
}

func TestStartAndLimits(t *testing.T) {
	f := newFixture(t, 1, 0)
	if err := f.m.Start(1, "bad uuid; hupall", "user"); !errors.Is(err, ErrBadCall) {
		t.Fatalf("bad call id: %v", err)
	}
	if err := f.m.Start(1, callA, "user"); err != nil {
		t.Fatal(err)
	}
	if m := startRe.FindStringSubmatch(f.esl.last()); m == nil || m[1] != callA || m[3] != "1" {
		t.Fatalf("start command = %q", f.esl.last())
	}
	if f.state(callA) != models.LiveStreamStarting {
		t.Fatalf("row state = %s", f.state(callA))
	}
	if err := f.m.Start(1, callA, "user"); !errors.Is(err, ErrStreaming) {
		t.Fatalf("second start: %v", err)
	}
	if err := f.m.Start(1, callB, "user"); !errors.Is(err, ErrTenantLimit) {
		t.Fatalf("over the tenant's limit: %v", err)
	}

	off := newFixture(t, 0, 0)
	if err := off.m.Start(1, callA, "user"); !errors.Is(err, ErrOff) {
		t.Fatalf("plan without live: %v", err)
	}
	server := newFixture(t, 5, 1)
	server.m.Start(1, callA, "user")
	if err := server.m.Start(2, callB, "user"); !errors.Is(err, ErrServerLimit) {
		t.Fatalf("over the server's cap: %v", err)
	}
	none := newFixture(t, 5, 0)
	none.m.cfg.Available = func() bool { return false }
	if err := none.m.Start(1, callA, "user"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("no module: %v", err)
	}
}

func TestStartRefusedByFreeSWITCH(t *testing.T) {
	f := newFixture(t, 1, 0)
	f.esl.fail = "-ERR Operation Failed"
	if err := f.m.Start(1, callA, "user"); err == nil || !strings.Contains(err.Error(), "Operation Failed") {
		t.Fatalf("err = %v", err)
	}
	if f.state(callA) != "none" || streaming(f.m.Active(1)) != 0 {
		t.Fatal("a refused start kept its row or slot")
	}
	f.esl.fail = ""
	if err := f.m.Start(1, callA, "user"); err != nil {
		t.Fatalf("the slot wasn't freed: %v", err)
	}
}

func TestClaim(t *testing.T) {
	f := newFixture(t, 2, 0)
	f.m.Start(1, callA, "user")
	tok := f.token(t)

	if _, err := f.m.Claim("nope", callA, "16000", "stereo"); !errors.Is(err, ErrToken) {
		t.Fatal("an unknown token was accepted")
	}
	if _, err := f.m.Claim(tok, callB, "16000", "stereo"); !errors.Is(err, ErrToken) {
		t.Fatal("a token was accepted for another call")
	}
	s, err := f.m.Claim(tok, callA, "16000", "stereo")
	if err != nil || s.TenantID != 1 || s.CallUUID != callA {
		t.Fatalf("claim: %v %+v", err, s)
	}
	if f.state(callA) != models.LiveStreamStreaming {
		t.Fatalf("row state = %s", f.state(callA))
	}
	if _, err := f.m.Claim(tok, callA, "16000", "stereo"); !errors.Is(err, ErrToken) {
		t.Fatal("a token was used twice")
	}

	// Late
	f.m.Start(1, callB, "user")
	late := f.token(t)
	f.now = f.now.Add(connectWithin + time.Second)
	if _, err := f.m.Claim(late, callB, "16000", "stereo"); !errors.Is(err, ErrToken) {
		t.Fatal("a late token was accepted")
	}
}

func TestClaimWrongFormat(t *testing.T) {
	f := newFixture(t, 1, 0)
	f.m.Start(1, callA, "user")
	if _, err := f.m.Claim(f.token(t), callA, "8000", "mono"); !errors.Is(err, ErrToken) {
		t.Fatal("8 kHz mono was accepted")
	}
	if f.state(callA) != models.LiveStreamFailed || streaming(f.m.Active(1)) != 0 {
		t.Fatalf("state = %s, active = %d", f.state(callA), streaming(f.m.Active(1)))
	}
}

func TestExpire(t *testing.T) {
	f := newFixture(t, 1, 0)
	f.m.Start(1, callA, "user")
	f.tm.runAll() // the connect deadline passes with no socket
	if f.state(callA) != models.LiveStreamFailed || streaming(f.m.Active(1)) != 0 {
		t.Fatalf("state = %s, active = %d", f.state(callA), streaming(f.m.Active(1)))
	}
}

type recorder struct {
	mu    sync.Mutex
	pcm   [2][]int16
	ended int
}

func (r *recorder) Begin(*Stream) Tracks { return r }
func (r *recorder) Audio(track int, pcm []int16) {
	r.mu.Lock()
	r.pcm[track] = append(r.pcm[track], pcm...)
	r.mu.Unlock()
}
func (r *recorder) End() { r.mu.Lock(); r.ended++; r.mu.Unlock() }

// stereo makes interleaved L16 of n sample pairs: left i, right -i.
func stereo(from, n int) []byte {
	b := make([]byte, 0, n*4)
	for i := from; i < from+n; i++ {
		b = binary.LittleEndian.AppendUint16(b, uint16(int16(i)))
		b = binary.LittleEndian.AppendUint16(b, uint16(int16(-i)))
	}
	return b
}

// frames replays frames, then reports the socket closed.
func frames(fs ...[]byte) func() (int, []byte, error) {
	i := 0
	return func() (int, []byte, error) {
		if i >= len(fs) {
			return 0, nil, errors.New("closed")
		}
		i++
		if i == 1 {
			return TextFrame, fs[0], nil
		}
		return BinaryFrame, fs[i-1], nil
	}
}

func TestServeSplitsTracks(t *testing.T) {
	f := newFixture(t, 1, 0)
	rec := &recorder{}
	f.m.SetConsumer(rec)
	f.m.Start(1, callA, "user")
	s, _ := f.m.Claim(f.token(t), callA, "16000", "stereo")

	// 320 sample pairs across frames that split a pair (and a sample).
	all := stereo(1, 320)
	f.esl.alive[callA] = true
	f.m.Serve(s, frames([]byte(`{"tenant_id":1}`), all[:7], all[7:643], all[643:]))

	if rec.ended != 1 || len(rec.pcm[0]) != 320 || len(rec.pcm[1]) != 320 {
		t.Fatalf("ended %d, tracks %d/%d", rec.ended, len(rec.pcm[0]), len(rec.pcm[1]))
	}
	for i := 0; i < 320; i++ {
		if rec.pcm[0][i] != int16(i+1) || rec.pcm[1][i] != int16(-(i+1)) {
			t.Fatalf("sample %d = %d/%d", i, rec.pcm[0][i], rec.pcm[1][i])
		}
	}
	if s.Seconds() != 0.02 {
		t.Fatalf("seconds = %v", s.Seconds())
	}
}

func TestDroppedSocketStartsAgain(t *testing.T) {
	f := newFixture(t, 1, 0)
	f.m.Start(1, callA, "user")
	s, _ := f.m.Claim(f.token(t), callA, "16000", "stereo")
	f.esl.alive[callA] = true
	f.m.Serve(s, frames([]byte("{}"))) // the socket drops mid-call

	f.tm.runAll()
	cmds := f.esl.all()
	if len(cmds) < 3 || cmds[len(cmds)-2] != "uuid_ws_bridge "+callA+" stop" || startRe.FindStringSubmatch(cmds[len(cmds)-1]) == nil {
		t.Fatalf("commands after the drop: %q", cmds)
	}
	// The new token works; the call still holds one slot.
	if _, err := f.m.Claim(f.token(t), callA, "16000", "stereo"); err != nil {
		t.Fatal(err)
	}
	if n := len(f.m.Active(1)); n != 1 {
		t.Fatalf("active = %d", n)
	}
}

func TestDropAfterHangupDoesNothing(t *testing.T) {
	f := newFixture(t, 1, 0)
	f.m.Start(1, callA, "user")
	s, _ := f.m.Claim(f.token(t), callA, "16000", "stereo")
	f.m.Hangup(callA)
	n := len(f.esl.all())
	f.m.Serve(s, frames([]byte("{}")))
	f.tm.runAll()
	if len(f.esl.all()) != n || f.state(callA) != "none" {
		t.Fatalf("after hangup: %q, row %s", f.esl.all()[n:], f.state(callA))
	}
}

func TestStop(t *testing.T) {
	f := newFixture(t, 1, 0)
	f.m.Start(1, callA, "user")
	if err := f.m.Stop(callA); err != nil {
		t.Fatal(err)
	}
	if f.esl.last() != "uuid_ws_bridge "+callA+" stop" || f.state(callA) != "none" || streaming(f.m.Active(1)) != 0 {
		t.Fatalf("after stop: %q, row %s", f.esl.last(), f.state(callA))
	}
}

func TestErrorEventFailsAWaitingStream(t *testing.T) {
	f := newFixture(t, 1, 0)
	f.m.Start(1, callA, "user")
	f.m.Event("mod_ws_bridge::error", callA, `{"status":"error"}`)
	if f.state(callA) != models.LiveStreamFailed || streaming(f.m.Active(1)) != 0 {
		t.Fatalf("state = %s", f.state(callA))
	}
}

func TestRecover(t *testing.T) {
	f := newFixture(t, 5, 0)
	// Rows left by an API that restarted: one call still up, one gone,
	// one that had failed.
	for _, r := range []models.LiveStream{
		{TenantID: 1, CallUUID: callA, State: models.LiveStreamStreaming, StartedBy: "automatic"},
		{TenantID: 1, CallUUID: callB, State: models.LiveStreamStreaming},
		{TenantID: 2, CallUUID: "7e1a0c55-0000-4000-8000-0000000000c3", State: models.LiveStreamFailed},
	} {
		f.db.Create(&r)
	}
	f.esl.alive[callA] = true
	f.m.Recover()

	if f.state(callB) != "none" {
		t.Fatal("a call that ended kept its row")
	}
	if f.state("7e1a0c55-0000-4000-8000-0000000000c3") != models.LiveStreamFailed {
		t.Fatal("a failed row was touched")
	}
	var tok string
	cmds := f.esl.all()
	for i, c := range cmds {
		if m := startRe.FindStringSubmatch(c); m != nil && m[1] == callA && i > 0 && cmds[i-1] == "uuid_ws_bridge "+callA+" stop" {
			tok = m[2]
		}
	}
	if tok == "" {
		t.Fatalf("no stop and start for the call that's up: %q", cmds)
	}
	if _, err := f.m.Claim(tok, callA, "16000", "stereo"); err != nil {
		t.Fatal(err)
	}
	if a := f.m.Active(1); len(a) != 1 || a[0].StartedBy != "automatic" {
		t.Fatalf("active = %+v", a)
	}
	// Running again while it streams changes nothing.
	n := len(f.esl.all())
	f.m.Recover()
	if got := f.esl.all()[n:]; len(got) != 1 || !strings.HasPrefix(got[0], "uuid_exists") {
		t.Fatalf("second recover sent %q", got)
	}
}

// streaming counts the streams that are starting or streaming, leaving out
// failed ones (which Active lists until the call ends).
func streaming(a []Info) int {
	n := 0
	for _, i := range a {
		if i.State != models.LiveStreamFailed {
			n++
		}
	}
	return n
}
