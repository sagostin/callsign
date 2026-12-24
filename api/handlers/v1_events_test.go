package handlers

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/events"

	"github.com/gofiber/fiber/v2"
)

// Pull feeds: read with events:read by polling (with a cursor and a long
// wait) or as a stream; push subscriptions and limited keys are refused.
func TestV1EventFeeds(t *testing.T) {
	db := newTestDB(t, &models.TenantProfile{}, &models.Tenant{}, &models.ModuleState{}, &models.APIKey{}, &models.APIIdempotency{},
		&models.Connector{}, &models.EventSubscription{}, &models.EventOutbox{}, &models.EventDelivery{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	conn := models.Connector{TenantID: 1, Name: "PMS", URL: "https://pms.example.com", Enabled: true}
	db.Create(&conn)
	feed := models.EventSubscription{TenantID: 1, Events: []string{"extension.*"}, Pull: true, Enabled: true}
	push := models.EventSubscription{TenantID: 1, ConnectorID: conn.ID, Events: []string{"extension.*"}, Enabled: true}
	db.Create(&feed)
	db.Create(&push)
	time.Sleep(10 * time.Millisecond)
	events.Publish(db, 1, "extension.updated", map[string]string{"extension": "100"}, events.Options{})
	events.Publish(db, 1, "extension.reset", map[string]string{"extension": "101"}, events.Options{})

	shift := 5 * time.Second // past the settle time
	feedNow = func() time.Time { return time.Now().Add(shift) }
	t.Cleanup(func() { feedNow, streamMaxLife = time.Now, defaultStreamLife })

	h := &Handler{DB: db}
	admin := tenantApp(1)
	admin.Post("/keys", h.CreateAPIKey)
	mk := func(body string) string {
		st, raw := doJSON(t, admin, "POST", "/keys", body)
		var out struct{ Token string }
		json.Unmarshal(raw, &out)
		if st != 201 {
			t.Fatalf("key: %d %s", st, raw)
		}
		return out.Token
	}
	reader := mk(`{"name":"Feed","scopes":["events:read"]}`)
	limited := mk(`{"name":"Rooms","scopes":["events:read","extensions:read"],"constraints":{"extensions":{"tags":["room"]}}}`)
	other := mk(`{"name":"Other","scopes":["extensions:read"]}`)

	v1 := fiber.New()
	v1.Use(middleware.RequireAPIKey(db, middleware.NewRateLimiter(1000, 1000)))
	v1.Get("/events", middleware.RequireScope("events:read"), h.V1ListEvents)
	v1.Get("/events/stream", middleware.RequireScope("events:read"), h.V1StreamEvents)
	q := "/events?subscription=" + feed.UUID.String()

	for _, c := range []struct {
		path, token, code string
		status            int
	}{
		{"/events", reader, "subscription_required", 400},
		{"/events?subscription=" + push.UUID.String(), reader, "not_pull", 409},
		{q, limited, "out_of_scope", 403},
		{q, other, "insufficient_scope", 403},
		{q + "&after=x", reader, "invalid_cursor", 400},
		{q + "&wait=60", reader, "invalid_wait", 400},
	} {
		if st, raw, _ := keyRequest(t, v1, "GET", c.path, c.token, ""); st != c.status || problemCode(raw) != c.code {
			t.Errorf("%s: %d %s", c.path, st, raw)
		}
	}

	st, raw, _ := keyRequest(t, v1, "GET", q, reader, "")
	var page struct {
		Data []struct {
			ID   string `json:"id"`
			Type string `json:"type"`
		} `json:"data"`
		Next string `json:"next_after"`
		More bool   `json:"more"`
	}
	json.Unmarshal(raw, &page)
	if st != 200 || len(page.Data) != 2 || page.Data[0].Type != "extension.updated" || page.Next == "" || page.More {
		t.Fatalf("read: %d %s", st, raw)
	}
	db.First(&feed, feed.ID)
	if feed.LastReadAt == nil {
		t.Fatal("last read not recorded")
	}

	slow := func(path string, hdr ...string) (int, string, time.Duration) {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer "+reader)
		for i := 0; i+1 < len(hdr); i += 2 {
			req.Header.Set(hdr[i], hdr[i+1])
		}
		start := time.Now()
		resp, err := v1.Test(req, 10000)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b), time.Since(start)
	}
	// A long poll with nothing new waits, then answers empty.
	if st, body, took := slow(q + "&after=" + page.Next + "&wait=1"); st != 200 || !strings.Contains(body, `"data":[]`) || took < 900*time.Millisecond {
		t.Fatalf("long poll: %d %s %v", st, body, took)
	}
	if _, body, _ := slow(q + "&after=latest"); !strings.Contains(body, `"data":[]`) {
		t.Fatalf("latest: %s", body)
	}

	// The stream sends both from the start, with cursors as ids, then ends.
	streamMaxLife = 1500 * time.Millisecond
	st, body, _ := slow("/events/stream?subscription=" + feed.UUID.String() + "&after=0")
	if st != 200 || strings.Count(body, "\nevent: extension.") != 2 || !strings.Contains(body, "id: ") || !strings.Contains(body, `"reason":"reconnect"`) {
		t.Fatalf("stream: %d %q", st, body)
	}
	// Last-Event-ID carries on after the first.
	first := strings.SplitN(strings.SplitN(body, "id: ", 2)[1], "\n", 2)[0]
	if _, body, _ = slow("/events/stream?subscription="+feed.UUID.String(), "Last-Event-ID", first); strings.Count(body, "\nevent: extension.") != 1 ||
		!strings.Contains(body, "extension.reset") {
		t.Fatalf("resume: %q", body)
	}
}
