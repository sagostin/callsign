package messaging

import (
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/mail"
	"path"
	"strings"
	"time"

	"callsign/models"
	"callsign/services/email"
	"callsign/services/events"
	"callsign/utils/egress"

	log "github.com/sirupsen/logrus"
)

// Inbound delivery modes (Destination.SMSDelivery).
const (
	DeliveryInbox   = "inbox"
	DeliveryWebhook = "webhook"
)

// DeliveryMode is a number's delivery mode, with "both" and empty read
// as inbox.
func DeliveryMode(v string) string {
	if v == DeliveryWebhook {
		return DeliveryWebhook
	}
	return DeliveryInbox
}

// integrationsOnly reports whether an inbound text goes only to the
// tenant's integrations. A number set that way whose integrations would
// take nothing (none subscribed, or all turned off) keeps the text in
// the inbox instead, so it's never lost.
func (m *Manager) integrationsOnly(dest *models.Destination, tenantID uint, toNumber string) bool {
	if DeliveryMode(dest.SMSDelivery) != DeliveryWebhook {
		return false
	}
	if events.Wants(m.DB, tenantID, events.MessageReceived, []string{E164(m.DB, tenantID, toNumber)}) {
		return true
	}
	log.WithFields(log.Fields{"tenant_id": tenantID, "number": toNumber}).
		Warn("Messaging: number is set to integrations only, but no subscription takes message.received; kept in the inbox")
	return false
}

// Email limits for inbound media.
const (
	maxEmailEach  = 5 << 20  // a file bigger than this is linked, not attached
	maxEmailTotal = 10 << 20 // attachments in one email
	maxEmailTo    = 5        // addresses per number
)

// ParseEmailList checks a number's email addresses (comma, semicolon or
// space separated) and returns them joined with ", ".
func ParseEmailList(v string) (string, error) {
	fields := strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\n' })
	var out []string
	for _, f := range fields {
		a, err := mail.ParseAddress(f)
		if err != nil || a.Name != "" || !strings.Contains(a.Address, "@") {
			return "", fmt.Errorf("%s isn't an email address", f)
		}
		out = append(out, a.Address)
	}
	if len(out) > maxEmailTo {
		return "", fmt.Errorf("at most %d email addresses", maxEmailTo)
	}
	return strings.Join(out, ", "), nil
}

// emailInbound emails an inbound text on, in the background so the
// carrier's webhook is answered at once. It's tried once; the outcome
// goes in the message's history when CallSign stored the message.
func (m *Manager) emailInbound(ref *models.MessageEvent, to, fromNumber, fromName, toNumber, text string, mediaURLs []string) {
	if m.Email == nil {
		return
	}
	ev := *ref
	go func() {
		status, detail := m.sendInboundEmail(ev.TenantID, to, fromNumber, fromName, toNumber, text, mediaURLs)
		if ev.MessageID != nil || ev.ChatMessageID != nil {
			ev.Kind, ev.Status, ev.Detail = models.MsgEventEmail, status, detail
			recordEvent(m.DB, ev)
		}
		if status != "sent" {
			log.WithFields(log.Fields{"tenant_id": ev.TenantID, "number": toNumber}).Warn("Messaging: emailing an inbound text failed: " + detail)
		}
	}()
}

func (m *Manager) sendInboundEmail(tenantID uint, to, fromNumber, fromName, toNumber, text string, mediaURLs []string) (status, detail string) {
	var t models.Tenant
	if err := m.DB.Select("id", "settings").First(&t, tenantID).Error; err != nil {
		return "failed", "The tenant wasn't found"
	}
	mailer := m.Email.ForTenant(t.Settings)
	if mailer == nil || !mailer.IsEnabled() {
		return "failed", "No email server is set up"
	}
	files, links := fetchMedia(mediaURLs)
	if fromName == "" {
		fromName = fromNumber
	}
	subject, body := models.RenderEmail(m.DB, tenantID, models.EmailSMS, map[string]string{
		"from_number": fromNumber, "from_name": fromName, "to_number": toNumber, "text": text,
		"media_note": mediaNote(len(files), links),
	})
	var sent, failed []string
	for _, addr := range strings.Split(to, ",") {
		if addr = strings.TrimSpace(addr); addr == "" {
			continue
		}
		if err := mailer.SendFiles(addr, subject, body, files); err != nil {
			failed = append(failed, addr+": "+err.Error())
		} else {
			sent = append(sent, addr)
		}
	}
	switch {
	case len(failed) == 0:
		return "sent", "Emailed to " + strings.Join(sent, ", ")
	case len(sent) == 0:
		return "failed", strings.Join(failed, "; ")
	default:
		return "partial", "Emailed to " + strings.Join(sent, ", ") + "; failed for " + strings.Join(failed, "; ")
	}
}

// mediaNote says what came with a text: attached files, and links to
// any too big (or unreachable) to attach.
func mediaNote(attached int, links []string) string {
	var parts []string
	switch attached {
	case 0:
	case 1:
		parts = append(parts, "1 file is attached.")
	default:
		parts = append(parts, fmt.Sprintf("%d files are attached.", attached))
	}
	if len(links) > 0 {
		parts = append(parts, "Too large to attach (the links may expire):\n"+strings.Join(links, "\n"))
	}
	return strings.Join(parts, "\n")
}

// fetchMedia downloads a text's media for attaching, within the size
// limits and the egress rules. Anything it can't attach is returned as
// a link.
func fetchMedia(urls []string) (files []email.File, links []string) {
	total := 0
	client := egress.Client(20 * time.Second)
	for i, u := range urls {
		data, ctype, err := fetchOne(client, u)
		if err != nil || len(data) > maxEmailEach || total+len(data) > maxEmailTotal {
			links = append(links, u)
			continue
		}
		total += len(data)
		files = append(files, email.File{Name: mediaName(i, u, ctype), Data: data})
	}
	return files, links
}

func fetchOne(client *http.Client, u string) ([]byte, string, error) {
	if err := egress.CheckURL(u); err != nil {
		return nil, "", err
	}
	resp, err := client.Get(u)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("%s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxEmailEach+1))
	return data, resp.Header.Get("Content-Type"), err
}

// commonExt is the usual extension for media types carriers send
// (mime lists some oddly, such as .jfif first for JPEG).
var commonExt = map[string]string{
	"image/jpeg": ".jpg", "image/png": ".png", "image/gif": ".gif", "image/webp": ".webp", "image/heic": ".heic",
	"video/mp4": ".mp4", "video/3gpp": ".3gp", "audio/mpeg": ".mp3", "audio/amr": ".amr", "audio/mp4": ".m4a",
	"text/vcard": ".vcf", "text/x-vcard": ".vcf", "application/pdf": ".pdf",
}

// mediaName names an attachment from its URL, or its type.
func mediaName(i int, u, ctype string) string {
	base := path.Base(strings.SplitN(strings.SplitN(u, "?", 2)[0], "#", 2)[0])
	if base != "" && base != "." && base != "/" && strings.Contains(base, ".") {
		return base
	}
	ct := strings.TrimSpace(strings.SplitN(ctype, ";", 2)[0])
	ext := commonExt[ct]
	if ext == "" {
		if exts, _ := mime.ExtensionsByType(ct); len(exts) > 0 {
			ext = exts[0]
		}
	}
	return fmt.Sprintf("media-%d%s", i+1, ext)
}
