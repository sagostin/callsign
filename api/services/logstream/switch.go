package logstream

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/textproto"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Switch reads FreeSWITCH's log over an event socket connection of its
// own, so it works wherever FreeSWITCH runs. (go-eventsocket ends the
// process on a log line, so it can't be used here.)
type Switch struct {
	Addr, Password string
	Buffer         *Buffer

	mu        sync.Mutex
	conn      net.Conn
	connected bool
	debug     int // viewers who asked for debug lines
}

// Retry is how long to wait before connecting again.
var Retry = 5 * time.Second

const maxBody = 1 << 20

// Run streams the log until stop closes, connecting again as needed.
func (s *Switch) Run(stop <-chan struct{}) {
	go func() {
		<-stop
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.conn != nil {
			s.conn.Close()
		}
	}()
	told := false // say it once per outage
	for {
		select {
		case <-stop:
			return
		default:
		}
		wasUp, err := s.stream(stop)
		select {
		case <-stop:
			return
		default:
		}
		if wasUp || !told {
			s.Buffer.Add(Entry{Source: SourceAPI, Level: Warning, Module: "LOGS", Message: "FreeSWITCH's log isn't available: " + err.Error()})
			told = true
		}
		select {
		case <-stop:
			return
		case <-time.After(Retry):
		}
	}
}

// Connected reports whether FreeSWITCH's log is streaming.
func (s *Switch) Connected() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.connected
}

// WantDebug asks for debug lines until the returned function is called.
// They're off otherwise: a busy system writes hundreds for each call.
func (s *Switch) WantDebug() (done func()) {
	s.changeDebug(1)
	var once sync.Once
	return func() { once.Do(func() { s.changeDebug(-1) }) }
}

func (s *Switch) changeDebug(by int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	before := s.debug > 0
	s.debug += by
	if before != (s.debug > 0) && s.connected {
		s.sendLevel()
	}
}

// sendLevel sets the stream's level; s.mu is held.
func (s *Switch) sendLevel() {
	level := "info"
	if s.debug > 0 {
		level = "debug"
	}
	s.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	fmt.Fprintf(s.conn, "log %s\n\n", level)
}

func (s *Switch) stream(stop <-chan struct{}) (wasUp bool, err error) {
	if strings.ContainsAny(s.Password, "\r\n") {
		return false, fmt.Errorf("the event socket password contains a line break")
	}
	conn, err := net.DialTimeout("tcp", s.Addr, 5*time.Second)
	if err != nil {
		return false, err
	}
	defer conn.Close()
	s.mu.Lock()
	s.conn = conn
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.conn, s.connected = nil, false
		s.mu.Unlock()
	}()
	select {
	case <-stop: // closed before conn was set
		return false, net.ErrClosed
	default:
	}

	r := bufio.NewReader(conn)
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	if _, _, err := readMessage(r); err != nil { // auth/request
		return false, err
	}
	if _, err := fmt.Fprintf(conn, "auth %s\n\n", s.Password); err != nil {
		return false, err
	}
	h, _, err := readMessage(r)
	if err != nil {
		return false, err
	}
	if !strings.HasPrefix(h.Get("Reply-Text"), "+OK") {
		return false, fmt.Errorf("FreeSWITCH refused the event socket password")
	}
	conn.SetDeadline(time.Time{})
	s.mu.Lock()
	s.connected = true
	s.sendLevel()
	s.mu.Unlock()
	for {
		h, body, err := readMessage(r)
		if err != nil {
			return true, err
		}
		switch h.Get("Content-Type") {
		case "log/data":
			s.Buffer.Add(parseLine(h, body))
		case "text/disconnect-notice":
			return true, fmt.Errorf("FreeSWITCH closed the connection")
		}
	}
}

func readMessage(r *bufio.Reader) (textproto.MIMEHeader, string, error) {
	h, err := textproto.NewReader(r).ReadMIMEHeader()
	if err != nil {
		return nil, "", err
	}
	n, _ := strconv.Atoi(h.Get("Content-Length"))
	if n <= 0 {
		return h, "", nil
	}
	if n > maxBody {
		return nil, "", fmt.Errorf("a log line of %d bytes", n)
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return nil, "", err
	}
	return h, string(b), nil
}

// linePrefix is what FreeSWITCH puts before a message: the time, how idle
// the processor is, the level and the source line.
var linePrefix = regexp.MustCompile(`^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d\.\d+ (?:[\d.]+% )?\[[A-Z]+\] \S+:\d+ ?`)

func parseLine(h textproto.MIMEHeader, body string) Entry {
	e := Entry{Source: SourceSwitch, Message: linePrefix.ReplaceAllString(body, ""), Call: h.Get("User-Data")}
	e.Module = strings.TrimSuffix(h.Get("Log-File"), ".c")
	switch h.Get("Log-Level") {
	case "1", "2", "3": // alert, critical, error
		e.Level = Error
	case "4":
		e.Level = Warning
	case "5":
		e.Level = Notice
	case "7", "8", "9", "10":
		e.Level = Debug
	default: // info, and 0: what's printed whatever the level, like SIP traces
		e.Level = Info
	}
	return e
}
