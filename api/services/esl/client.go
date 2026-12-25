package esl

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/fiorix/go-eventsocket/eventsocket"
	log "github.com/sirupsen/logrus"
)

// Client represents an inbound ESL connection to FreeSWITCH
type Client struct {
	Host      string
	Port      int
	Password  string
	conn      *eventsocket.Connection
	events    chan *eventsocket.Event
	errors    chan error
	done      chan struct{}
	closeOnce sync.Once
	mu        sync.RWMutex
	running   bool

	// subscribedEvents remembers the event list so reconnect can re-subscribe
	subscribedEvents []string

	// onConnected runs (in its own goroutine) after each connect that
	// subscribed, the first one and every reconnect.
	onConnected func()
}

// OnConnected sets a function to run after each successful connect and
// subscribe. Set it before the first connect.
func (c *Client) OnConnected(fn func()) {
	c.mu.Lock()
	c.onConnected = fn
	c.mu.Unlock()
}

func (c *Client) connected() {
	c.mu.RLock()
	fn := c.onConnected
	c.mu.RUnlock()
	if fn != nil {
		go fn()
	}
}

// NewClient creates a new ESL client
func NewClient(host string, port int, password string) *Client {
	return &Client{
		Host:     host,
		Port:     port,
		Password: password,
		events:   make(chan *eventsocket.Event, 1000),
		errors:   make(chan error, 10),
		done:     make(chan struct{}),
	}
}

// Connect establishes connection to FreeSWITCH
func (c *Client) Connect() error {
	addr := fmt.Sprintf("%s:%d", c.Host, c.Port)

	log.Infof("Connecting to FreeSWITCH ESL at %s", addr)

	conn, err := eventsocket.Dial(addr, c.Password)
	if err != nil {
		return fmt.Errorf("failed to connect to FreeSWITCH: %w", err)
	}

	c.mu.Lock()
	c.conn = conn
	c.running = true
	c.mu.Unlock()

	log.Info("Connected to FreeSWITCH ESL")

	return nil
}

// Subscribe adds FreeSWITCH event subscriptions. Event names (CHANNEL_CREATE)
// and CUSTOM subclasses (sofia::register_failure) may be mixed; subscriptions
// accumulate and are all restored after a reconnect. When not connected, the
// events are remembered and subscribed on the next (re)connect.
func (c *Client) Subscribe(eventTypes ...string) error {
	c.mu.Lock()
	c.subscribedEvents = mergeEvents(c.subscribedEvents, eventTypes)
	all := append([]string(nil), c.subscribedEvents...)
	conn := c.conn
	c.mu.Unlock()

	if conn == nil {
		return fmt.Errorf("not connected")
	}
	return sendSubscription(conn, all)
}

// SetSubscriptions remembers events to subscribe on every (re)connect without
// needing a live connection.
func (c *Client) SetSubscriptions(eventTypes ...string) {
	c.mu.Lock()
	c.subscribedEvents = mergeEvents(c.subscribedEvents, eventTypes)
	c.mu.Unlock()
}

func sendSubscription(conn *eventsocket.Connection, events []string) error {
	cmd := subscriptionCommand(events)
	if cmd == "" {
		return nil
	}
	if _, err := conn.Send(cmd); err != nil {
		return fmt.Errorf("failed to subscribe to events: %w", err)
	}
	log.Infof("Subscribed to events: %v", events)
	return nil
}

// mergeEvents appends new event names, skipping duplicates.
func mergeEvents(have, add []string) []string {
	seen := make(map[string]bool, len(have))
	for _, e := range have {
		seen[e] = true
	}
	for _, e := range add {
		e = strings.TrimSpace(e)
		if e != "" && !seen[e] {
			seen[e] = true
			have = append(have, e)
		}
	}
	return have
}

// subscriptionCommand builds the "event plain ..." command. FreeSWITCH treats
// every word after CUSTOM as a subclass name, so plain event names must come
// first and subclasses (names containing "::") after CUSTOM. A bare CUSTOM
// with no subclasses subscribes to nothing and is dropped.
func subscriptionCommand(events []string) string {
	var names, subclasses []string
	for _, e := range events {
		switch {
		case e == "CUSTOM":
		case strings.Contains(e, "::"):
			subclasses = append(subclasses, e)
		default:
			names = append(names, e)
		}
	}
	if len(subclasses) > 0 {
		names = append(names, "CUSTOM")
		names = append(names, subclasses...)
	}
	if len(names) == 0 {
		return ""
	}
	return "event plain " + strings.Join(names, " ")
}

