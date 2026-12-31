package handlers

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/logstream"

	"github.com/gofiber/fiber/v2"
	fiberws "github.com/gofiber/websocket/v2"
)

// The System Logs page: FreeSWITCH's and this API's log lines as they
// come, and a box for FreeSWITCH commands. System admins only.

// Limits on a console connection.
const (
	consoleAuthWait    = 10 * time.Second
	consoleIdle        = 60 * time.Second
	consolePing        = 25 * time.Second
	consoleCommandTime = 30 * time.Second
	consoleHistory     = 1000 // lines sent on connecting
	consoleBatch       = 200  // lines sent at once
)

// consoleIn is what a page sends.
type consoleIn struct {
	Type    string `json:"type"` // auth, command, debug
	Token   string `json:"token"`
	Command string `json:"command"`
	On      bool   `json:"on"`
}

// consoleOut is what a page gets.
type consoleOut struct {
	Type      string            `json:"type"` // auth_success, auth_error, status, lines, response, error
	Message   string            `json:"message,omitempty"`
	Command   string            `json:"command,omitempty"`
	Body      string            `json:"body,omitempty"`
	Lines     []logstream.Entry `json:"lines,omitempty"`
	Connected *bool             `json:"connected,omitempty"` // whether FreeSWITCH's log is streaming
}

// Console serves the System Logs page.
type Console struct {
	Buffer *logstream.Buffer
	Switch *logstream.Switch

	mu    sync.Mutex
	conns map[*fiberws.Conn]string // session each open console belongs to
}

// NewConsole returns a console over the given lines.
func NewConsole(b *logstream.Buffer, s *logstream.Switch) *Console {
	c := &Console{Buffer: b, Switch: s, conns: map[*fiberws.Conn]string{}}
	models.OnSessionsRevoked(c.endSessions)
	return c
}

// SetConsole sets the System Logs console.
func (h *Handler) SetConsole(c *Console) { h.Console = c }

// endSessions closes the consoles of sessions that just ended.
func (c *Console) endSessions(keys []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for conn, session := range c.conns {
		for _, k := range keys {
			if session != "" && session == k {
				conn.Close()
			}
		}
	}
}

// GetSystemLogs returns the latest log lines: ?source, ?level (this and
// worse), ?search, ?limit.
func (h *Handler) GetSystemLogs(c *fiber.Ctx) error {
	if h.Console == nil {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "Logs aren't available"})
	}
	return c.JSON(fiber.Map{
		"data": h.Console.Buffer.Find(logstream.Filter{Source: c.Query("source"), Level: c.Query("level"),
			Search: c.Query("search"), Limit: min(max(c.QueryInt("limit", 500), 1), 5000)}),
		"freeswitch_connected": h.Console.Switch.Connected(),
	})
}

// FreeSwitchConsole is the page's socket. The first message carries the
// token, so it never shows in a URL.
func (h *Handler) FreeSwitchConsole(c *fiber.Ctx) error {
	if sent, err := h.Pass.To(c, c.Query("server")); sent {
		return err
	}
	if !fiberws.IsWebSocketUpgrade(c) {
		return c.Status(fiber.StatusUpgradeRequired).JSON(fiber.Map{"error": "WebSocket upgrade required"})
	}
	if h.Console == nil {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "Logs aren't available"})
	}
	// Copies: the socket outlives the request they point into.
	ip, agent := strings.Clone(c.IP()), strings.Clone(c.Get("User-Agent"))
	return fiberws.New(func(conn *fiberws.Conn) { h.serveConsole(conn, ip, agent) })(c)
}

