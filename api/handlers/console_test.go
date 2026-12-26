package handlers

import (
	"net"
	"strings"
	"testing"
	"time"

	"callsign/config"
	"callsign/middleware"
	"callsign/models"
	"callsign/services/logstream"

	"github.com/gofiber/fiber/v2"
	"github.com/gorilla/websocket"
)

func consoleFixture(t *testing.T) (h *Handler, dial func() *websocket.Conn, token func(models.UserRole) string) {
	t.Helper()
	db, _ := newIVRFixture(t)
	if err := db.AutoMigrate(&models.AuditLog{}, &models.User{}, &models.AuthSession{}, &models.SettingValue{}); err != nil {
		t.Fatal(err)
	}
	auth := middleware.NewAuthMiddleware(&config.Config{JWTSecret: strings.Repeat("s", 32)}, db)
	h = &Handler{DB: db, Auth: auth}
	b := logstream.NewBuffer(100)
	h.SetConsole(NewConsole(b, &logstream.Switch{Buffer: b}))
	app := fiber.New(fiber.Config{DisableStartupMessage: true})
	app.Get("/console", h.FreeSwitchConsole)
	app.Get("/logs", h.GetSystemLogs)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go app.Listener(ln)
	t.Cleanup(func() { app.Shutdown() })
	dial = func() *websocket.Conn {
		t.Helper()
		c, _, err := websocket.DefaultDialer.Dial("ws://"+ln.Addr().String()+"/console", nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		c.SetReadDeadline(time.Now().Add(5 * time.Second))
		return c
	}
	token = func(role models.UserRole) string {
		t.Helper()
		u := &models.User{Username: "root", Email: "root@example.com", Password: "x", Role: role, Enabled: true}
		if err := db.Create(u).Error; err != nil {
			t.Fatal(err)
		}
		_, tok, err := auth.StartSession(nil, u, nil, models.SessionPassword)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	return h, dial, token
}

func readConsole(t *testing.T, c *websocket.Conn) consoleOut {
	t.Helper()
	var out consoleOut
	if err := c.ReadJSON(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestConsoleRefusesEveryoneElse(t *testing.T) {
	h, dial, token := consoleFixture(t)
	h.Console.Buffer.Add(logstream.Entry{Message: "private"})
	for name, first := range map[string]fiber.Map{
		"tenant admin": {"type": "auth", "token": token(models.RoleTenantAdmin)},
		"bad token":    {"type": "auth", "token": "nope"},
		"no token":     {"type": "command", "command": "status"},
	} {
		c := dial()
		c.WriteJSON(first)
		if out := readConsole(t, c); out.Type != "auth_error" || len(out.Lines) > 0 {
			t.Errorf("%s: %+v", name, out)
		}
		if _, _, err := c.ReadMessage(); err == nil {
			t.Errorf("%s: still open", name)
		}
	}
}

func TestConsoleStreamsAndRecordsCommands(t *testing.T) {
	h, dial, token := consoleFixture(t)
	h.Console.Buffer.Add(logstream.Entry{Message: "earlier"})
	c := dial()
	c.WriteJSON(fiber.Map{"type": "auth", "token": token(models.RoleSystemAdmin)})
	out := readConsole(t, c)
	if out.Type != "auth_success" || len(out.Lines) == 0 || out.Lines[0].Message != "earlier" || out.Connected == nil || *out.Connected {
		t.Fatalf("got %+v", out)
	}
	h.Console.Buffer.Add(logstream.Entry{Message: "later"})
	if out := readConsole(t, c); out.Type != "lines" || out.Lines[0].Message != "later" {
		t.Fatalf("got %+v", out)
	}
	c.WriteJSON(fiber.Map{"type": "command", "command": " status "})
	if out := readConsole(t, c); out.Type != "error" || out.Command != "status" || out.Message != "FreeSWITCH isn't connected" {
		t.Fatalf("got %+v", out)
	}
	var row models.AuditLog
	if err := h.DB.Where("action = ?", "console_command").First(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.Success || row.Username != "root" || !strings.Contains(string(row.Metadata), `"status"`) {
		t.Fatalf("audit %+v", row)
	}

	// Signing out ends it.
	h.Console.mu.Lock()
	var keys []string
	for _, s := range h.Console.conns {
		keys = append(keys, s)
	}
	h.Console.mu.Unlock()
	if len(keys) != 1 || keys[0] == "" {
		t.Fatalf("sessions %q", keys)
	}
	h.Console.endSessions(keys)
	if _, _, err := c.ReadMessage(); err == nil {
		t.Fatal("still open after the session ended")
	}
}
