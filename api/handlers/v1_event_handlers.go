package handlers

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/events"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Pull feeds: GET /v1/events and GET /v1/events/stream read a pull
// subscription's events (events:read) for receivers that can't take
// webhooks, such as a system behind a firewall, or that want them live.

const (
	maxEventWait       = 30 * time.Second
	maxStreamsPerKey   = 3
	defaultStreamLife  = time.Hour
	streamHeartbeat    = 15 * time.Second
	streamRecheck      = 30 * time.Second
	feedTouchInterval  = 30 * time.Second
	defaultEventsLimit = 100
)

// The time source and a stream's life, for tests.
var (
	feedNow       = time.Now
	streamMaxLife = defaultStreamLife
)

// v1Feed loads the request's pull subscription (?subscription=<id>). Keys
// limited to some extensions or fax boxes can't read feeds yet: events
// aren't filtered by those limits, so they'd see too much.
func (h *Handler) v1Feed(c *fiber.Ctx) (*models.EventSubscription, error) {
	k := middleware.GetAPIKey(c)
	if k != nil && len(k.Constraints) > 0 {
		var cons models.APIKeyConstraints
		if json.Unmarshal(k.Constraints, &cons) != nil || len(cons.FaxBoxes) > 0 ||
			(cons.Extensions != nil && len(cons.Extensions.Tags) > 0) {
			return nil, problem(c, http.StatusForbidden, "out_of_scope",
				"A key limited to some extensions or fax boxes can't read event feeds: use a key without those limits")
		}
	}
	id, err := uuid.Parse(strings.TrimSpace(c.Query("subscription")))
	if err != nil {
		return nil, problem(c, http.StatusBadRequest, "subscription_required",
			"Name the feed with ?subscription=<id>: a pull subscription's id, from Settings → Integrations")
	}
	var s models.EventSubscription
	if h.DB.Where("uuid = ? AND tenant_id = ?", id, middleware.GetTenantID(c)).First(&s).Error != nil {
		return nil, problem(c, http.StatusNotFound, "not_found", "No such subscription")
	}
	if !s.Pull {
		return nil, problem(c, http.StatusConflict, "not_pull", "This subscription sends its events to a connector; make it a pull subscription to read it here")
	}
	if !s.Enabled {
		return nil, problem(c, http.StatusConflict, "disabled", "This subscription is turned off")
	}
	return &s, nil
}

// feedStart reads where to start: a cursor, "latest" (only what happens
// from now on) or nothing (the oldest the feed still holds).
func (h *Handler) feedStart(c *fiber.Ctx, raw string, s *models.EventSubscription) (uint, error) {
	switch raw = strings.TrimSpace(raw); raw {
	case "":
		return 0, nil
	case "latest":
		return events.Latest(h.DB, s.TenantID, feedNow()), nil
	}
	n, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return 0, problem(c, http.StatusBadRequest, "invalid_cursor", `"after" is a cursor from an earlier read, or "latest"`)
	}
	return uint(n), nil
}

func touchFeed(db *gorm.DB, s *models.EventSubscription, now time.Time) {
	if s.LastReadAt == nil || now.Sub(*s.LastReadAt) > feedTouchInterval {
		db.Model(&models.EventSubscription{}).Where("id = ?", s.ID).Update("last_read_at", now)
		s.LastReadAt = &now
	}
}

// V1ListEvents: GET /v1/events?subscription=&after=&limit=&wait=
// With wait (seconds, up to 30) it holds the request until there's an
// event or the time is up: a long poll.
func (h *Handler) V1ListEvents(c *fiber.Ctx) error {
	s, err := h.v1Feed(c)
	if err != nil {
		return done(err)
	}
	after, err := h.feedStart(c, c.Query("after"), s)
	if err != nil {
		return done(err)
	}
	limit := c.QueryInt("limit", defaultEventsLimit)
	if limit < 1 || limit > events.MaxFeedPage {
		return middleware.Problem(c, http.StatusBadRequest, "invalid_limit", fmt.Sprintf("limit is 1 to %d", events.MaxFeedPage))
	}
	wait := time.Duration(c.QueryInt("wait", 0)) * time.Second
	if wait < 0 || wait > maxEventWait {
		return middleware.Problem(c, http.StatusBadRequest, "invalid_wait", "wait is 0 to 30 seconds")
	}
	deadline := feedNow().Add(wait)
	for {
		out, next, more := events.ReadFeed(h.DB, *s, after, limit, feedNow())
		if len(out) > 0 || !feedNow().Before(deadline) {
			touchFeed(h.DB, s, feedNow())
			data := make([]json.RawMessage, len(out))
			for i, e := range out {
				data[i] = e.Envelope
			}
			return c.JSON(fiber.Map{"data": data, "next_after": strconv.FormatUint(uint64(next), 10), "more": more})
		}
		after = next
		time.Sleep(time.Second)
	}
}

