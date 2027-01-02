// Package livemedia streams a call's audio from FreeSWITCH to CallSign while
// the call is up, through mod_ws_bridge (docs/LIVE_TRANSCRIPTION_DESIGN.md).
//
// The manager starts a stream over ESL with a one-time token in the URL,
// accepts the module's WebSocket for it, splits the stereo audio into the two
// parties' tracks and hands them to a Consumer (live transcription). It keeps
// a row per stream so streams can be started again after the API or
// FreeSWITCH restarts, and enforces the tenant's and the server's limits.
package livemedia

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"callsign/models"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// Rate is the sample rate streams are asked for (what speech providers want).
const Rate = 16000

// Tracks of a stereo stream. Left is what the call leg the stream is on
// receives (its own party); right is what is sent to it (the other party).
const (
	TrackLeft  = 0
	TrackRight = 1
)

var (
	// ErrUnavailable: FreeSWITCH has no mod_ws_bridge, or isn't connected.
	ErrUnavailable = errors.New("live transcription isn't available: FreeSWITCH has no mod_ws_bridge loaded")
	// ErrOff: the tenant has turned live transcription off.
	ErrOff = errors.New("live transcription is off for this tenant")
	// ErrPlan: the tenant's plan allows no live streams.
	ErrPlan = errors.New("the plan's number of calls transcribed live at once is 0")
	// ErrTenantLimit: the tenant already streams as many calls as it may.
	ErrTenantLimit = errors.New("the tenant is already streaming as many calls as its plan allows")
	// ErrServerLimit: the server already streams as many calls as it may.
	ErrServerLimit = errors.New("this server is already streaming as many calls as it allows")
	// ErrStreaming: the call is already streaming.
	ErrStreaming = errors.New("the call is already streaming")
	// ErrBadCall: the call id isn't one FreeSWITCH could have made.
	ErrBadCall = errors.New("not a call id")
	// ErrToken: the socket's token is unknown, used, late or for another call.
	ErrToken = errors.New("unknown or expired stream token")
)

// connectWithin is how long FreeSWITCH has to open the socket once a
// stream is started.
const connectWithin = 30 * time.Second

// maxRestarts is how often a stream whose socket drops mid-call is started
// again before it is left failed.
const maxRestarts = 3

var callUUIDRe = regexp.MustCompile(`^[0-9A-Za-z-]{8,64}$`)

// ESL is what the manager needs from FreeSWITCH's event socket.
type ESL interface {
	API(cmd string) (string, error)
}

// Consumer takes streams' audio (live transcription).
type Consumer interface {
	// Begin is called when a stream's socket is accepted.
	Begin(s *Stream) Tracks
}

// Tracks takes one stream's audio.
type Tracks interface {
	// Audio is 16 kHz mono samples of one track (TrackLeft or TrackRight).
	// It runs on the socket's goroutine and must not block for long.
	Audio(track int, pcm []int16)
	// End is called once, when the socket closes.
	End()
}

// Stream is one call's audio socket.
type Stream struct {
	TenantID  uint
	CallUUID  string
	StartedAt time.Time

	samples atomic.Int64 // per track
}

// Seconds is the audio received so far (per track).
func (s *Stream) Seconds() float64 {
	return float64(s.samples.Load()) / Rate
}

// call is a stream starting (waiting for its socket) or streaming.
type call struct {
	tenantID  uint
	startedBy string
	token     string // "" once used
	deadline  time.Time
	stream    *Stream
	restarts  int
	timer     *time.Timer
}

// Config is what the manager is built from.
type Config struct {
	DB  *gorm.DB
	ESL ESL
	// URL is where FreeSWITCH opens the socket, without the token
	// (ws://127.0.0.1:8080/api/live-media).
	URL string
	// ServerMax caps streams on this server; 0 means no cap.
	ServerMax int
	// Available reports whether FreeSWITCH has mod_ws_bridge.
	Available func() bool
	// TenantMax is the tenant's limit on streams: 0 when the tenant has
	// live transcription off, less when its plan has none.
	TenantMax func(tenantID uint) int
	// Consumer takes the audio; nil throws it away.
	Consumer Consumer
}

// Manager starts, accepts and tracks live media streams.
type Manager struct {
	cfg Config
	now func() time.Time
	// after runs fn after d (time.AfterFunc; tests replace it).
	after func(d time.Duration, fn func()) *time.Timer

	mu     sync.Mutex
	calls  map[string]*call  // by call uuid
	tokens map[string]string // token -> call uuid
}

