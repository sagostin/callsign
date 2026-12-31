package handlers

import (
	"strings"
	"testing"
	"time"

	"callsign/config"
	"callsign/middleware"
	"callsign/models"
	"callsign/services/push"

	"github.com/gofiber/fiber/v2"
)

type declines map[string]bool

func (d declines) Decline(id string) bool { return d[id] }

// People have their own softphone ring while it's closed, and nobody else's.
func TestPushSubscription(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.User{}, &models.Extension{}, &models.ExtensionProfile{}, &models.ClientRegistration{}, &models.AuthSession{},
		&models.PushSubscription{}, &models.PushKey{}, &models.SettingValue{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	mine, theirs := uint(1), uint(2)
	db.Create(&models.Extension{ID: 1, TenantID: 1, Extension: "1001", Enabled: true})
	db.Create(&models.Extension{ID: 2, TenantID: 1, Extension: "1002", Enabled: true})
	for user, ext := range map[string]*uint{"web_1001_a": &mine, "web_1001_b": &mine, "web_1002_a": &theirs} {
		if err := db.Create(&models.ClientRegistration{TenantID: 1, ExtensionID: ext, EndpointType: models.EndpointTypeWebClient, RegistrationUser: user, Enabled: true}).Error; err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	db.Create(&models.AuthSession{Key: "s1", ExtensionID: &mine, LastSeenAt: now, IdleUntil: now.Add(time.Hour), ExpiresAt: now.Add(100 * time.Hour)})

	h := &Handler{DB: db, Config: &config.Config{}, Push: push.New(db, ""), Wake: declines{"abc": true}}
	app := tenantApp(1)
	app.Use(func(c *fiber.Ctx) error {
		tid := uint(1)
		c.Locals("claims", &middleware.Claims{ExtensionID: &mine, TenantID: &tid})
		c.Locals("session_id", "s1")
		return c.Next()
	})
	app.Get("/push", h.GetPushKey)
	app.Put("/push/:user", h.SubscribePush)
	app.Delete("/push/:user", h.UnsubscribePush)
	app.Post("/decline/:id", h.DeclineWake)

	st, raw := doJSON(t, app, "GET", "/push", "")
	key := strings.TrimSuffix(strings.TrimPrefix(string(raw), `{"key":"`), `"}`)
	if st != 200 || len(key) != 87 {
		t.Fatalf("key: %d %s", st, raw)
	}
	// Any point on the curve will do for the browser's key.
	body := func(at string) string {
		return `{"endpoint":"` + at + `","keys":{"p256dh":"` + key + `","auth":"AAAAAAAAAAAAAAAAAAAAAA"}}`
	}
	for user, want := range map[string]int{"web_1002_a": 404, "web_9": 404, "web_1001_a": 200} {
		if st, raw := doJSON(t, app, "PUT", "/push/"+user, body("https://push.example/1")); st != want {
			t.Errorf("%s: %d %s", user, st, raw)
		}
	}
	if st, _ := doJSON(t, app, "PUT", "/push/web_1001_a", body("https://10.0.0.1/1")); st != 400 {
		t.Errorf("an address inside: %d", st)
	}
	// Not being used no longer ends this sign-in.
	var s models.AuthSession
	db.First(&s)
	if !s.RingsClosed || !s.IdleUntil.Equal(s.ExpiresAt) {
		t.Errorf("sign-in: %+v", s)
	}
	// The browser has one address, so another sign-in on it takes over.
	doJSON(t, app, "PUT", "/push/web_1001_a", body("https://push.example/2"))
	doJSON(t, app, "PUT", "/push/web_1001_b", body("https://push.example/2"))
	var subs []models.PushSubscription
	db.Find(&subs)
	if len(subs) != 1 || subs[0].Endpoint != "https://push.example/2" || subs[0].ExtensionID != 1 {
		t.Errorf("subscriptions: %+v", subs)
	}
	if st, _ := doJSON(t, app, "DELETE", "/push/web_1001_b", ""); st != 200 {
		t.Errorf("off: %d", st)
	}
	var n int64
	db.Model(&models.PushSubscription{}).Count(&n)
	db.First(&s)
	if n != 0 || s.RingsClosed {
		t.Errorf("after turning it off: %d left, %v", n, s.RingsClosed)
	}
	for id, want := range map[string]int{"abc": 200, "abd": 404} {
		if st, _ := doJSON(t, app, "POST", "/decline/"+id, ""); st != want {
			t.Errorf("decline %s: %d", id, st)
		}
	}
}

// A closed app that's being rung shows as its extension ringing, not as a
// call of its own.
func TestPanelClosedApp(t *testing.T) {
	const dom, wake = "one.test", models.WakeLeg + "127.0.0.1:9001 async full-"
	exts := []models.Extension{{ID: 1, Extension: "1001"}, {ID: 2, Extension: "1002"}}
	rows := []string{
		leg("a", "a", "sofia/internal/1002@x", "inbound", "EARLY", "1002@"+dom, dom),
		leg("b", "a", wake+"a", "outbound", "RINGING", "1001@"+dom, "default"),
		leg("c", "", wake+"b", "inbound", "RINGING", "1001@"+dom, "default"),
	}
	look := func(rows ...string) string {
		legs, _ := parsePanelLegs(`{"rows":[` + strings.Join(rows, ",") + `]}`)
		got, calls := operatorPanel(exts, nil, nil, legs, dom, time.Unix(1065, 0), true)
		out := string(got[0].Presence)
		for _, c := range calls {
			out += " " + c.UUID + ">" + c.Destination
			for _, p := range c.Parties {
				out += ":" + p.UUID
			}
		}
		return out
	}
	app := leg("d", "c", "sofia/internal/x7@x", "outbound", "RINGING", "1001@"+dom, "default")
	phone := leg("e", "a", "sofia/internal/1001@x", "outbound", "RINGING", "1001@"+dom, dom)
	for want, rows := range map[string][]string{
		"ringing a>dialled:a:b":  rows,
		"ringing a>dialled:a:b ": append(rows[:3:3], app),
		"ringing a>dialled:a:e":  append(rows[:3:3], phone),
		"ringing b>1001:b":       {leg("b", "", wake+"a", "outbound", "RINGING", "1001@"+dom, "default"), rows[2]}, // from a queue
	} {
		if got := look(rows...); got != strings.TrimSpace(want) {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
