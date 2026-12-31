package passon_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/passon"
	"callsign/services/peer"

	"github.com/gofiber/fiber/v2"
	fiberws "github.com/gofiber/websocket/v2"
	"github.com/gorilla/websocket"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type others struct {
	link    *peer.Link
	address string
	up      bool
}

func (o *others) Address(string) (string, bool) { return o.address, o.up }
func (o *others) Leader() (string, string) {
	if !o.up {
		return "", ""
	}
	return "b", o.address
}
func (o *others) Others() map[string]string { return map[string]string{"b": o.address} }
func (o *others) Roomiest() string          { return "b" }
func (o *others) Do(a string, r *http.Request) (*http.Response, error) {
	return o.link.At(a).Do(r)
}
func (o *others) Dial(ctx context.Context, a string) (net.Conn, error) {
	return o.link.At(a).Dial(ctx)
}

func listen(t *testing.T) (net.Listener, string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return ln, ln.Addr().String()
}

// setup is server a, asked over HTTP, and server b behind it. Both are in this
// process, so tenants' home is decided by name: every tenant is b's.
func setup(t *testing.T) (a string, o *others) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Tenant{}, &models.Backup{}); err != nil {
		t.Fatal(err)
	}
	models.ShareLoad("b")
	db.Create(&models.Tenant{ID: 7, Domain: "seven.test"})
	models.ShareLoad("a")
	t.Cleanup(func() { models.ShareLoad("") })

	app := func(who string, pass *passon.Sender) string {
		f := fiber.New(fiber.Config{DisableStartupMessage: true})
		f.Use(middleware.ClientAddress(), func(c *fiber.Ctx) error {
			c.Set("Access-Control-Allow-Origin", "https://"+who)
			return c.Next()
		})
		api := f.Group("/api", func(c *fiber.Ctx) error {
			if who == "b" {
				return c.Next()
			}
			sent, err := pass.Home(c, uint(c.QueryInt("tenant")))
			if sent {
				return err
			}
			return c.Next()
		})
		api.All("/echo", func(c *fiber.Ctx) error {
			c.Append("Set-Cookie", "one=1", "two=2")
			return c.Status(201).SendString(fmt.Sprintf("%s %s %s %s host=%s auth=%s ip=%s passed=%v", who, c.Method(), c.OriginalURL(), c.Body(),
				c.Hostname(), c.Get("Authorization"), c.IP(), passon.Received(c)))
		})
		api.Get("/nothing", func(c *fiber.Ctx) error { return c.SendStatus(204) })
		api.Get("/live", func(c *fiber.Ctx) error {
			c.Set("Content-Type", "text/event-stream")
			c.Context().SetBodyStreamWriter(func(w *bufio.Writer) {
				for i := range 3 {
					fmt.Fprintf(w, "data: %d\n\n", i)
					w.Flush()
					time.Sleep(150 * time.Millisecond)
				}
			})
			return nil
		})
		api.Get("/ws", fiberws.New(func(c *fiberws.Conn) {
			for {
				kind, m, err := c.ReadMessage()
				if err != nil {
					return
				}
				_ = c.WriteMessage(kind, append([]byte(who+": "), m...))
			}
		}))
		ln, address := listen(t)
		go func() { _ = f.Listener(ln) }()
		t.Cleanup(func() { _ = f.ShutdownWithTimeout(time.Second) })
		return address
	}

	link := func(api http.Handler) *peer.Link {
		l, err := peer.New("", "a key that both have", "salt", nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		l.API = api
		return l
	}
	free, address := listen(t)
	free.Close()
	if err := link(passon.Receiver(app("b", nil))).Listen(address); err != nil {
		t.Fatal(err)
	}
	o = &others{link: link(nil), address: address, up: true}
	return app("a", &passon.Sender{DB: db, Servers: o}), o
}

func ask(t *testing.T, method, url, body string, headers ...string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(b)
}

