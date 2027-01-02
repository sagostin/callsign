package esl

import (
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"callsign/models"

	"github.com/fiorix/go-eventsocket/eventsocket"
	"github.com/google/uuid"
	log "github.com/sirupsen/logrus"
)

// Call is one outbound-socket call handed to a module. It wraps the raw
// connection so that applications run in order and their results can be
// read.
//
// The raw connection has two traps that broke every module:
//
//   - Execute returns when FreeSWITCH acknowledges the command ("+OK"), not
//     when the application finishes. With "async full", code that read a
//     result straight after (digits from "read", a bridge's hangup cause, a
//     recording's length) read it before the application had run.
//   - After "myevents", the library queues the call's events in a 16-slot
//     channel and stops reading the socket when it is full, so command
//     replies stall too. Modules rarely drained it, so a call could hang
//     after a dozen events.
//
// Call reads every event as it arrives, matches CHANNEL_EXECUTE_COMPLETE to
// the Execute that started it (by the Event-UUID sent with the command), and
// keeps the rest for ReadEvent.
type Call struct {
	conn *eventsocket.Connection

	mu      sync.Mutex
	waiters map[string]chan *eventsocket.Event
	hungup  bool // CHANNEL_HANGUP seen
	ended   bool // CHANNEL_HANGUP_COMPLETE seen: no more apps will run
	moved   bool // someone transferred the call away from this module
	err     error

	// source is the call's transfer source when the module got it.
	source string

	// tenantID and pack pick the files behind prompts (language.go). Set
	// before the module gets the call.
	tenantID uint
	pack     string
	sayOnce  sync.Once
	sayAs    string
	// ask answers FreeSWITCH's API commands where there's no call (phrase.go).
	ask func(cmd string) string

	events chan *eventsocket.Event
	over   chan struct{} // closed with ended
	done   chan struct{}

	closeOnce sync.Once
}

// ErrCallEnded is returned when the socket closes before an application
// finishes, e.g. after the caller hung up and the linger period ended. It is
// also returned once the call has been transferred away from the module:
// anything more would run on a call that belongs to its new destination.
var ErrCallEnded = errors.New("call ended")

// eventBacklog is how many unread events ReadEvent keeps; older ones are
// dropped so a module that never calls ReadEvent can't stall the call.
const eventBacklog = 256

// transferSource names the channel's last transfer, however it was made (a
// phone, an operator, the dialplan). Each transfer sets a new value.
const transferSource = "Caller-Transfer-Source"

// NewCall subscribes to the call's events, asks FreeSWITCH to keep the
// socket open briefly after hangup (so results of the last application still
// arrive), and starts reading events. info is the reply to "connect".
func NewCall(conn *eventsocket.Connection, info *eventsocket.Event) *Call {
	c := &Call{
		conn:    conn,
		waiters: make(map[string]chan *eventsocket.Event),
		events:  make(chan *eventsocket.Event, eventBacklog),
		over:    make(chan struct{}),
		done:    make(chan struct{}),
		source:  info.Get(transferSource),
	}
	go c.pump()
	conn.Send("myevents")
	conn.Send("linger 10")
	return c
}

func (c *Call) pump() {
	defer close(c.done)
	for {
		ev, err := c.conn.ReadEvent()
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
				log.WithError(err).Warn("ESL: call socket read failed")
			}
			c.mu.Lock()
			c.err = err
			c.mu.Unlock()
			return
		}
		c.route(ev)
	}
}

