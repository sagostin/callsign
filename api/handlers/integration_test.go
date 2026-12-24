package handlers

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"callsign/config"
	"callsign/middleware"
	"callsign/models"
	"callsign/utils/egress"

	"github.com/gofiber/fiber/v2"
)

func TestIntegrationHandlers(t *testing.T) {
	db := newTestDB(t, &models.Connector{}, &models.EventSubscription{}, &models.EventOutbox{}, &models.EventDelivery{},
		&models.Destination{})
	h := &Handler{DB: db, Config: &config.Config{}}
	app := func(tenant uint) *fiber.App {
		a := fiber.New()
		a.Use(func(c *fiber.Ctx) error {
			c.Locals("claims", &middleware.Claims{UserID: 1})
			c.Locals("user_id", uint(1))
			c.Locals("role", models.RoleTenantAdmin)
			c.Locals("tenant_id", tenant)
			return c.Next()
		})
		a.Get("/connectors", h.ListConnectors)
		a.Post("/connectors", h.CreateConnector)
		a.Put("/connectors/:id", h.UpdateConnector)
		a.Delete("/connectors/:id", h.DeleteConnector)
		a.Post("/connectors/:id/test", h.TestConnector)
		a.Post("/connectors/:id/rotate-secret", h.RotateConnectorSecret)
		a.Post("/subscriptions", h.CreateSubscription)
		a.Put("/subscriptions/:id", h.UpdateSubscription)
		a.Delete("/subscriptions/:id", h.DeleteSubscription)
		a.Post("/deliveries/:id/redeliver", h.RedeliverDelivery)
		a.Get("/deliveries", h.ListDeliveries)
		return a
	}
	admin, other := app(1), app(2)
	db.Create(&models.Destination{TenantID: 1, DestinationNumber: "+15125550100", Enabled: true})

	for _, bad := range []string{
		`{"url":"https://example.com/x"}`,
		`{"name":"A","url":"ftp://example.com/x"}`,
		`{"name":"A","url":"http://127.0.0.1/hook"}`,
		`{"name":"A","url":"https://example.com/x","auth_type":"bearer"}`,
		`{"name":"A","url":"https://example.com/x","auth_type":"basic","auth_secret":"p"}`,
		`{"name":"A","url":"https://example.com/x","auth_type":"header","auth_header_name":"X Bad","auth_secret":"p"}`,
		`{"name":"A","url":"https://example.com/x","timeout_ms":60000}`,
	} {
		if st, raw := doJSON(t, admin, "POST", "/connectors", bad); st != 400 {
			t.Errorf("%s: %d %s", bad, st, raw)
		}
	}
	st, raw := doJSON(t, admin, "POST", "/connectors", `{"name":"CRM","url":"https://example.com/hooks","auth_type":"bearer","auth_secret":"tok-1"}`)
	if st != 201 {
		t.Fatalf("create: %d %s", st, raw)
	}
	var created struct {
		Connector struct {
			ID            uint `json:"id"`
			HasAuthSecret bool `json:"has_auth_secret"`
		} `json:"connector"`
		SigningSecret string `json:"signing_secret"`
	}
	json.Unmarshal(raw, &created)
	if !strings.HasPrefix(created.SigningSecret, "whsec_") || !created.Connector.HasAuthSecret || strings.Contains(string(raw), "tok-1") {
		t.Fatalf("create answer: %s", raw)
	}
	var conn models.Connector
	db.First(&conn, created.Connector.ID)
	if models.OpenSecret(conn.AuthSecretEnc) != "tok-1" || models.OpenSecret(conn.SigningSecretEnc) != created.SigningSecret {
		t.Fatal("secrets not stored")
	}
	cid := idText(conn.ID)
	if st, _ := doJSON(t, other, "PUT", "/connectors/"+cid, `{"name":"X"}`); st != 404 {
		t.Fatalf("another tenant edited it: %d", st)
	}
	// An edit without the secret keeps it.
	if st, raw := doJSON(t, admin, "PUT", "/connectors/"+cid, `{"name":"CRM 2","timeout_ms":3000}`); st != 200 {
		t.Fatalf("update: %d %s", st, raw)
	}
	db.First(&conn, conn.ID)
	if conn.Name != "CRM 2" || models.OpenSecret(conn.AuthSecretEnc) != "tok-1" {
		t.Fatalf("after update: %+v", conn)
	}
	st, raw = doJSON(t, admin, "POST", "/connectors/"+cid+"/rotate-secret", ``)
	if st != 200 || !strings.Contains(string(raw), `"rotating":true`) {
		t.Fatalf("rotate: %d %s", st, raw)
	}
	db.First(&conn, conn.ID)
	if models.OpenSecret(conn.PrevSigningSecretEnc) != created.SigningSecret {
		t.Fatal("the old secret isn't kept for the rotation")
	}

	// Subscriptions: known events, own numbers, own connectors.
	for _, bad := range []string{
		`{"connector_id":` + cid + `}`,
		`{"connector_id":` + cid + `,"events":["call.nope"]}`,
		`{"connector_id":` + cid + `,"events":["message.*"],"numbers":["+15125559999"]}`,
		`{"connector_id":` + cid + `,"events":["message.*"],"path":"https://elsewhere"}`,
	} {
		if st, raw := doJSON(t, admin, "POST", "/subscriptions", bad); st != 400 {
			t.Errorf("%s: %d %s", bad, st, raw)
		}
	}
	if st, _ := doJSON(t, other, "POST", "/subscriptions", `{"connector_id":`+cid+`,"events":["message.*"]}`); st != 400 {
		t.Fatal("another tenant used the connector")
	}
	st, raw = doJSON(t, admin, "POST", "/subscriptions", `{"connector_id":`+cid+`,"events":["message.*"],"numbers":["(512) 555-0100"],"path":"/sms"}`)
	if st != 201 {
		t.Fatalf("subscribe: %d %s", st, raw)
	}
	var sub models.EventSubscription
	json.Unmarshal(raw, &sub)
	if len(sub.Numbers) != 1 || sub.Numbers[0] != "+15125550100" {
		t.Fatalf("numbers %v", sub.Numbers)
	}
	// Call and voicemail events, outside calls only.
	st, raw = doJSON(t, admin, "POST", "/subscriptions", `{"connector_id":`+cid+`,"events":["cdr.*","voicemail.received"],"external_calls_only":true}`)
	var calls models.EventSubscription
	json.Unmarshal(raw, &calls)
	if st != 201 || !calls.ExternalCallsOnly || len(calls.Events) != 2 {
		t.Fatalf("call subscription: %d %s", st, raw)
	}
	if st, raw := doJSON(t, admin, "PUT", "/subscriptions/"+idText(calls.ID), `{"external_calls_only":false}`); st != 200 || !strings.Contains(string(raw), `"external_calls_only":false`) {
		t.Fatalf("all calls: %d %s", st, raw)
	}
	if st, _ := doJSON(t, admin, "DELETE", "/connectors/"+cid, ``); st != 409 {
		t.Fatal("deleted a connector in use")
	}
	// Turning a turned-off subscription back on clears its health.
	db.Model(&sub).Updates(map[string]interface{}{"enabled": false, "consecutive_dead": 10, "disabled_reason": "x"})
	if st, raw := doJSON(t, admin, "PUT", "/subscriptions/"+idText(sub.ID), `{"enabled":true}`); st != 200 || !strings.Contains(string(raw), `"consecutive_dead":0`) {
		t.Fatalf("re-enable: %d %s", st, raw)
	}

	// Redeliver: own tenant, finished deliveries only.
	d := models.EventDelivery{TenantID: 1, OutboxID: 1, SubscriptionID: sub.ID, EventID: "evt_1", Status: models.DeliveryDead}
	db.Create(&d)
	if st, _ := doJSON(t, other, "POST", "/deliveries/"+idText(d.ID)+"/redeliver", ``); st != 409 {
		t.Fatal("another tenant redelivered")
	}
	if st, _ := doJSON(t, admin, "POST", "/deliveries/"+idText(d.ID)+"/redeliver", ``); st != 200 {
		t.Fatal("redeliver")
	}
	if st, _ := doJSON(t, admin, "POST", "/deliveries/"+idText(d.ID)+"/redeliver", ``); st != 409 {
		t.Fatal("redelivered a pending delivery")
	}
	if st, raw := doJSON(t, other, "GET", "/deliveries", ``); st != 200 || strings.Contains(string(raw), "evt_1") {
		t.Fatalf("another tenant sees deliveries: %s", raw)
	}

	// The test send shows what went out, with the secret masked.
	egress.SetAllowedCIDRs([]string{"127.0.0.0/8"})
	t.Cleanup(func() { egress.SetAllowedCIDRs(nil) })
	var got *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.ReadAll(r.Body)
		got = r
		w.WriteHeader(204)
	}))
	defer srv.Close()
	db.Model(&conn).Update("url", srv.URL)
	st, raw = doJSON(t, admin, "POST", "/connectors/"+cid+"/test", `{"path":"/ping"}`)
	if st != 200 || !strings.Contains(string(raw), `"ok":true`) || strings.Contains(string(raw), "tok-1") || got == nil ||
		got.URL.Path != "/ping" || got.Header.Get("Authorization") != "Bearer tok-1" || got.Header.Get("CallSign-Signature") == "" {
		t.Fatalf("test send: %d %s", st, raw)
	}
}

