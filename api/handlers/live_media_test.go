package handlers

import (
	"encoding/binary"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"callsign/models"
	"callsign/services/livemedia"

	"github.com/gofiber/fiber/v2"
	"github.com/gorilla/websocket"
)

type mediaESL struct {
	mu   sync.Mutex
	last string
}

func (e *mediaESL) API(cmd string) (string, error) {
	e.mu.Lock()
	e.last = cmd
	e.mu.Unlock()
	if strings.HasPrefix(cmd, "uuid_exists") {
		return "false", nil
	}
	return "+OK", nil
}

type mediaSink struct {
	mu     sync.Mutex
	right  int
	ended  chan struct{}
	silent bool
}

func (s *mediaSink) Begin(*livemedia.Stream) livemedia.Tracks { return s }
func (s *mediaSink) Audio(track int, pcm []int16) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if track == livemedia.TrackRight {
		s.right += len(pcm)
	} else {
		for _, v := range pcm {
			if v != 0 {
				s.silent = false
			}
		}
	}
}
func (s *mediaSink) End() { close(s.ended) }

// TestLiveMediaSocket plays the module: it opens the socket the API asked
// for, sends metadata and stereo audio, and closes.
func TestLiveMediaSocket(t *testing.T) {
	db := newTestDB(t, &models.LiveStream{})
	esl := &mediaESL{}
	sink := &mediaSink{ended: make(chan struct{}), silent: true}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	base := "ws://" + ln.Addr().String() + "/api/live-media"
	lm := livemedia.New(livemedia.Config{DB: db, ESL: esl, URL: base, TenantMax: func(uint) int { return 1 }, Consumer: sink})
	h := &Handler{DB: db, LiveMedia: lm}
	app := fiber.New()
	app.Get("/api/live-media/:token", h.LiveMediaSocket)
	go app.Listener(ln)
	defer app.Shutdown()

	const call = "7e1a0c55-0000-4000-8000-0000000000a1"
	if err := lm.Start(1, call, "user"); err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(` start (\S+) stereo`).FindStringSubmatch(esl.last)
	if m == nil {
		t.Fatalf("start command = %q", esl.last)
	}
	url := m[1]

	// A wrong call id or a made-up token is refused before the upgrade.
	for _, u := range []string{url + "?rate=16000&mix=stereo&uuid=other", base + "/" + strings.Repeat("0", 64) + "?rate=16000&mix=stereo&uuid=" + call} {
		_, resp, err := websocket.DefaultDialer.Dial(u, nil)
		if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
			t.Fatalf("dial %s: err %v, status %v", u, err, resp)
		}
	}

	conn, _, err := websocket.DefaultDialer.Dial(url+"?rate=16000&mix=stereo&uuid="+call, nil)
	if err != nil {
		t.Fatal(err)
	}
	conn.WriteMessage(websocket.TextMessage, []byte(`{"tenant_id":1}`))
	for f := 0; f < 5; f++ { // 100 ms: silence left, a tone right
		b := make([]byte, 0, 320*4)
		for i := 0; i < 320; i++ {
			b = binary.LittleEndian.AppendUint16(b, 0)
			b = binary.LittleEndian.AppendUint16(b, uint16(int16(1000)))
		}
		conn.WriteMessage(websocket.BinaryMessage, b)
	}
	if a := lm.Active(1); len(a) != 1 || a[0].State != models.LiveStreamStreaming {
		t.Fatalf("active = %+v", a)
	}
	conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
	conn.Close()

	select {
	case <-sink.ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the stream didn't end")
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if sink.right != 1600 || !sink.silent {
		t.Fatalf("right track %d samples, left silent %v", sink.right, sink.silent)
	}

	// The token can't be used again.
	if _, resp, err := websocket.DefaultDialer.Dial(url+"?rate=16000&mix=stereo&uuid="+call, nil); err == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatal(fmt.Sprint("a used token was accepted: ", err))
	}
}
