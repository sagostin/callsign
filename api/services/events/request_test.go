package events

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"callsign/models"
)

// A feature code's request goes straight to its connector, with the
// outbox's signing and retries, and never to subscriptions.
func TestQueueToConnector(t *testing.T) {
	db, rcv, srv, w, now := setup(t)
	conn := models.Connector{TenantID: 1, Name: "PMS", URL: srv.URL + "/hooks", SigningSecretEnc: models.SealSecret("whsec_x"), Enabled: true, TimeoutMS: 2000}
	db.Create(&conn)
	// A subscription to everything mustn't get it.
	other := models.Connector{TenantID: 1, Name: "Other", URL: srv.URL + "/other", Enabled: true}
	db.Create(&other)
	db.Create(&models.EventSubscription{TenantID: 1, ConnectorID: other.ID, Events: []string{"*"}, Enabled: true})

	rcv.statuses = []int{503}
	id, err := Queue(db, 1, conn.ID, "rooms/2104", "feature_code.request", map[string]string{"request_key": "room_status"})
	if err != nil || !strings.HasPrefix(id, "evt_") {
		t.Fatalf("queue: %q %v", id, err)
	}
	w.Tick(context.Background())
	var d models.EventDelivery
	db.Where("event_id = ?", id).First(&d)
	if len(rcv.reqs) != 1 || d.Status != models.DeliveryRetry || d.LastHTTP != 503 || d.SubscriptionID != 0 || d.ConnectorID != conn.ID {
		t.Fatalf("first try: %d requests, %+v", len(rcv.reqs), d)
	}
	r := rcv.reqs[0]
	if r.URL.Path != "/hooks/rooms/2104" || r.Header.Get("CallSign-Event-Type") != "feature_code.request" ||
		!verify("whsec_x", r.Header.Get(SignatureHeader), rcv.bodies[0]) {
		t.Errorf("request: %s %v", r.URL.Path, r.Header)
	}
	var env Envelope
	json.Unmarshal([]byte(rcv.bodies[0]), &env)
	if env.ID != id || env.Tenant.Domain != "t.test" {
		t.Errorf("envelope: %+v", env)
	}

	// Retried later, and then delivered; the subscription got nothing.
	*now = now.Add(time.Hour)
	w.Tick(context.Background())
	db.First(&d, d.ID)
	if d.Status != models.DeliveryDelivered || len(rcv.reqs) != 2 {
		t.Errorf("retry: %+v", d)
	}
	for _, r := range rcv.reqs {
		if r.URL.Path == "/other" {
			t.Error("a subscription got the request")
		}
	}

	// A connector that's off holds it; a deleted one ends it.
	db.Model(&conn).Update("enabled", false)
	id2, _ := Queue(db, 1, conn.ID, "", "feature_code.request", nil)
	w.Tick(context.Background())
	d = models.EventDelivery{}
	db.Where("event_id = ?", id2).First(&d)
	if d.Status != models.DeliveryRetry || !strings.Contains(d.LastError, "connector is off") || len(rcv.reqs) != 2 {
		t.Errorf("connector off: %+v", d)
	}
	db.Delete(&conn)
	*now = now.Add(time.Hour)
	w.Tick(context.Background())
	db.First(&d, d.ID)
	if d.Status != models.DeliveryDead || !strings.Contains(d.LastError, "deleted") {
		t.Errorf("connector deleted: %+v", d)
	}
}

// A waiting caller's request is sent now, with its own timeout, and kept
// in the delivery log.
func TestCallConnector(t *testing.T) {
	db, _, _, _, _ := setup(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/slow") {
			time.Sleep(300 * time.Millisecond)
		}
		w.Write([]byte(`{"action":"say","text":"Two items added."}`))
	}))
	defer srv.Close()
	conn := models.Connector{TenantID: 1, Name: "PMS", URL: srv.URL, Enabled: true, TimeoutMS: 5000}
	db.Create(&conn)
	r, id := Call(db, 1, &conn, "minibar", "feature_code.request", map[string]string{"request_key": "minibar"}, time.Second)
	if !r.OK() || !strings.Contains(r.Response, "Two items") {
		t.Fatalf("call: %+v", r)
	}
	var d models.EventDelivery
	db.Where("event_id = ?", id).First(&d)
	if d.Status != models.DeliveryDelivered || d.ConnectorID != conn.ID || d.Path != "minibar" || d.Attempts != 1 {
		t.Errorf("logged: %+v", d)
	}
	r, id = Call(db, 1, &conn, "slow", "feature_code.request", nil, 100*time.Millisecond)
	d = models.EventDelivery{}
	db.Where("event_id = ?", id).First(&d)
	if r.OK() || d.Status != models.DeliveryDead {
		t.Errorf("timed out: %+v %+v", r, d)
	}
}