var (
	streamsMu sync.Mutex
	streams   = map[uint]int{} // open streams per key
)

func claimStream(keyID uint) bool {
	streamsMu.Lock()
	defer streamsMu.Unlock()
	if streams[keyID] >= maxStreamsPerKey {
		return false
	}
	streams[keyID]++
	return true
}

func releaseStream(keyID uint) {
	streamsMu.Lock()
	defer streamsMu.Unlock()
	if streams[keyID]--; streams[keyID] <= 0 {
		delete(streams, keyID)
	}
}

// V1StreamEvents: GET /v1/events/stream?subscription=&after= sends the
// feed as server-sent events, each with its cursor as the id, so a client
// that reconnects with Last-Event-ID carries on where it was. With no
// cursor it starts from now. It ends after an hour (clients reconnect),
// or when the key or the subscription stops being usable.
func (h *Handler) V1StreamEvents(c *fiber.Ctx) error {
	s, err := h.v1Feed(c)
	if err != nil {
		return done(err)
	}
	from := c.Get("Last-Event-ID")
	if from == "" {
		from = c.Query("after", "latest")
	}
	after, err := h.feedStart(c, from, s)
	if err != nil {
		return done(err)
	}
	k := middleware.GetAPIKey(c)
	var keyID uint
	if k != nil {
		keyID = k.ID
	}
	if !claimStream(keyID) {
		return middleware.Problem(c, http.StatusTooManyRequests, "too_many_streams",
			fmt.Sprintf("A key can have at most %d streams open", maxStreamsPerKey))
	}
	c.Set("Content-Type", "text/event-stream")
	c.Set("Cache-Control", "no-cache")
	c.Set("X-Accel-Buffering", "no") // proxies: don't hold it back
	db, sub := h.DB, *s
	c.Context().SetBodyStreamWriter(func(w *bufio.Writer) {
		defer releaseStream(keyID)
		started := feedNow()
		lastBeat, lastCheck := started, started
		fmt.Fprint(w, "retry: 3000\n\n")
		if w.Flush() != nil {
			return
		}
		for {
			now := feedNow()
			if now.Sub(lastCheck) >= streamRecheck {
				lastCheck = now
				if !streamStillAllowed(db, keyID, sub.ID, now) {
					fmt.Fprint(w, "event: end\ndata: {\"reason\":\"no_longer_allowed\"}\n\n")
					w.Flush()
					return
				}
			}
			if now.Sub(started) >= streamMaxLife {
				fmt.Fprint(w, "event: end\ndata: {\"reason\":\"reconnect\"}\n\n")
				w.Flush()
				return
			}
			out, next, _ := events.ReadFeed(db, sub, after, events.MaxFeedPage, now)
			after = next
			for _, e := range out {
				fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", e.Cursor, e.Type, e.Envelope)
			}
			if len(out) > 0 || now.Sub(lastBeat) >= streamHeartbeat {
				if len(out) == 0 {
					fmt.Fprint(w, ": ping\n\n")
				}
				lastBeat = now
				if w.Flush() != nil { // the client went away
					return
				}
				touchFeed(db, &sub, now)
			}
			time.Sleep(time.Second)
		}
	})
	return nil
}

// streamStillAllowed: the key isn't revoked or expired and still has
// events:read, and the subscription is still an enabled pull feed.
func streamStillAllowed(db *gorm.DB, keyID, subID uint, now time.Time) bool {
	var k models.APIKey
	if keyID == 0 || db.First(&k, keyID).Error != nil || k.RevokedAt != nil || (k.ExpiresAt != nil && now.After(*k.ExpiresAt)) {
		return false
	}
	hasScope := false
	for _, sc := range k.Scopes {
		if sc == "events:read" {
			hasScope = true
		}
	}
	var s models.EventSubscription
	return hasScope && db.First(&s, subID).Error == nil && s.Pull && s.Enabled
}
