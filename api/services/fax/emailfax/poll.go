package emailfax

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"time"

	"callsign/models"
	"callsign/services/email"
	"callsign/services/fax/render"

	"github.com/emersion/go-imap"
	"github.com/emersion/go-imap/client"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

const (
	// Every is how often mailboxes are checked.
	Every = time.Minute
	// perCheck is how many new emails one check takes from a mailbox.
	perCheck = 10
	// maxEmailBytes skips larger emails (with a reply).
	maxEmailBytes = 30 << 20
	dialTimeout   = 20 * time.Second
	ioTimeout     = 60 * time.Second
)

// Poller checks the enabled mailboxes and faxes their new mail.
type Poller struct {
	DB     *gorm.DB
	Mailer *email.Service // for replies to senders; nil sends none
	Render *render.Renderer
}

// Run checks the mailboxes every minute until stop is closed.
func (p *Poller) Run(stop <-chan struct{}) {
	t := time.NewTicker(Every)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			p.CheckAll(stop)
		}
	}
}

// CheckAll checks each enabled mailbox once.
func (p *Poller) CheckAll(stop <-chan struct{}) {
	var boxes []models.FaxMailbox
	models.Here(p.DB, "tenant_id").Where("enabled = ?", true).Find(&boxes)
	for i := range boxes {
		select {
		case <-stop:
			return
		default:
		}
		p.Check(&boxes[i])
	}
}

// Check faxes one mailbox's new mail and records how it went.
func (p *Poller) Check(mb *models.FaxMailbox) {
	now := time.Now()
	updates := map[string]interface{}{"last_checked_at": now, "last_error": ""}
	defer func() { p.DB.Model(&models.FaxMailbox{}).Where("id = ?", mb.ID).Updates(updates) }()

	var box models.FaxBox
	if err := p.DB.Where("id = ? AND tenant_id = ? AND enabled = ?", mb.FaxBoxID, mb.TenantID, true).First(&box).Error; err != nil {
		updates["last_error"] = "The fax box is turned off"
		return
	}
	if !models.ModuleEnabled(p.DB, mb.TenantID, models.ModuleFax) {
		updates["last_error"] = "Fax is turned off for this tenant"
		return
	}
	c, err := Connect(mb)
	if err != nil {
		updates["last_error"] = err.Error()
		return
	}
	defer c.Logout()

	note, faxed, err := p.fetch(c, mb, &box)
	if err != nil {
		updates["last_error"] = err.Error()
	}
	if note != "" {
		updates["last_note"] = note
	}
	if faxed {
		updates["last_fax_at"] = now
	}
}

// Connect logs in to the mailbox and opens its folder.
func Connect(mb *models.FaxMailbox) (*client.Client, error) {
	pass, err := OpenPassword(mb.Password)
	if err != nil {
		return nil, err
	}
	port := mb.Port
	if port == 0 {
		port = 993
	}
	addr := net.JoinHostPort(mb.Host, strconv.Itoa(port))
	cfg := &tls.Config{ServerName: mb.Host, MinVersion: tls.VersionTLS12}
	d := &net.Dialer{Timeout: dialTimeout}
	var c *client.Client
	switch mb.Security {
	case models.MailboxPlain:
		c, err = client.DialWithDialer(d, addr)
	case models.MailboxStartTLS:
		if c, err = client.DialWithDialer(d, addr); err == nil {
			if err = c.StartTLS(cfg); err != nil {
				c.Logout()
			}
		}
	default:
		c, err = client.DialWithDialerTLS(d, addr, cfg)
	}
	if err != nil {
		return nil, fmt.Errorf("Can't connect to %s: %v", addr, plain(err))
	}
	c.Timeout = ioTimeout
	if err := c.Login(mb.Username, pass); err != nil {
		c.Logout()
		return nil, fmt.Errorf("The mail server refused the login: %v", plain(err))
	}
	folder := mb.Folder
	if folder == "" {
		folder = "INBOX"
	}
	if _, err := c.Select(folder, false); err != nil {
		c.Logout()
		return nil, fmt.Errorf("Can't open the folder %q: %v", folder, plain(err))
	}
	return c, nil
}

// Unread counts the folder's unread emails (for the connection test).
func Unread(c *client.Client) (int, error) {
	crit := imap.NewSearchCriteria()
	crit.WithoutFlags = []string{imap.SeenFlag}
	uids, err := c.UidSearch(crit)
	return len(uids), err
}