func (h *Handler) serveConsole(conn *fiberws.Conn, ip, agent string) {
	con := h.Console
	defer conn.Close()
	conn.SetReadLimit(16 << 10) // a token with its claims, or a command

	claims, refused := h.consoleAuth(conn)
	if refused != "" {
		writeConsole(conn, consoleOut{Type: "auth_error", Message: refused})
		return
	}
	con.mu.Lock()
	con.conns[conn] = claims.SessionID
	con.mu.Unlock()
	defer func() {
		con.mu.Lock()
		delete(con.conns, conn)
		con.mu.Unlock()
	}()
	h.logInfo("CONSOLE", "Opened by "+claims.Username, map[string]interface{}{"ip": ip})

	// One goroutine writes; this one reads.
	history, lines, stop := con.Buffer.Subscribe(4096)
	defer stop()
	if len(history) > consoleHistory {
		history = history[len(history)-consoleHistory:]
	}
	replies := make(chan consoleOut)
	gone, written := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(written)
		defer conn.Close() // ends the read below
		con.write(conn, history, lines, replies, gone)
	}()
	defer func() { close(gone); <-written }()

	var debugOff func()
	defer func() {
		if debugOff != nil {
			debugOff()
		}
	}()
	alive := func(string) error { return conn.SetReadDeadline(time.Now().Add(consoleIdle)) }
	alive("")
	conn.SetPongHandler(alive)
	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			return
		}
		alive("")
		var in consoleIn
		if json.Unmarshal(raw, &in) != nil {
			continue
		}
		switch in.Type {
		case "debug":
			if in.On && debugOff == nil {
				debugOff = con.Switch.WantDebug()
			} else if !in.On && debugOff != nil {
				debugOff()
				debugOff = nil
			}
		case "command":
			out := h.consoleCommand(claims, strings.TrimSpace(in.Command), ip, agent)
			select {
			case replies <- out:
			case <-written:
				return
			}
		}
	}
}

// consoleAuth reads the first message; refused says why it isn't enough.
func (h *Handler) consoleAuth(conn *fiberws.Conn) (claims *middleware.Claims, refused string) {
	conn.SetReadDeadline(time.Now().Add(consoleAuthWait))
	_, raw, err := conn.ReadMessage()
	var in consoleIn
	if err != nil || json.Unmarshal(raw, &in) != nil || in.Type != "auth" || h.Auth == nil {
		return nil, "Sign in first"
	}
	claims, err = h.Auth.VerifyToken(in.Token)
	if err != nil {
		return nil, "Your session has ended. Sign in again."
	}
	if claims.Role != models.RoleSystemAdmin {
		return nil, "Only system admins can see the logs"
	}
	return claims, ""
}

func writeConsole(conn *fiberws.Conn, out consoleOut) error {
	b, err := json.Marshal(out)
	if err != nil {
		return err
	}
	conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return conn.WriteMessage(fiberws.TextMessage, b)
}

// write sends the history, then new lines, replies and the state of
// FreeSWITCH's log until gone closes or the page stops reading.
func (c *Console) write(conn *fiberws.Conn, history []logstream.Entry, lines <-chan logstream.Entry, replies <-chan consoleOut, gone <-chan struct{}) {
	up := c.Switch.Connected()
	if writeConsole(conn, consoleOut{Type: "auth_success", Connected: &up, Lines: history}) != nil {
		return
	}
	ping, state := time.NewTicker(consolePing), time.NewTicker(time.Second)
	defer ping.Stop()
	defer state.Stop()
	for {
		var err error
		select {
		case <-gone:
			return
		case e := <-lines:
			batch := []logstream.Entry{e}
		more:
			for len(batch) < consoleBatch {
				select {
				case e := <-lines:
					batch = append(batch, e)
				default:
					break more
				}
			}
			err = writeConsole(conn, consoleOut{Type: "lines", Lines: batch})
		case out := <-replies:
			err = writeConsole(conn, out)
		case <-state.C:
			if now := c.Switch.Connected(); now != up {
				up = now
				err = writeConsole(conn, consoleOut{Type: "status", Connected: &now})
			}
		case <-ping.C:
			conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			err = conn.WriteMessage(fiberws.PingMessage, nil)
		}
		if err != nil {
			return
		}
	}
}

// consoleCommand runs a FreeSWITCH command and records who ran it.
func (h *Handler) consoleCommand(claims *middleware.Claims, command, ip, agent string) consoleOut {
	out := consoleOut{Type: "response", Command: command}
	if command == "" {
		return out
	}
	var err error
	if h.ESLManager == nil || !h.ESLManager.IsConnected() {
		out.Type, out.Message = "error", "FreeSWITCH isn't connected"
	} else if out.Body, err = h.ESLManager.DialAPI(command, consoleCommandTime); err != nil {
		out.Type, out.Message = "error", err.Error()
	}
	meta, _ := json.Marshal(map[string]string{"command": command})
	entry := models.AuditLog{UserID: claims.UserID, Username: claims.Username, UserRole: string(claims.Role), IPAddress: ip, UserAgent: agent,
		Action: "console_command", Resource: "freeswitch", Metadata: meta, Success: out.Type != "error", Error: out.Message}
	if err := h.DB.Create(&entry).Error; err != nil {
		h.logError("CONSOLE", "Couldn't record a command: "+err.Error(), nil)
	} else if out.Type == "error" {
		h.DB.Model(&entry).Update("success", false) // the column's default is true
	}
	return out
}
