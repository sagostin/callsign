// Package logstream keeps the latest log lines of FreeSWITCH and of this
// API in memory, for the System Logs page.
package logstream

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/sirupsen/logrus"
)

// Where a line came from.
const (
	SourceSwitch = "freeswitch"
	SourceAPI    = "api"
)

// Levels, as FreeSWITCH names them.
const (
	Debug   = "DEBUG"
	Info    = "INFO"
	Notice  = "NOTICE"
	Warning = "WARNING"
	Error   = "ERROR"
)

var levelRank = map[string]int{Debug: 0, Info: 1, Notice: 2, Warning: 3, Error: 4}

// maxMessage is the most bytes kept of one message.
const maxMessage = 8 << 10

// Entry is one log line.
type Entry struct {
	Seq       uint64    `json:"seq"`
	Timestamp time.Time `json:"timestamp"`
	Source    string    `json:"source"`
	Level     string    `json:"level"`
	Module    string    `json:"module,omitempty"`
	Message   string    `json:"message"`
	Call      string    `json:"call,omitempty"` // the call's UUID, when the line is about one
}

// Buffer holds the last lines and hands new ones to subscribers.
type Buffer struct {
	mu   sync.Mutex
	ring []Entry
	next int // where the next entry goes
	full bool
	seq  uint64
	subs map[chan Entry]bool
}

// NewBuffer returns a buffer of size lines.
func NewBuffer(size int) *Buffer {
	return &Buffer{ring: make([]Entry, size), subs: map[chan Entry]bool{}}
}

// Add stores a line. It never blocks: a subscriber that fell behind
// misses it. It must not log.
func (b *Buffer) Add(e Entry) {
	if e.Timestamp.IsZero() {
		e.Timestamp = time.Now()
	}
	e.Message = strings.TrimRight(e.Message, "\r\n")
	if len(e.Message) > maxMessage {
		cut := maxMessage
		for cut > 0 && !utf8.RuneStart(e.Message[cut]) {
			cut--
		}
		e.Message = e.Message[:cut] + "…"
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seq++
	e.Seq = b.seq
	b.ring[b.next] = e
	b.next++
	if b.next == len(b.ring) {
		b.next, b.full = 0, true
	}
	for ch := range b.subs {
		select {
		case ch <- e:
		default:
		}
	}
}

func (b *Buffer) entries() []Entry {
	if !b.full {
		return append([]Entry(nil), b.ring[:b.next]...)
	}
	return append(append([]Entry(nil), b.ring[b.next:]...), b.ring[:b.next]...)
}

// Subscribe returns the lines so far, oldest first, and a channel of the
// ones after them. Call stop when done.
func (b *Buffer) Subscribe(size int) (history []Entry, lines <-chan Entry, stop func()) {
	ch := make(chan Entry, size)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.subs[ch] = true
	return b.entries(), ch, func() {
		b.mu.Lock()
		delete(b.subs, ch)
		b.mu.Unlock()
	}
}

// Filter picks lines; empty fields match everything.
type Filter struct {
	Source string
	Level  string // this level and worse
	Search string // in the message, module or call
	Limit  int
}

// Find returns the latest lines that match, oldest first.
func (b *Buffer) Find(f Filter) []Entry {
	b.mu.Lock()
	all := b.entries()
	b.mu.Unlock()
	search := strings.ToLower(f.Search)
	out := []Entry{}
	for _, e := range all {
		if (f.Source == "" || e.Source == f.Source) && levelRank[e.Level] >= levelRank[strings.ToUpper(f.Level)] &&
			(search == "" || strings.Contains(strings.ToLower(e.Message+" "+e.Module+" "+e.Call), search)) {
			out = append(out, e)
		}
	}
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[len(out)-f.Limit:]
	}
	return out
}

// Levels and Fire make the buffer a logrus hook for the API's own log.
func (b *Buffer) Levels() []logrus.Level { return logrus.AllLevels }

var secretField = regexp.MustCompile(`(?i)password|passwd|secret|token|api_?key|authorization`)

// Fire stores one of the API's log lines, its fields after the message.
func (b *Buffer) Fire(le *logrus.Entry) error {
	e := Entry{Timestamp: le.Time, Source: SourceAPI, Message: le.Message}
	switch {
	case le.Level <= logrus.ErrorLevel:
		e.Level = Error
	case le.Level == logrus.WarnLevel:
		e.Level = Warning
	case le.Level == logrus.InfoLevel:
		e.Level = Info
	default:
		e.Level = Debug
	}
	var keys []string
	for k := range le.Data {
		if k != "type" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := fmt.Sprint(le.Data[k])
		if secretField.MatchString(k) {
			v = "[hidden]"
		}
		e.Message += " " + k + "=" + v
	}
	if t, ok := le.Data["type"].(string); ok {
		e.Module = t
	}
	b.Add(e)
	return nil
}