// StartEventLoop starts reading events from FreeSWITCH
func (c *Client) StartEventLoop() {
	go c.eventLoop()
}

func (c *Client) eventLoop() {
	defer func() {
		if r := recover(); r != nil {
			log.Errorf("ESL event loop panic (recovered): %v", r)
		}
	}()

	for {
		c.mu.RLock()
		conn := c.conn
		running := c.running
		c.mu.RUnlock()

		if !running || conn == nil {
			// No connection (initial connect failed, or it dropped): keep
			// trying until connected or shut down
			select {
			case <-c.done:
				return
			default:
			}
			c.reconnect()
			continue
		}

		ev, err := conn.ReadEvent()
		if err != nil {
			select {
			case <-c.done:
				return
			default:
				select {
				case c.errors <- err:
				default:
					// errors channel full, drop
				}
				// Try to reconnect
				c.reconnect()
			}
			continue
		}

		select {
		case c.events <- ev:
		case <-c.done:
			return
		default:
			log.Warn("Event channel full, dropping event")
		}
	}
}

// reconnect retries until connected or Close is called, backing off from 1s
// to 10s between attempts, and restores event subscriptions.
func (c *Client) reconnect() {
	c.mu.Lock()
	c.running = false
	if c.conn != nil {
		c.conn.Close()
		c.conn = nil
	}
	c.mu.Unlock()

	for attempt := 1; ; attempt++ {
		delay := time.Duration(attempt) * time.Second
		if delay > 10*time.Second {
			delay = 10 * time.Second
		}
		select {
		case <-c.done:
			return
		case <-time.After(delay):
		}

		if attempt == 1 || attempt%30 == 0 {
			log.Infof("Connecting to FreeSWITCH ESL (attempt %d)", attempt)
		}
		if err := c.Connect(); err != nil {
			log.Debugf("ESL connect failed: %v", err)
			continue
		}

		c.mu.RLock()
		events := append([]string(nil), c.subscribedEvents...)
		conn := c.conn
		c.mu.RUnlock()

		if err := sendSubscription(conn, events); err != nil {
			log.Warnf("Re-subscribe failed after reconnect: %v", err)
			c.mu.Lock()
			c.running = false
			if c.conn != nil {
				c.conn.Close()
				c.conn = nil
			}
			c.mu.Unlock()
			continue
		}

		log.Info("Connected to FreeSWITCH ESL and subscribed to events")
		c.connected()
		return
	}
}

// dropConn closes the current connection so the event loop reconnects.
func (c *Client) dropConn() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.running = false
	if c.conn != nil {
		c.conn.Close()
		c.conn = nil
	}
}

// Events returns the event channel
func (c *Client) Events() <-chan *eventsocket.Event {
	return c.events
}

// Errors returns the error channel
func (c *Client) Errors() <-chan error {
	return c.errors
}

// Send sends a command to FreeSWITCH
func (c *Client) Send(command string) (*eventsocket.Event, error) {
	if err := CheckCommand(command); err != nil {
		return nil, err
	}
	c.mu.RLock()
	conn := c.conn
	c.mu.RUnlock()

	if conn == nil {
		return nil, fmt.Errorf("not connected")
	}

	return conn.Send(command)
}

// API executes an API command
func (c *Client) API(command string) (string, error) {
	ev, err := c.Send(fmt.Sprintf("api %s", command))
	if err != nil {
		return "", err
	}
	return ev.Body, nil
}

// BgAPI executes a background API command
func (c *Client) BgAPI(command string) (string, error) {
	ev, err := c.Send(fmt.Sprintf("bgapi %s", command))
	if err != nil {
		return "", err
	}
	return ev.Get("Job-Uuid"), nil
}

// Originate starts a new call
func (c *Client) Originate(dialString, app, appArgs string) (string, error) {
	cmd := fmt.Sprintf("originate %s &%s(%s)", dialString, app, appArgs)
	return c.BgAPI(cmd)
}

// Close closes the ESL connection
func (c *Client) Close() {
	c.closeOnce.Do(func() {
		close(c.done)
	})

	c.mu.Lock()
	defer c.mu.Unlock()

	c.running = false
	if c.conn != nil {
		c.conn.Close()
		c.conn = nil
	}
}

// IsConnected returns connection status
func (c *Client) IsConnected() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.conn != nil && c.running
}

// Conn returns the underlying ESL connection (for sending events/commands)
func (c *Client) Conn() *eventsocket.Connection {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.conn
}
