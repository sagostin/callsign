package middleware

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"testing"

	"github.com/gofiber/fiber/v2"
)

// Over a real connection, kept open: each request's own client counts.
func TestClientAddress(t *testing.T) {
	app := fiber.New(fiber.Config{DisableStartupMessage: true})
	app.Use(ClientAddress())
	app.Get("/", func(c *fiber.Ctx) error { return c.SendString(c.IP()) })
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go app.Listener(ln)
	defer app.Shutdown()
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	r := bufio.NewReader(conn)
	ask := func(headers string) string {
		t.Helper()
		fmt.Fprintf(conn, "GET / HTTP/1.1\r\nHost: x\r\n%s\r\n", headers)
		res, err := http.ReadResponse(r, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return string(b)
	}
	for _, x := range []struct{ proxies, headers, want string }{
		{"", "X-Forwarded-For: 203.0.113.5\r\n", "203.0.113.5"}, // the proxy on this server
		{"", "X-Forwarded-For: 10.0.0.2\r\n", "10.0.0.2"},
		{"", "X-Forwarded-For: 203.0.113.6\r\n", "203.0.113.6"},
		{"", "", "127.0.0.1"},
		{"", "X-Real-IP: 203.0.113.5\r\n", "127.0.0.1"},
		{"", "X-Forwarded-For: 2001:db8::7\r\n", "2001:db8::7"},
		{"", "X-Forwarded-For: 9.9.9.9\r\nX-Forwarded-For: 203.0.113.5\r\n", "203.0.113.5"}, // the client's line, then the proxy's
		{"none", "X-Forwarded-For: 203.0.113.5\r\n", "127.0.0.1"},
		{"10.0.0.0/8", "X-Forwarded-For: 203.0.113.5\r\n", "127.0.0.1"},
		{"127.0.0.1, 10.0.0.0/8", "X-Forwarded-For: 203.0.113.5, 10.0.0.9\r\n", "203.0.113.5"},
	} {
		t.Setenv("TRUSTED_PROXIES", x.proxies)
		if got := ask(x.headers); got != x.want {
			t.Errorf("proxies %q, %q: %s, want %s", x.proxies, x.headers, got, x.want)
		}
	}
}
