package handlers

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"callsign/config"
	"callsign/middleware"
	"callsign/models"
	"callsign/services/messaging"

	"github.com/gofiber/fiber/v2"
)

// A text with a picture: stored with the message, queued as media, and
// fetched by the carrier through a signed link; the inbox serves it only
// to those who may see the thread, and never as a page.
func TestSendWithMedia(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.Destination{}, &models.SMSNumberAssignment{}, &models.ChatThread{}, &models.ChatMessage{},
		&models.ChatAttachment{}, &models.MessageQueueItem{}, &models.MessagingProvider{}, &models.MessageEvent{}, &models.MessagingOptOut{},
		&models.MessagingSettings{}, &models.User{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	db.Create(&models.MessagingProvider{ID: 3, Name: "C", Type: "fake", Enabled: true})
	prov := uint(3)
	db.Create(&models.Destination{TenantID: 1, DestinationNumber: "+15550001111", SMSEnabled: true, SMSMode: "shared", SMSProviderID: &prov})
	thread := models.ChatThread{TenantID: 1, Channel: models.ChannelSMS, LocalNumber: "+15550001111", RemoteNumber: "+15559990000"}
	db.Create(&thread)

	cfg := &config.Config{PublicURL: "https://pbx.example", JWTSecret: "s3cret", MaxMMSSizeKB: 600}
	mm := &messaging.Manager{DB: db, Config: cfg, Transcoder: messaging.NewTranscoder(messaging.TranscodeConfig{MaxSizeKB: 600, MaxWidth: 1920, MaxHeight: 1920}),
		Queue: messaging.NewQueueWorker(db, map[uint]messaging.SMSProvider{3: nil})}
	h := &Handler{DB: db, Config: cfg, MsgManager: mm}
	app := tenantApp(1)
	app.Post("/send", h.SendMessage)
	app.Get("/attachments/:id", h.InboxAttachment)
	app.Get("/media/m/:token", h.PublicMedia)

	post := func(files map[string]string, body string) (int, []byte) {
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		w.WriteField("thread_id", fmt.Sprint(thread.ID))
		w.WriteField("body", body)
		for name, ct := range files {
			hdr := textproto.MIMEHeader{}
			hdr.Set("Content-Disposition", fmt.Sprintf(`form-data; name="media"; filename="%s"`, name))
			hdr.Set("Content-Type", ct)
			p, _ := w.CreatePart(hdr)
			p.Write([]byte("GIF89a-ish bytes of " + name))
		}
		w.Close()
		req := httptest.NewRequest("POST", "/send", &buf)
		req.Header.Set("Content-Type", w.FormDataContentType())
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, raw
	}

	if st, raw := post(map[string]string{"x.html": "text/html"}, ""); st != 400 || !strings.Contains(string(raw), "can't be sent") {
		t.Fatalf("html: %d %s", st, raw)
	}
	inbox := &recordInbox{}
	mm.Inbox = inbox
	st, raw := post(map[string]string{"card.vcf": "text/vcard"}, "Our details")
	if st != 201 {
		t.Fatalf("send: %d %s", st, raw)
	}
	if len(inbox.kinds) != 1 || inbox.kinds[0] != "new_message" {
		t.Fatalf("live update for the reply: %v", inbox.kinds)
	}
	var out struct {
		Message models.ChatMessage `json:"message"`
	}
	json.Unmarshal(raw, &out)
	var att models.ChatAttachment
	db.First(&att)
	var item models.MessageQueueItem
	db.First(&item)
	if out.Message.ContentType != "file" || len(out.Message.Attachments) != 1 || att.MessageID != out.Message.ID || att.FileName != "card.vcf" ||
		att.ContentType != "text/vcard" || att.DataBase64 == "" || !item.HasMedia || item.ChatMessageID == nil || *item.ChatMessageID != out.Message.ID {
		t.Fatalf("stored: %+v / %+v / %+v", out.Message, att, item)
	}

	// The carrier's link, and only while it's valid.
	link, err := mm.MediaLink(att.ID)
	if err != nil || !strings.HasPrefix(link, "https://pbx.example/api/media/m/") {
		t.Fatalf("link: %s %v", link, err)
	}
	get := func(a *fiber.App, path string) (int, string, string) {
		resp, err := a.Test(httptest.NewRequest("GET", path, nil))
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header.Get("Content-Type") + "|" + resp.Header.Get("Content-Disposition"), string(b)
	}
	path := strings.TrimPrefix(link, "https://pbx.example/api")
	if st, hdr, body := get(app, path); st != 200 || !strings.HasPrefix(hdr, "text/vcard|attachment") || !strings.Contains(body, "card.vcf") {
		t.Fatalf("public: %d %s %q", st, hdr, body)
	}
	defer func() { mediaNow = time.Now }()
	mediaNow = func() time.Time { return time.Now().Add(2 * time.Hour) }
	if st, _, _ := get(app, path); st != 404 {
		t.Fatalf("expired link: %d", st)
	}
	mediaNow = time.Now
	if st, _, _ := get(app, path+"x"); st != 404 {
		t.Fatalf("altered link: %d", st)
	}

	// The inbox: inbound HTML is a download, never a page; members of
	// another number can't open it.
	evil := models.ChatAttachment{MessageID: out.Message.ID, TenantID: 1, FileName: `x".html`, ContentType: "text/html",
		DataBase64: base64.StdEncoding.EncodeToString([]byte("<script>alert(1)</script>"))}
	db.Create(&evil)
	if st, hdr, _ := get(app, fmt.Sprintf("/attachments/%d", evil.ID)); st != 200 || hdr != `application/octet-stream|attachment; filename="x.html"` {
		t.Fatalf("html attachment: %d %s", st, hdr)
	}
	ext := uint(77)
	member := fiber.New()
	member.Use(func(c *fiber.Ctx) error {
		c.Locals("claims", &middleware.Claims{UserID: 9, ExtensionID: &ext})
		c.Locals("role", models.RoleUser)
		c.Locals("tenant_id", uint(1))
		return c.Next()
	})
	member.Get("/attachments/:id", h.InboxAttachment)
	if st, _, _ := get(member, fmt.Sprintf("/attachments/%d", att.ID)); st != 404 {
		t.Fatalf("not a member: %d", st)
	}

	// Without PUBLIC_URL, pictures are refused at once with the reason.
	cfg.PublicURL = ""
	if st, raw := post(map[string]string{"a.jpg": "image/jpeg"}, ""); st != 400 || !strings.Contains(string(raw), "no_public_url") {
		t.Fatalf("no public url: %d %s", st, raw)
	}
}

type recordInbox struct{ kinds []string }

func (r *recordInbox) NotifyInbox(tenantID uint, members []uint, kind string, data map[string]interface{}) {
	r.kinds = append(r.kinds, kind)
}