// New makes a manager.
func New(cfg Config) *Manager {
	if cfg.Available == nil {
		cfg.Available = func() bool { return true }
	}
	if cfg.TenantMax == nil {
		cfg.TenantMax = func(tenantID uint) int {
			s := models.TranscriptionSettingsFor(cfg.DB, tenantID)
			if s.LiveMode == models.TranscribeOff {
				return 0 // the tenant turned it off
			}
			if s.LiveMaxStreams <= 0 {
				return -1
			}
			return s.LiveMaxStreams
		}
	}
	return &Manager{
		cfg:    cfg,
		now:    time.Now,
		after:  time.AfterFunc,
		calls:  map[string]*call{},
		tokens: map[string]string{},
	}
}

// SetConsumer sets what takes the audio, for streams accepted from now on.
func (m *Manager) SetConsumer(c Consumer) {
	m.mu.Lock()
	m.cfg.Consumer = c
	m.mu.Unlock()
}

// Start streams a call's audio. by says who asked ("automatic", "user",
// "api"). The caller has checked the call is the tenant's.
func (m *Manager) Start(tenantID uint, callUUID, by string) error {
	// Copies: Fiber's request strings point into buffers it reuses, and
	// these are kept as map keys.
	callUUID, by = strings.Clone(callUUID), strings.Clone(by)
	if !callUUIDRe.MatchString(callUUID) {
		return ErrBadCall
	}
	if !m.cfg.Available() {
		return ErrUnavailable
	}
	limit := m.cfg.TenantMax(tenantID)
	if limit < 0 {
		return ErrPlan
	}
	if limit == 0 {
		return ErrOff
	}

	m.mu.Lock()
	if _, ok := m.calls[callUUID]; ok {
		m.mu.Unlock()
		return ErrStreaming
	}
	n := 0
	for _, c := range m.calls {
		if c.tenantID == tenantID {
			n++
		}
	}
	switch {
	case n >= limit:
		m.mu.Unlock()
		return ErrTenantLimit
	case m.cfg.ServerMax > 0 && len(m.calls) >= m.cfg.ServerMax:
		m.mu.Unlock()
		return ErrServerLimit
	}
	c := &call{tenantID: tenantID, startedBy: by}
	m.calls[callUUID] = c
	m.mu.Unlock()

	row := models.LiveStream{TenantID: tenantID, CallUUID: callUUID, StartedBy: by,
		StartedAt: m.now(), State: models.LiveStreamStarting}
	m.cfg.DB.Where("call_uuid = ?", callUUID).Delete(&models.LiveStream{})
	if err := m.cfg.DB.Create(&row).Error; err != nil {
		m.forget(callUUID)
		return fmt.Errorf("couldn't record the stream: %w", err)
	}
	if err := m.open(callUUID, c); err != nil {
		m.forget(callUUID)
		m.cfg.DB.Where("call_uuid = ?", callUUID).Delete(&models.LiveStream{})
		return err
	}
	return nil
}

// open gives the call a fresh token and asks FreeSWITCH to connect.
func (m *Manager) open(callUUID string, c *call) error {
	token, err := newToken()
	if err != nil {
		return err
	}
	m.mu.Lock()
	if m.calls[callUUID] != c {
		m.mu.Unlock()
		return ErrToken // stopped meanwhile
	}
	if c.token != "" {
		delete(m.tokens, c.token)
	}
	c.token = token
	c.deadline = m.now().Add(connectWithin)
	m.tokens[token] = callUUID
	if c.timer != nil {
		c.timer.Stop()
	}
	c.timer = m.after(connectWithin, func() { m.expire(callUUID, token) })
	m.mu.Unlock()

	cmd := fmt.Sprintf(`uuid_ws_bridge %s start %s/%s stereo %d {"tenant_id":%d}`,
		callUUID, m.cfg.URL, token, Rate, c.tenantID)
	reply, err := m.cfg.ESL.API(cmd)
	if err != nil {
		return fmt.Errorf("couldn't ask FreeSWITCH to stream the call: %w", err)
	}
	if reply = strings.TrimSpace(reply); !strings.HasPrefix(reply, "+OK") {
		return fmt.Errorf("FreeSWITCH didn't start the stream: %s", reply)
	}
	return nil
}