// route delivers an event to the Execute waiting for it, or queues it for
// ReadEvent.
func (c *Call) route(ev *eventsocket.Event) {
	name := ev.Get("Event-Name")
	if src := ev.Get(transferSource); src != "" && src != c.source {
		// Set before the running app's completion is delivered below, so
		// the module sees it as soon as that app returns.
		c.mu.Lock()
		c.moved = true
		c.mu.Unlock()
	}
	if name == "CHANNEL_HANGUP" || name == "CHANNEL_HANGUP_COMPLETE" {
		c.mu.Lock()
		c.hungup = true
		if name == "CHANNEL_HANGUP_COMPLETE" {
			// The app that was running when the caller hung up has
			// already reported completion. Anything still waiting was
			// queued after the hangup: FreeSWITCH acknowledges it but
			// never runs it, so release those waiters now (nil = ended).
			if !c.ended {
				c.ended = true
				close(c.over)
			}
			for id, ch := range c.waiters {
				delete(c.waiters, id)
				ch <- nil
			}
		}
		c.mu.Unlock()
	}
	if name == "CHANNEL_EXECUTE_COMPLETE" {
		id := ev.Get("Application-Uuid")
		c.mu.Lock()
		ch, ok := c.waiters[id]
		if ok {
			delete(c.waiters, id)
		}
		c.mu.Unlock()
		if ok {
			ch <- ev
			return
		}
	}
	for {
		select {
		case c.events <- ev:
			return
		default:
			// Full: drop the oldest event rather than block the reader.
			select {
			case <-c.events:
			default:
			}
		}
	}
}

const sayEachDigit = "en number iterated "

// Execute runs an application on the call. With wait set it returns when the
// application has finished, with its CHANNEL_EXECUTE_COMPLETE event, which
// carries the channel variables at that point (e.g. Variable_read_result,
// Variable_originate_disposition) and Application-Response. Without wait it
// only queues the application (use for a final hangup or respond).
//
// Stock prompts and "say en …" are played in the call's language, see
// language.go.
//
// On error the event is empty rather than nil, so ev.Get reads "" and
// callers that only want a value need no nil check.
func (c *Call) Execute(app, arg string, wait bool) (*eventsocket.Event, error) {
	var ev *eventsocket.Event
	var err error
	if n, ok := strings.CutPrefix(arg, sayEachDigit); ok && app == "say" {
		// FreeSWITCH says nothing at all for a number with a "+" in it.
		if n = notDigits.ReplaceAllString(n, ""); n == "" {
			return &eventsocket.Event{Header: eventsocket.EventHeader{}}, nil
		}
		arg = sayEachDigit + n
	}
	switch {
	case app == "say" && c.pack != "" && wait && strings.HasPrefix(arg, "en "):
		ev, err = c.say(arg)
	case playsPrompts[app]:
		ev, err = c.execute(app, c.localPrompts(arg), wait)
	default:
		ev, err = c.execute(app, arg, wait)
	}
	if ev == nil {
		ev = &eventsocket.Event{Header: eventsocket.EventHeader{}}
	}
	return ev, err
}

func (c *Call) execute(app, arg string, wait bool) (*eventsocket.Event, error) {
	if strings.ContainsAny(app+arg, "\r\n") {
		return nil, ErrUnsafeCommand
	}
	// FreeSWITCH expands arg like dialplan data, and it often has text that
	// people saved in it.
	arg = models.SafeExpansion(arg)
	msg := eventsocket.MSG{
		"call-command":     "execute",
		"execute-app-name": app,
		"execute-app-arg":  arg,
		"event-lock":       "true",
	}
	if c.gone() {
		return nil, ErrCallEnded
	}
	if !wait {
		return c.conn.SendMsg(msg, "", "")
	}

	id := uuid.NewString()
	ch := make(chan *eventsocket.Event, 1)
	c.mu.Lock()
	if c.ended || c.moved {
		c.mu.Unlock()
		return nil, ErrCallEnded
	}
	c.waiters[id] = ch
	c.mu.Unlock()
	msg["Event-UUID"] = id
	if connects[app] {
		delete(msg, "event-lock")
	}

	if _, err := c.conn.SendMsg(msg, "", ""); err != nil {
		c.forget(id)
		return nil, err
	}
	select {
	case ev := <-ch:
		if ev == nil {
			return nil, ErrCallEnded
		}
		return ev, nil
	case <-c.done:
		c.forget(id)
		// The completion may have been routed just before the socket closed.
		select {
		case ev := <-ch:
			if ev != nil {
				return ev, nil
			}
		default:
		}
		return nil, ErrCallEnded
	}
}

// connects are the applications that keep the call with someone else for as
// long as they talk. "event-lock" makes FreeSWITCH put off everything else
// sent to the call until the application ends, which here would include
// codes pressed during the call. The order is safe without it: the module
// waits for the application before sending anything more.
var connects = map[string]bool{"bridge": true, "intercept": true, "callcenter": true}