// fetch handles up to perCheck unread emails. Each handled email is
// marked read; one that failed on our side stays unread for next time.
func (p *Poller) fetch(c *client.Client, mb *models.FaxMailbox, box *models.FaxBox) (note string, faxed bool, err error) {
	crit := imap.NewSearchCriteria()
	crit.WithoutFlags = []string{imap.SeenFlag}
	uids, err := c.UidSearch(crit)
	if err != nil {
		return "", false, fmt.Errorf("Can't search the mailbox: %v", plain(err))
	}
	if len(uids) > perCheck {
		uids = uids[:perCheck]
	}
	for _, uid := range uids {
		raw, size, err := fetchOne(c, uid)
		if err != nil {
			return note, faxed, fmt.Errorf("Can't read an email: %v", plain(err))
		}
		var out Outcome
		if size > maxEmailBytes {
			out = Outcome{Reply: fmt.Sprintf("The email is too large to fax (the limit is %d MB).", maxEmailBytes>>20)}
			if msg, err := ParseMessage(raw); err == nil && SenderAllowed(msg.From, mb.AllowedSenders) {
				p.reply(mb.TenantID, msg, out.Reply)
			}
			out.Note = "Didn't fax an email: too large"
		} else if msg, err := ParseMessage(raw); err != nil {
			out = Outcome{Note: "Ignored an email that can't be read: " + err.Error()}
		} else {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			out = Process(ctx, p.DB, p.Render, mb, box, msg)
			cancel()
			if out.Reply != "" {
				p.reply(mb.TenantID, msg, out.Reply)
			}
		}
		log.WithFields(log.Fields{"fax_box": box.ID, "uid": uid, "jobs": len(out.Jobs)}).Info("Email to fax: " + out.Note)
		note = out.Note
		if len(out.Jobs) > 0 {
			faxed = true
		}
		if out.Retry {
			return note, faxed, errors.New(out.Note)
		}
		seen := new(imap.SeqSet)
		seen.AddNum(uid)
		if err := c.UidStore(seen, imap.FormatFlagsOp(imap.AddFlags, true), []interface{}{imap.SeenFlag}, nil); err != nil {
			return note, faxed, fmt.Errorf("Can't mark an email as read: %v", plain(err))
		}
	}
	return note, faxed, nil
}

// fetchOne reads one email without marking it read.
func fetchOne(c *client.Client, uid uint32) ([]byte, uint32, error) {
	set := new(imap.SeqSet)
	set.AddNum(uid)
	section := &imap.BodySectionName{Peek: true}
	ch := make(chan *imap.Message, 1)
	done := make(chan error, 1)
	go func() { done <- c.UidFetch(set, []imap.FetchItem{imap.FetchRFC822Size, imap.FetchUid}, ch) }()
	var size uint32
	for m := range ch {
		size = m.Size
	}
	if err := <-done; err != nil {
		return nil, 0, err
	}
	if size > maxEmailBytes {
		// Headers only, to know who to tell.
		section = &imap.BodySectionName{Peek: true, BodyPartName: imap.BodyPartName{Specifier: imap.HeaderSpecifier}}
	}
	ch = make(chan *imap.Message, 1)
	go func() { done <- c.UidFetch(set, []imap.FetchItem{section.FetchItem()}, ch) }()
	var raw []byte
	for m := range ch {
		if r := m.GetBody(section); r != nil {
			raw, _ = io.ReadAll(io.LimitReader(r, maxEmailBytes+1))
		}
	}
	if err := <-done; err != nil {
		return nil, 0, err
	}
	return raw, size, nil
}

// reply tells an allowed sender why their email wasn't faxed.
func (p *Poller) reply(tenantID uint, msg *Message, why string) {
	if p.Mailer == nil || msg.From == "" {
		return
	}
	var t models.Tenant
	p.DB.Select("settings").First(&t, tenantID)
	m := p.Mailer.ForTenant(t.Settings)
	if m == nil {
		return
	}
	subject := "Fax not sent"
	if msg.Subject != "" {
		subject += ": " + msg.Subject
	}
	body := "Your email wasn't faxed.\n\n" + why + "\n\n" +
		"To fax a document, email it as an attachment with the fax number at the start of the subject, for example \"555-123-4567 Contract\".\n"
	if err := m.Send(msg.From, subject, body, ""); err != nil {
		log.WithError(err).Warn("Email to fax: couldn't reply to the sender")
	}
}

// plain is an error's text without a trailing period.
func plain(err error) string {
	s := err.Error()
	for len(s) > 0 && (s[len(s)-1] == '.' || s[len(s)-1] == '\n') {
		s = s[:len(s)-1]
	}
	return s
}
