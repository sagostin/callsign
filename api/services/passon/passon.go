// Package passon hands a request to the server it's for, when several share
// the load: the one the tenant lives on, or the one that has the file. The
// whole request goes, over the encrypted link between servers, and is checked
// there like any other. See docs/MULTI_SERVER_DESIGN.md.
package passon

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"strings"
	"sync"
	"time"

	"callsign/models"

	"github.com/gofiber/fiber/v2"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

const (
	passedHeader = "X-Callsign-Passed" // holds secret, on requests from another server
	clientHeader = "X-Callsign-Client" // who sent it to that server
	local        = "passed_on"
)

// secret shows this API that a request came in over the link: only the link's
// end in this same process knows it.
var secret = rand.Text()

// Servers finds and reaches the others.
type Servers interface {
	Address(name string) (string, bool)
	Leader() (name, address string)
	Others() map[string]string
	Roomiest() string
	Do(address string, req *http.Request) (*http.Response, error)
	Dial(ctx context.Context, address string) (net.Conn, error)
}

// Sender passes requests on. A nil one, on a server that works alone, never does.
type Sender struct {
	DB      *gorm.DB
	Servers Servers
	// Problem answers a request to the public API that can't be passed on.
	Problem func(c *fiber.Ctx, status int, code, detail string) error
}

// Accept notes whether the request came from another server, and returns the
// address of the client that sent it there.
func Accept(c *fiber.Ctx) (client string, ok bool) {
	h := &c.Request().Header
	ok = subtle.ConstantTimeCompare(h.Peek(passedHeader), []byte(secret)) == 1
	if ok {
		client = string(h.Peek(clientHeader))
		c.Locals(local, true)
	}
	h.Del(passedHeader)
	h.Del(clientHeader)
	return client, ok
}

// Received is whether another server passed the request to this one. Such a
// request goes no further.
func Received(c *fiber.Ctx) bool {
	passed, _ := c.Locals(local).(bool)
	return passed
}

// Sent is whether the request was passed to another server, which logs it.
func Sent(c *fiber.Ctx) bool {
	to, _ := c.Locals("passed_to").(string)
	return to != ""
}

