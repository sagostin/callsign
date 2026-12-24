package messaging

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"callsign/config"
	"callsign/models"
	"callsign/utils/egress"
)

func TestMediaTokens(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	tok := MediaToken("s3cret", 42, now.Add(time.Hour))
	if id, ok := ParseMediaToken("s3cret", tok, now); !ok || id != 42 {
		t.Fatalf("round trip: %d %v", id, ok)
	}
	for name, c := range map[string]struct {
		secret, tok string
		at          time.Time
	}{
		"expired":      {"s3cret", tok, now.Add(2 * time.Hour)},
		"other secret": {"other", tok, now},
		"other file":   {"s3cret", strings.Replace(tok, "42.", "43.", 1), now},
		"longer":       {"s3cret", strings.Replace(tok, ".1800", ".1900", 1), now},
		"no secret":    {"", MediaToken("", 42, now.Add(time.Hour)), now},
		"garbage":      {"s3cret", "abc", now},
	} {
		if _, ok := ParseMediaToken(c.secret, c.tok, c.at); ok {
			t.Errorf("%s: accepted", name)
		}
	}
}

func pngOf(t *testing.T, w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	r := rand.New(rand.NewSource(1)) // noise: doesn't compress
	for x := 0; x < w; x++ {
		for y := 0; y < h; y++ {
			img.Set(x, y, color.RGBA{uint8(r.Intn(256)), uint8(r.Intn(256)), uint8(r.Intn(256)), 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestPrepareMedia(t *testing.T) {
	m := &Manager{Config: &config.Config{MaxMMSSizeKB: 100}, Transcoder: NewTranscoder(TranscodeConfig{MaxSizeKB: 100, MaxWidth: 1920, MaxHeight: 1920})}
	small := pngOf(t, 40, 40)
	got, err := m.PrepareMedia([]MediaItem{{ContentType: "image/png; charset=x", Data: small, FileName: "a.png"}})
	if err != nil || len(got) != 1 || got[0].ContentType != "image/png" || !bytes.Equal(got[0].Data, small) {
		t.Fatalf("small png: %+v %v", got, err)
	}
	// A big picture is resized under the limit.
	big := pngOf(t, 600, 600)
	if len(big) <= 100<<10 {
		t.Fatalf("test picture too small: %d", len(big))
	}
	got, err = m.PrepareMedia([]MediaItem{{ContentType: "image/png", Data: big, FileName: "big.png"}})
	if err != nil || len(got[0].Data) > 100<<10 || got[0].ContentType != "image/jpeg" || got[0].FileName != "big.jpg" {
		t.Fatalf("big png: %d bytes %s %s %v", len(got[0].Data), got[0].ContentType, got[0].FileName, err)
	}
	for name, items := range map[string][]MediaItem{
		"svg":      {{ContentType: "image/svg+xml", Data: []byte("<svg/>")}},
		"html":     {{ContentType: "text/html", Data: []byte("<b>")}},
		"too many": make([]MediaItem, 11),
		"big pdf":  {{ContentType: "application/pdf", Data: make([]byte, 200<<10)}},
	} {
		if _, err := m.PrepareMedia(items); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// A stored attachment goes to the carrier as a signed link with its type;
// with no PUBLIC_URL the send fails with the reason rather than going out
// without its pictures.
func TestQueueSendsMediaLinks(t *testing.T) {
	db := testDB(t)
	fp := &fakeProvider{}
	w := NewQueueWorker(db, map[uint]SMSProvider{1: fp})
	m := &Manager{DB: db, Config: &config.Config{PublicURL: "https://pbx.example", JWTSecret: "s3cret"}, Queue: w}
	w.MediaLink = m.MediaLink
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	db.Create(&models.MessagingProvider{ID: 1, Name: "C", Type: "fake", Enabled: true})
	provID := uint(1)
	db.Create(&models.Destination{TenantID: 1, DestinationNumber: "+15550001111", SMSEnabled: true, SMSProviderID: &provID})
	msg := models.ChatMessage{TenantID: 1, ThreadID: 1, SenderType: "user", Body: "menu", Status: "pending"}
	db.Create(&msg)
	att := models.ChatAttachment{MessageID: msg.ID, TenantID: 1, FileName: "menu.jpg", ContentType: "image/jpeg", FileSize: 3,
		DataBase64: base64.StdEncoding.EncodeToString([]byte("jpg"))}
	db.Create(&att)
	send := func() models.MessageQueueItem {
		if err := m.Send(Outbound{TenantID: 1, From: "+15550001111", To: "+15559990000", Body: "menu", Media: []MediaItem{{ContentType: "image/jpeg"}}, ChatMessageID: &msg.ID}); err != nil {
			t.Fatal(err)
		}
		w.processBatch(context.Background())
		var item models.MessageQueueItem
		db.Last(&item)
		return item
	}
	if item := send(); item.Status != "sent" || len(fp.sent) != 1 {
		t.Fatalf("sent: %+v %+v", item, fp.sent)
	}
	r := fp.sent[0]
	prefix := "https://pbx.example/api/media/m/"
	if len(r.MediaURLs) != 1 || !strings.HasPrefix(r.MediaURLs[0], prefix) || len(r.Media) != 1 || r.Media[0].ContentType != "image/jpeg" || r.Media[0].FileName != "menu.jpg" {
		t.Fatalf("request: %+v", r)
	}
	if id, ok := ParseMediaToken("s3cret", strings.TrimPrefix(r.MediaURLs[0], prefix), time.Now()); !ok || id != att.ID {
		t.Fatalf("link names %d %v", id, ok)
	}

	m.Config.PublicURL = ""
	item := send()
	if item.Status != models.MsgStatusFailed || !strings.Contains(item.LastError, "PUBLIC_URL") || len(fp.sent) != 1 {
		t.Fatalf("without PUBLIC_URL: %+v, sends %d", item, len(fp.sent))
	}
}

// Inbound media is fetched and kept, since carriers' links expire; one
// that can't be fetched keeps its link.
func TestInboundMediaKept(t *testing.T) {
	egress.SetAllowedCIDRs([]string{"127.0.0.0/8"})
	t.Cleanup(func() { egress.SetAllowedCIDRs(nil) })
	pic := pngOf(t, 10, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gone" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Write(pic)
	}))
	defer srv.Close()

	db := testDB(t)
	db.AutoMigrate(&models.EventSubscription{}, &models.EventOutbox{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	db.Create(&models.Destination{TenantID: 1, DestinationNumber: "+15550001111", SMSEnabled: true, SMSMode: "shared"})
	m := &Manager{DB: db, Config: &config.Config{}, FetchMediaNow: true}
	if err := m.RouteInboundSMS("+15550001111", "+15559990000", "", []string{srv.URL + "/photo.png?sig=1", srv.URL + "/gone"}); err != nil {
		t.Fatal(err)
	}
	var atts []models.ChatAttachment
	db.Order("id").Find(&atts)
	if len(atts) != 2 || atts[0].ContentType != "image/png" || atts[0].FileName != "photo.png" || atts[0].FileSize != int64(len(pic)) ||
		atts[0].DataBase64 != base64.StdEncoding.EncodeToString(pic) {
		t.Fatalf("kept: %+v", atts)
	}
	if atts[1].DataBase64 != "" || atts[1].ExternalURL != srv.URL+"/gone" {
		t.Fatalf("not fetched: %+v", atts[1])
	}
}
