package emailfax

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"callsign/models"
	"callsign/services/encryption"
	"callsign/services/esl"
	"callsign/services/fax/outbox"
	"callsign/services/fax/render"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// sealedPrefix marks a password encrypted with the server's key.
const sealedPrefix = "enc:"

// SealPassword encrypts a mailbox password when the server has an
// encryption key (ENCRYPTION_KEY and ENCRYPTION_SALT), else keeps it as is.
func SealPassword(p string) string {
	if p == "" {
		return ""
	}
	if m, err := encryption.NewManagerFromEnv(); err == nil {
		if c, err := m.Encrypt(p); err == nil {
			return sealedPrefix + c
		}
	}
	return p
}

// OpenPassword reverses SealPassword.
func OpenPassword(s string) (string, error) {
	if !strings.HasPrefix(s, sealedPrefix) {
		return s, nil
	}
	m, err := encryption.NewManagerFromEnv()
	if err != nil {
		return "", errors.New("the mailbox password was saved with an encryption key the server no longer has; enter it again")
	}
	p, err := m.Decrypt(strings.TrimPrefix(s, sealedPrefix))
	if err != nil {
		return "", errors.New("the mailbox password can't be read with the server's encryption key; enter it again")
	}
	return p, nil
}

// Outcome is what became of one email.
type Outcome struct {
	Jobs  []models.FaxJob
	Reply string // a problem to tell the sender about ("" for none)
	Note  string // what happened, for the admin
	Retry bool   // a problem on our side: leave the email to try again
}

// Process faxes one email from mb's box, or says why not.
func Process(ctx context.Context, db *gorm.DB, rnd *render.Renderer, mb *models.FaxMailbox, box *models.FaxBox, msg *Message) Outcome {
	who := msg.From
	if who == "" {
		return Outcome{Note: "Ignored an email with no sender"}
	}
	if !SenderAllowed(who, mb.AllowedSenders) {
		return Outcome{Note: "Ignored an email from " + who + ": not an allowed sender"}
	}
	if Spoofed(msg.AuthResults) {
		return Outcome{Note: "Ignored an email from " + who + ": the mail server found the sender forged"}
	}
	to, subject, err := Recipients(msg)
	if err != nil {
		return Outcome{Reply: err.Error(), Note: "Didn't fax an email from " + who + ": " + err.Error()}
	}
	if len(msg.Attachments) == 0 {
		why := "Attach the document to fax: a PDF, Word document, PNG, JPEG or TIFF."
		return Outcome{Reply: why, Note: "Didn't fax an email from " + who + ": no attachment"}
	}
	if !rnd.Available() {
		return Outcome{Retry: true, Note: "Can't fax email yet: the server can't render documents"}
	}

	var cover *render.Cover
	if mb.CoverFromBody {
		c := render.Cover{
			From: firstNonEmpty(msg.FromName, who), FromNumber: box.DID,
			Subject: subject, Comments: msg.Text,
			Date: time.Now().In(models.TenantLocation(db, box.TenantID)),
		}
		if len(to) == 1 {
			c.ToNumber = to[0]
		}
		c.Clip()
		cover = &c
	}
	dir := filepath.Join(esl.FaxRoot, fmt.Sprint(box.TenantID), "prepared", uuid.NewString())
	if err := os.MkdirAll(dir, 0755); err != nil {
		return Outcome{Retry: true, Note: "Can't fax email: " + err.Error()}
	}
	defer os.RemoveAll(dir)
	res, err := rnd.Render(ctx, dir, msg.Attachments, render.Options{Size: PageSize(db, box.TenantID), Cover: cover})
	if err != nil {
		var ue *render.UserError
		if errors.As(err, &ue) {
			return Outcome{Reply: ue.Msg, Note: "Didn't fax an email from " + who + ": " + ue.Msg}
		}
		return Outcome{Retry: true, Note: "Can't fax an email from " + who + " yet: " + err.Error()}
	}
	jobs, err := outbox.Queue(db, box, outbox.Doc{TIFF: res.TIFF, PDF: res.PDF, Pages: res.Pages, Subject: firstNonEmpty(subject, msg.Subject)},
		to, outbox.Source{Type: "email", SenderEmail: who})
	if err != nil {
		return Outcome{Retry: true, Note: "Can't queue an email fax: " + err.Error()}
	}
	return Outcome{Jobs: jobs, Note: fmt.Sprintf("Faxing an email from %s to %s (%d pages)", who, strings.Join(to, ", "), res.Pages)}
}

// PageSize is the tenant's paper: Letter in North America, A4 elsewhere.
func PageSize(db *gorm.DB, tenantID uint) render.Size {
	switch models.TenantCountry(db, tenantID).Code {
	case "US", "CA", "MX":
		return render.Letter
	}
	return render.A4
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}