func TestPassedOn(t *testing.T) {
	a, o := setup(t)
	// The client comes through a proxy that a trusts.
	resp, got := ask(t, "POST", "http://"+a+"/api/echo?tenant=7&q=a%20b", "hello", "Authorization", "Bearer x", "X-Forwarded-For", "203.0.113.9")
	want := "b POST /api/echo?tenant=7&q=a%20b hello host=" + strings.Split(a, ":")[0]
	if resp.StatusCode != 201 || !strings.HasPrefix(got, want) || !strings.HasSuffix(got, "auth=Bearer x ip=203.0.113.9 passed=true") {
		t.Errorf("%d %q", resp.StatusCode, got)
	}
	if v := resp.Header.Values("Access-Control-Allow-Origin"); len(v) != 1 || v[0] != "https://b" {
		t.Errorf("headers twice: %v", v)
	}
	if resp, got := ask(t, "GET", "http://"+a+"/api/nothing?tenant=7", ""); resp.StatusCode != 204 || got != "" {
		t.Errorf("%d %q", resp.StatusCode, got)
	}
	// A tenant that is here, or none, stays.
	if _, got := ask(t, "GET", "http://"+a+"/api/echo", ""); !strings.HasPrefix(got, "a GET") || !strings.HasSuffix(got, "passed=false") {
		t.Errorf("%q", got)
	}
	// Nobody outside can say that it came from another server.
	_, got = ask(t, "GET", "http://"+a+"/api/echo?tenant=7", "", "X-Callsign-Passed", "guess", "X-Callsign-Client", "10.9.9.9")
	if !strings.HasPrefix(got, "b GET") || strings.Contains(got, "10.9.9.9") {
		t.Errorf("%q", got)
	}
	o.up = false
	if resp, got := ask(t, "GET", "http://"+a+"/api/echo?tenant=7", ""); resp.StatusCode != 503 || !strings.Contains(got, "another server, b, which isn't running") {
		t.Errorf("%d %q", resp.StatusCode, got)
	}
	o.up, o.address = true, "127.0.0.1:1"
	if resp, got := ask(t, "GET", "http://"+a+"/api/echo?tenant=7", ""); resp.StatusCode != 503 || !strings.Contains(got, "can't be reached") {
		t.Errorf("%d %q", resp.StatusCode, got)
	}
}

func TestLiveEventsArriveAsTheyHappen(t *testing.T) {
	a, _ := setup(t)
	resp, err := http.Get("http://" + a + "/api/live?tenant=7")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	lines, began := bufio.NewScanner(resp.Body), time.Now()
	var first time.Duration
	n := 0
	for lines.Scan() {
		if strings.HasPrefix(lines.Text(), "data:") {
			if n++; n == 1 {
				first = time.Since(began)
			}
		}
	}
	if all := time.Since(began); n != 3 || all-first < 200*time.Millisecond {
		t.Errorf("%d events, the first after %v and the last after %v", n, first, all)
	}
}

func TestSocket(t *testing.T) {
	a, _ := setup(t)
	c, _, err := websocket.DefaultDialer.Dial("ws://"+a+"/api/ws?tenant=7", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	for _, m := range []string{"hi", "again"} {
		if err := c.WriteMessage(websocket.TextMessage, []byte(m)); err != nil {
			t.Fatal(err)
		}
		if _, got, err := c.ReadMessage(); err != nil || string(got) != "b: "+m {
			t.Fatalf("%q %v", got, err)
		}
	}
}

func TestAlone(t *testing.T) {
	var s *passon.Sender
	f := fiber.New()
	f.Get("/", func(c *fiber.Ctx) error {
		for _, try := range []func() (bool, error){
			func() (bool, error) { return s.Home(c, 1) }, func() (bool, error) { return s.To(c, "b") },
			func() (bool, error) { return s.Leader(c) }, func() (bool, error) { return s.Row(c, &models.Backup{}, 1) },
		} {
			if sent, err := try(); sent || err != nil {
				return errors.New("passed on")
			}
		}
		return c.SendString(fmt.Sprint(len(s.Ask(c, "GET", "/", nil))))
	})
	req, _ := http.NewRequest("GET", "/", nil)
	if resp, err := f.Test(req); err != nil || resp.StatusCode != 200 {
		t.Fatal(resp, err)
	}
}