// gone reports whether the call was transferred away from this module.
func (c *Call) gone() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.moved
}

func (c *Call) forget(id string) {
	c.mu.Lock()
	delete(c.waiters, id)
	c.mu.Unlock()
}

// Send sends a raw command (e.g. "api uuid_getvar <uuid> x") and returns its
// reply.
func (c *Call) Send(cmd string) (*eventsocket.Event, error) {
	if err := CheckCommand(cmd); err != nil {
		return nil, err
	}
	return c.conn.Send(cmd)
}

// ReadEvent returns the next event that no Execute claimed. It returns an
// error once the socket has closed and no events are left.
func (c *Call) ReadEvent() (*eventsocket.Event, error) {
	select {
	case ev := <-c.events:
		return ev, nil
	case <-c.done:
		select {
		case ev := <-c.events:
			return ev, nil
		default:
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.err != nil {
			return nil, c.err
		}
		return nil, ErrCallEnded
	}
}

// ReadEventTimeout is ReadEvent with a deadline; it returns (nil, nil) when
// no event arrived in time.
func (c *Call) ReadEventTimeout(d time.Duration) (*eventsocket.Event, error) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case ev := <-c.events:
		return ev, nil
	case <-c.done:
		return c.ReadEvent()
	case <-t.C:
		return nil, nil
	}
}

// HungUp reports whether the call is over for the module: it hung up, or
// someone transferred it elsewhere.
func (c *Call) HungUp() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.hungup || c.moved
}

// Done is closed when the socket has closed.
func (c *Call) Done() <-chan struct{} { return c.done }

// Close ends the call's socket. It first sends "exit" so FreeSWITCH releases
// the channel now; just closing leaves a channel that already hung up
// lingering for the full linger period. Safe to call more than once.
//
// If the call was transferred away, its new destination is probably using a
// socket of its own by now, and closing this one would hang the call up (see
// HandOff). This one then stays open, idle, until the call ends.
func (c *Call) Close() {
	if c.gone() {
		go func() {
			select {
			case <-c.over:
			case <-c.done:
			}
			c.release()
		}()
		return
	}
	c.release()
}

func (c *Call) release() {
	c.closeOnce.Do(func() {
		select {
		case <-c.done:
		default:
			sent := make(chan struct{})
			go func() { c.conn.Send("exit"); close(sent) }()
			select {
			case <-sent:
			case <-c.done:
			case <-time.After(2 * time.Second):
			}
		}
		c.conn.Close()
	})
}

// HandOff sends the call on with app (a transfer) and lets go of it at
// once: the module is done with the call. The socket must close before the
// destination's own socket app starts. FreeSWITCH clears the channel's
// "controlled" flag when an outbound socket closes, which ends whatever
// socket app is running then: closing after the next module had picked
// the call up hung the call up (a ring group's no-answer destination,
// *69, speed dial to an extension).
func (c *Call) HandOff(app, arg string) {
	if _, err := c.Execute(app, arg, false); errors.Is(err, ErrCallEnded) {
		c.Close() // already transferred by someone else
		return
	}
	// Not Close: news of this transfer may be in already.
	c.release()
}

// BridgeResult reduces a finished bridge to the cause modules switch on:
// "SUCCESS" when the call was answered, otherwise the failure cause
// (USER_BUSY, NO_ANSWER, USER_NOT_REGISTERED, ...). ev and err are what
// Execute("bridge", ..., true) returned.
func BridgeResult(ev *eventsocket.Event, err error) string {
	if err != nil {
		if errors.Is(err, ErrCallEnded) {
			return "ORIGINATOR_CANCEL"
		}
		return "NETWORK_ERROR"
	}
	if ev == nil {
		return "NETWORK_ERROR"
	}
	for _, v := range []string{
		"Variable_originate_disposition",
		"Variable_dialstatus",
		"Variable_bridge_hangup_cause",
		"Variable_hangup_cause",
	} {
		if cause := ev.Get(v); cause != "" {
			if cause == "ANSWER" {
				return "SUCCESS"
			}
			return cause
		}
	}
	return "NORMAL_CLEARING"
}