// A pull subscription needs no connector; switching one to push needs one.
func TestPullSubscriptions(t *testing.T) {
	db := newTestDB(t, &models.Connector{}, &models.EventSubscription{}, &models.EventOutbox{}, &models.EventDelivery{})
	h := &Handler{DB: db, Config: &config.Config{}}
	a := tenantApp(1)
	a.Post("/subscriptions", h.CreateSubscription)
	a.Put("/subscriptions/:id", h.UpdateSubscription)
	if st, raw := doJSON(t, a, "POST", "/subscriptions", `{"events":["cdr.created"]}`); st != 400 {
		t.Fatalf("push with no connector: %d %s", st, raw)
	}
	st, raw := doJSON(t, a, "POST", "/subscriptions", `{"events":["cdr.created"],"pull":true,"connector_id":99,"path":"/x"}`)
	var s models.EventSubscription
	json.Unmarshal(raw, &s)
	if st != 201 || !s.Pull || s.ConnectorID != 0 || s.Path != "" {
		t.Fatalf("pull: %d %s", st, raw)
	}
	if st, raw = doJSON(t, a, "PUT", "/subscriptions/"+strconv.Itoa(int(s.ID)), `{"pull":false}`); st != 400 {
		t.Fatalf("to push with no connector: %d %s", st, raw)
	}
}
