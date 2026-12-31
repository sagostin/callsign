package middleware

import (
	"net"
	"strings"

	"callsign/services/apikeys"
	"callsign/services/passon"

	"github.com/gofiber/fiber/v2"
)

// ClientAddress makes c.IP() the client's own address when the request came
// through a trusted reverse proxy (TRUSTED_PROXIES), so everything that
// logs, limits or allows by address sees who it was and not the proxy. It
// goes before anything that asks for the address.
func ClientAddress() fiber.Handler {
	return func(c *fiber.Ctx) error {
		ctx := c.Context()
		// The connection's own: a kept-alive one carries several clients.
		ctx.SetRemoteAddr(nil)
		if client, ok := passon.Accept(c); ok { // by way of another server
			if ip := net.ParseIP(client); ip != nil {
				ctx.SetRemoteAddr(&net.TCPAddr{IP: ip})
			}
			return c.Next()
		}
		peer := ctx.RemoteIP().String()
		// A proxy may add a line of its own instead of extending the first.
		var forwarded []string
		for _, v := range ctx.Request.Header.PeekAll(fiber.HeaderXForwardedFor) {
			forwarded = append(forwarded, string(v))
		}
		if ip := apikeys.ClientIP(peer, strings.Join(forwarded, ",")); ip != peer {
			ctx.SetRemoteAddr(&net.TCPAddr{IP: net.ParseIP(ip)})
		}
		return c.Next()
	}
}
