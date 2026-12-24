package events

import (
	"context"
	"strings"
	"testing"
	"time"

	"callsign/models"
)

// A pull feed reads what its subscription takes, in order, skips what
// isn't its own, and moves its cursor past rows it doesn't take.
func TestReadFeed(t *testing.T) {
	db, rec, srv, w, _ := setup(t)
	defer srv.Close()
	conn := models.Connector{TenantID: 1, Name: "C", URL: srv.URL, Enabled: true}
	db.Create(&conn)
	db.Create(&models.EventSubscription{TenantID: 1, ConnectorID: conn.ID, Events: []string{"message.*"}, Enabled: true})
	early := models.EventOutbox{EventID: "evt_early", TenantID: 1, Type: "cdr.created", Sequence: 1, Envelope: `{"id":"evt_early"}`}
	db.Create(&early) // before the feed existed
	feed := models.EventSubscription{TenantID: 1, Events: []string{"cdr.*", "voicemail.received"}, Pull: true, Enabled: true,
		ExternalCallsOnly: true}
	db.Create(&feed)
	time.Sleep(10 * time.Millisecond)

	Publish(db, 1, "cdr.created", map[string]string{"n": "1"}, Options{})
	Publish(db, 1, "cdr.created", map[string]string{"n": "internal"}, Options{Internal: true})
	Publish(db, 1, "message.received", map[string]string{"n": "not taken"}, Options{})
	Publish(db, 2, "cdr.created", map[string]string{"n": "other tenant"}, Options{})
	Publish(db, 1, "voicemail.received", map[string]string{"n": "2"}, Options{})
	if _, err := Queue(db, 1, conn.ID, "", "cdr.created", map[string]string{"n": "direct"}); err != nil {
		t.Fatal(err)
	}
	Publish(db, 1, "cdr.created", map[string]string{"n": "3"}, Options{})

	// Nothing is due to be sent: the feed gets no deliveries.
	w.Tick(context.Background())
	var n int64
	db.Model(&models.EventDelivery{}).Where("subscription_id = ?", feed.ID).Count(&n)
	if n != 0 {
		t.Fatalf("the feed got %d deliveries", n)
	}
	_ = rec

	if out, _, _ := ReadFeed(db, feed, 0, 10, time.Now()); len(out) != 0 {
		t.Fatalf("unsettled rows read: %d", len(out))
	}
	later := time.Now().Add(Settle + time.Second)
	out, next, more := ReadFeed(db, feed, 0, 2, later)
	if len(out) != 2 || !more || !strings.Contains(string(out[0].Envelope), `"n":"1"`) || out[1].Type != "voicemail.received" {
		t.Fatalf("page 1: %d %v %+v", len(out), more, out)
	}
	if next != out[1].Cursor {
		t.Fatalf("cursor %d, want %d", next, out[1].Cursor)
	}
	out, next2, more := ReadFeed(db, feed, next, 10, later)
	if len(out) != 1 || more || !strings.Contains(string(out[0].Envelope), `"n":"3"`) {
		t.Fatalf("page 2: %+v", out)
	}
	// Nothing new: the cursor stays where it got to.
	if out, n3, _ := ReadFeed(db, feed, next2, 10, later); len(out) != 0 || n3 != next2 {
		t.Fatalf("page 3: %d %d %d", len(out), n3, next2)
	}
	// Unmatched rows still move the cursor on.
	Publish(db, 1, "message.received", map[string]string{"n": "x"}, Options{})
	if out, n4, _ := ReadFeed(db, feed, next2, 10, time.Now().Add(Settle+time.Second)); len(out) != 0 || n4 <= next2 {
		t.Fatalf("cursor didn't move past an unmatched row: %d", n4)
	}
	if Latest(db, 1, time.Now().Add(Settle+time.Second)) == 0 {
		t.Fatal("latest")
	}
}

// A pull subscription alone is enough for events to be kept.
func TestPullSubscriptionKeepsEvents(t *testing.T) {
	db := testDB(t)
	Publish(db, 1, "cdr.created", map[string]string{}, Options{})
	db.Create(&models.EventSubscription{TenantID: 1, Events: []string{"*"}, Pull: true, Enabled: true})
	Publish(db, 1, "cdr.created", map[string]string{}, Options{})
	var n int64
	db.Model(&models.EventOutbox{}).Count(&n)
	if n != 1 {
		t.Fatalf("outbox rows: %d", n)
	}
}