// expire fails a stream whose socket never came.
func (m *Manager) expire(callUUID, token string) {
	m.mu.Lock()
	c := m.calls[callUUID]
	if c == nil || c.token != token {
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
	m.fail(callUUID, "FreeSWITCH didn't open the audio stream")
}

// fail gives up on a stream: its slot is freed and its row says why.
func (m *Manager) fail(callUUID, why string) {
	m.forget(callUUID)
	m.cfg.DB.Model(&models.LiveStream{}).Where("call_uuid = ?", callUUID).
		Updates(map[string]interface{}{"state": models.LiveStreamFailed, "error": truncate(why, 255)})
	log.WithField("call", callUUID).Warnf("Live media stream failed: %s", why)
}

// forget drops the call's slot and token.
func (m *Manager) forget(callUUID string) *call {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.calls[callUUID]
	if c == nil {
		return nil
	}
	if c.token != "" {
		delete(m.tokens, c.token)
	}
	if c.timer != nil {
		c.timer.Stop()
	}
	delete(m.calls, callUUID)
	return c
}

// Stop ends a call's stream.
func (m *Manager) Stop(callUUID string) error {
	if !callUUIDRe.MatchString(callUUID) {
		return ErrBadCall
	}
	m.forget(callUUID)
	m.cfg.DB.Where("call_uuid = ?", callUUID).Delete(&models.LiveStream{})
	if _, err := m.cfg.ESL.API("uuid_ws_bridge " + callUUID + " stop"); err != nil {
		return fmt.Errorf("couldn't ask FreeSWITCH to stop the stream: %w", err)
	}
	return nil
}

// Hangup forgets a call that ended; FreeSWITCH has closed its stream.
func (m *Manager) Hangup(callUUID string) {
	if m.forget(callUUID) != nil {
		m.cfg.DB.Where("call_uuid = ?", callUUID).Delete(&models.LiveStream{})
		return
	}
	// A failed stream's row, or one from before a restart.
	m.cfg.DB.Where("call_uuid = ?", callUUID).Delete(&models.LiveStream{})
}

// Claim checks a socket's token and the query the module added, and makes
// its stream. The token can't be used again.
func (m *Manager) Claim(token, callUUID, rate, mix string) (*Stream, error) {
	callUUID = strings.Clone(callUUID) // kept in the Stream
	m.mu.Lock()
	id, ok := m.tokens[token]
	c := m.calls[id]
	if !ok || c == nil || id != callUUID || m.now().After(c.deadline) {
		m.mu.Unlock()
		return nil, ErrToken
	}
	delete(m.tokens, token)
	c.token = ""
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	if rate != fmt.Sprint(Rate) || mix != "stereo" {
		m.mu.Unlock()
		m.fail(callUUID, fmt.Sprintf("FreeSWITCH streamed %s Hz %s, not %d Hz stereo", rate, mix, Rate))
		return nil, ErrToken
	}
	s := &Stream{TenantID: c.tenantID, CallUUID: callUUID, StartedAt: m.now()}
	c.stream = s
	m.mu.Unlock()
	m.cfg.DB.Model(&models.LiveStream{}).Where("call_uuid = ?", callUUID).
		Updates(map[string]interface{}{"state": models.LiveStreamStreaming, "error": ""})
	return s, nil
}

// Frame kinds for Serve's reader.
const (
	TextFrame   = 1
	BinaryFrame = 2
)

// Serve reads a claimed stream's socket until it closes: the module's text
// frames (metadata, events) are logged, its binary frames split into the
// two tracks for the consumer.
func (m *Manager) Serve(s *Stream, read func() (kind int, data []byte, err error)) {
	m.mu.Lock()
	consumer := m.cfg.Consumer
	m.mu.Unlock()
	var tracks Tracks
	if consumer != nil {
		tracks = consumer.Begin(s)
	}

	var sp splitter
	for {
		kind, data, err := read()
		if err != nil {
			break
		}
		if kind == TextFrame {
			log.WithField("call", s.CallUUID).Debugf("Live media text frame: %.200s", data)
			continue
		}
		left, right := sp.split(data)
		if len(left) == 0 {
			continue
		}
		s.samples.Add(int64(len(left)))
		if tracks != nil {
			tracks.Audio(TrackLeft, left)
			tracks.Audio(TrackRight, right)
		}
	}
	if tracks != nil {
		tracks.End()
	}
	m.closed(s)
}

// closed is a socket that ended. If the call still wants its stream (no
// hangup or stop came), it is started again, a few times at most.
func (m *Manager) closed(s *Stream) {
	m.mu.Lock()
	c := m.calls[s.CallUUID]
	if c == nil || c.stream != s {
		m.mu.Unlock()
		return
	}
	c.stream = nil
	c.restarts++
	again := c.restarts <= maxRestarts
	m.mu.Unlock()
	if !again {
		m.fail(s.CallUUID, "the audio stream kept dropping")
		return
	}
	// Give a hangup that's on its way the chance to arrive first.
	m.after(2*time.Second, func() {
		m.mu.Lock()
		still := m.calls[s.CallUUID] == c && c.stream == nil && c.token == ""
		m.mu.Unlock()
		if !still {
			return
		}
		if alive, _ := m.callExists(s.CallUUID); !alive {
			m.Hangup(s.CallUUID)
			return
		}
		m.cfg.ESL.API("uuid_ws_bridge " + s.CallUUID + " stop")
		if err := m.open(s.CallUUID, c); err != nil {
			m.fail(s.CallUUID, err.Error())
		}
	})
}

// Event takes mod_ws_bridge's CUSTOM events (connect, disconnect, error).
func (m *Manager) Event(subclass, callUUID, body string) {
	switch subclass {
	case "mod_ws_bridge::error":
		m.mu.Lock()
		c := m.calls[callUUID]
		waiting := c != nil && c.stream == nil && c.token != ""
		m.mu.Unlock()
		if waiting {
			m.fail(callUUID, "FreeSWITCH couldn't open the audio stream: "+body)
		} else if c != nil {
			log.WithField("call", callUUID).Warnf("Live media stream error: %.200s", body)
		}
	case "mod_ws_bridge::connect", "mod_ws_bridge::disconnect":
		log.WithField("call", callUUID).Debugf("Live media %s", strings.TrimPrefix(subclass, "mod_ws_bridge::"))
	}
}

// Recover runs after each ESL connect. For every stream on record, a call
// that's gone is forgotten; a call that's still up and has no socket (the
// API or FreeSWITCH restarted) is started again.
func (m *Manager) Recover() {
	if !m.cfg.Available() {
		return
	}
	var rows []models.LiveStream
	models.Here(m.cfg.DB, "tenant_id").Where("state <> ?", models.LiveStreamFailed).Find(&rows)
	for _, r := range rows {
		alive, err := m.callExists(r.CallUUID)
		if err != nil {
			return // FreeSWITCH went away again; the next connect retries
		}
		if !alive {
			m.Hangup(r.CallUUID)
			continue
		}
		m.mu.Lock()
		c := m.calls[r.CallUUID]
		if c != nil && (c.stream != nil || c.token != "") {
			m.mu.Unlock()
			continue // still streaming, or waiting for its socket
		}
		if c == nil {
			c = &call{tenantID: r.TenantID, startedBy: r.StartedBy}
			m.calls[r.CallUUID] = c
		}
		m.mu.Unlock()
		m.cfg.ESL.API("uuid_ws_bridge " + r.CallUUID + " stop")
		if err := m.open(r.CallUUID, c); err != nil {
			m.fail(r.CallUUID, err.Error())
		} else {
			log.WithField("call", r.CallUUID).Info("Live media stream started again")
		}
	}
}

func (m *Manager) callExists(callUUID string) (bool, error) {
	reply, err := m.cfg.ESL.API("uuid_exists " + callUUID)
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(reply) == "true", nil
}

// Info is a stream as the API shows it.
type Info struct {
	CallUUID  string  `json:"call_uuid"`
	State     string  `json:"state"`
	StartedBy string  `json:"started_by"`
	Seconds   float64 `json:"seconds"`
	Error     string  `json:"error,omitempty"` // why a failed stream stopped
}

// Active lists a tenant's streams that are starting or streaming.
func (m *Manager) Active(tenantID uint) []Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Info
	for id, c := range m.calls {
		if c.tenantID != tenantID {
			continue
		}
		i := Info{CallUUID: id, State: models.LiveStreamStarting, StartedBy: c.startedBy}
		if c.stream != nil {
			i.State = models.LiveStreamStreaming
			i.Seconds = c.stream.Seconds()
		}
		out = append(out, i)
	}
	// Streams that failed, or automatic starts that were refused, until
	// their call ends.
	var failed []models.LiveStream
	m.cfg.DB.Where("tenant_id = ? AND state = ?", tenantID, models.LiveStreamFailed).Find(&failed)
	for _, f := range failed {
		if _, ok := m.calls[f.CallUUID]; !ok {
			out = append(out, Info{CallUUID: f.CallUUID, State: f.State, StartedBy: f.StartedBy, Error: f.Error})
		}
	}
	return out
}

// splitter turns interleaved stereo L16 frames into two tracks, carrying a
// partial sample pair over to the next frame.
type splitter struct {
	rest []byte
}

func (sp *splitter) split(data []byte) (left, right []int16) {
	if len(sp.rest) > 0 {
		data = append(sp.rest, data...)
		sp.rest = nil
	}
	n := len(data) / 4
	if r := len(data) - n*4; r > 0 {
		sp.rest = append([]byte(nil), data[n*4:]...)
	}
	left = make([]int16, n)
	right = make([]int16, n)
	for i := 0; i < n; i++ {
		left[i] = int16(binary.LittleEndian.Uint16(data[i*4:]))
		right[i] = int16(binary.LittleEndian.Uint16(data[i*4+2:]))
	}
	return left, right
}

func newToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