// Receiver is what the link gives requests from other servers to: this
// server's own API, at address.
func Receiver(address string) http.Handler {
	return &httputil.ReverseProxy{
		FlushInterval: -1, // live events
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL.Scheme, r.Out.URL.Host = "http", address
			for _, h := range []string{"X-Forwarded-For", "X-Forwarded-Proto", "X-Forwarded-Host"} {
				if v := r.In.Header[h]; v != nil {
					r.Out.Header[h] = v
				}
			}
			r.Out.Header.Set(passedHeader, secret)
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			log.Warnf("A request from another server wasn't answered: %v", err)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"error":"The server is starting. Try again in a moment"}`)
		},
	}
}

// Home passes a request on when the tenant lives on another server. sent means
// it has been answered.
func (s *Sender) Home(c *fiber.Ctx, tenant uint) (sent bool, err error) {
	if s == nil {
		return false, nil
	}
	home := models.Elsewhere(s.DB, tenant)
	if home != "" && Received(c) {
		return true, s.refuse(c, "The tenant isn't on this server")
	}
	return s.To(c, home)
}

// Row passes a request on to the server that has a row's file.
func (s *Sender) Row(c *fiber.Ctx, model any, id any) (sent bool, err error) {
	if s == nil || Received(c) {
		return false, nil
	}
	var at []string
	if err := s.DB.Model(model).Where("id = ?", id).Limit(1).Pluck("server", &at).Error; err != nil || len(at) == 0 {
		return false, nil // the handler says what's wrong
	}
	return s.To(c, at[0])
}

// Leader passes a request about files every server has to the one that keeps
// them; the others copy them from there.
func (s *Sender) Leader(c *fiber.Ctx) (sent bool, err error) {
	if s == nil || Received(c) {
		return false, nil
	}
	name, _ := s.Servers.Leader()
	if name == "" {
		return true, s.refuse(c, "No server keeps the shared files right now. Try again in a minute")
	}
	return s.To(c, name)
}

// Reachable is whether a server runs.
func (s *Sender) Reachable(server string) bool {
	_, ok := s.Servers.Address(server)
	return ok
}

// To passes a request on to a server, unless that's this one.
func (s *Sender) To(c *fiber.Ctx, server string) (sent bool, err error) {
	if s == nil || server == "" || server == models.ThisServer() || Received(c) {
		return false, nil
	}
	address, ok := s.Servers.Address(server)
	if !ok {
		return true, s.refuse(c, fmt.Sprintf("This is on another server, %s, which isn't running", server))
	}
	if strings.EqualFold(c.Get("Upgrade"), "websocket") {
		err = s.socket(c, address)
	} else {
		err = s.pass(c, address)
	}
	if err != nil {
		log.Warnf("%s %s couldn't be passed on to %s: %v", c.Method(), c.Path(), server, err)
		return true, s.refuse(c, fmt.Sprintf("This is on another server, %s, which can't be reached", server))
	}
	c.Locals("passed_to", server)
	return true, nil
}

func (s *Sender) refuse(c *fiber.Ctx, why string) error {
	if s.Problem != nil && strings.HasPrefix(c.Path(), "/api/v1/") {
		return s.Problem(c, http.StatusServiceUnavailable, "server_unavailable", why)
	}
	return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": why})
}

// hop are the headers that are about one connection.
var hop = map[string]bool{"Connection": true, "Keep-Alive": true, "Proxy-Connection": true, "Te": true, "Trailer": true,
	"Transfer-Encoding": true, "Upgrade": true, "Content-Length": true, "Host": true, passedHeader: true, clientHeader: true}

// request is a copy of the request, for another server.
func request(ctx context.Context, c *fiber.Ctx, method, uri string, body []byte) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, "https://server"+uri, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	c.Request().Header.VisitAll(func(k, v []byte) {
		if key := http.CanonicalHeaderKey(string(k)); !hop[key] {
			req.Header.Add(key, string(v))
		}
	})
	if _, ok := req.Header["User-Agent"]; !ok {
		req.Header.Set("User-Agent", "") // or Go adds its own
	}
	req.Host = string(c.Request().Host())
	req.Header.Set(clientHeader, c.IP())
	return req, nil
}

func (s *Sender) pass(c *fiber.Ctx, address string) error {
	// Its answer can outlast this call: it ends when the body is closed.
	ctx, cancel := context.WithCancel(context.Background())
	req, err := request(ctx, c, c.Method(), string(c.Request().Header.RequestURI()), bytes.Clone(c.Request().Body()))
	if err == nil {
		var resp *http.Response
		if resp, err = s.Servers.Do(address, req); err == nil {
			answer(c, resp, cancel)
			return nil
		}
	}
	cancel()
	return err
}

// body ends the request to the other server once its answer was sent.
type body struct {
	io.ReadCloser
	done context.CancelFunc
}

func (b *body) Close() error {
	defer b.done()
	return b.ReadCloser.Close()
}

func answer(c *fiber.Ctx, from *http.Response, done context.CancelFunc) {
	to := c.Response()
	c.Status(from.StatusCode)
	for k, all := range from.Header {
		if hop[k] {
			continue
		}
		to.Header.Del(k) // this server may have set it already
		for _, v := range all {
			to.Header.Add(k, v)
		}
	}
	b := &body{from.Body, done}
	if from.StatusCode == http.StatusNoContent || from.StatusCode == http.StatusNotModified {
		b.Close()
		return
	}
	to.ImmediateHeaderFlush = from.ContentLength < 0
	to.SetBodyStream(b, int(from.ContentLength))
}

// socket joins the client's connection to one to the other server.
func (s *Sender) socket(c *fiber.Ctx, address string) error {
	up, err := s.Servers.Dial(context.Background(), address)
	if err != nil {
		return err
	}
	req, err := request(context.Background(), c, http.MethodGet, string(c.Request().Header.RequestURI()), nil)
	if err == nil {
		req.Header.Set("Connection", "Upgrade")
		req.Header.Set("Upgrade", "websocket")
		_ = up.SetWriteDeadline(time.Now().Add(10 * time.Second))
		err = req.Write(up)
	}
	if err != nil {
		up.Close()
		return err
	}
	_ = up.SetWriteDeadline(time.Time{})
	c.Context().HijackSetNoResponse(true) // the other server's goes back
	c.Context().Hijack(func(down net.Conn) {
		// Either end closing ends both.
		go func() {
			_, _ = io.Copy(up, down)
			up.Close()
		}()
		_, _ = io.Copy(down, up)
		up.Close()
		down.Close()
	})
	return nil
}

// Ask puts a request like this one to every other server that runs, and
// decodes each one's answer into what into returns. One that fails is left out
// of the names returned.
func (s *Sender) Ask(c *fiber.Ctx, method, uri string, into func(server string) any) (answered []string) {
	if s == nil || Received(c) {
		return nil
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	for name, address := range s.Servers.Others() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		req, err := request(ctx, c, method, uri, nil)
		if err != nil {
			cancel()
			continue
		}
		req.Header.Del("Accept-Encoding")
		req.Header.Del("Content-Type")
		v := into(name)
		wg.Go(func() {
			defer cancel()
			resp, err := s.Servers.Do(address, req)
			if err == nil {
				defer resp.Body.Close()
				if resp.StatusCode >= 300 {
					err = errors.New(resp.Status)
				} else {
					err = json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(v)
				}
			}
			if err != nil {
				log.Warnf("%s didn't answer %s: %v", name, uri, err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			answered = append(answered, name)
		})
	}
	wg.Wait()
	return answered
}
