package email

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"mime"
	"mime/multipart"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	log "github.com/sirupsen/logrus"
)

// Config holds SMTP configuration
type Config struct {
	SMTPHost    string
	SMTPPort    string
	SMTPUser    string
	SMTPPass    string
	FromAddress string
	FromName    string
	Encryption  string // "tls", "ssl", "none" or "" (see deliver)
	Enabled     bool
}

// LoadFromEnv loads email config from environment variables
func LoadFromEnv() *Config {
	cfg := &Config{
		SMTPHost:    os.Getenv("SMTP_HOST"),
		SMTPPort:    os.Getenv("SMTP_PORT"),
		SMTPUser:    os.Getenv("SMTP_USER"),
		SMTPPass:    firstEnv("SMTP_PASS", "SMTP_PASSWORD"),
		FromAddress: firstEnv("SMTP_FROM_ADDRESS", "SMTP_FROM"),
		FromName:    os.Getenv("SMTP_FROM_NAME"),
	}
	// The placeholder older .env files were made with, not a server.
	if cfg.SMTPHost == "smtp.example.com" {
		cfg.SMTPHost = ""
	}
	if cfg.SMTPPort == "" {
		cfg.SMTPPort = "587"
	}
	if cfg.SMTPPort == "465" { // TLS from the first byte
		cfg.Encryption = "ssl"
	}
	if cfg.FromName == "" {
		cfg.FromName = "CallSign PBX"
	}
	cfg.Enabled = cfg.SMTPHost != "" && cfg.FromAddress != ""
	return cfg
}

// firstEnv is the first of these variables that is set. configure.sh and
// .env.example long wrote SMTP_PASSWORD and SMTP_FROM.
func firstEnv(names ...string) string {
	for _, n := range names {
		if v := os.Getenv(n); v != "" {
			return v
		}
	}
	return ""
}

// FromSettings is the config for a server set up in the admin pages.
func FromSettings(host, port, user, pass, from, fromName, encryption string) *Config {
	cfg := &Config{SMTPHost: host, SMTPPort: port, SMTPUser: user, SMTPPass: pass,
		FromAddress: from, FromName: fromName, Encryption: encryption}
	if cfg.FromName == "" {
		cfg.FromName = "CallSign PBX"
	}
	if cfg.SMTPPort == "" {
		cfg.SMTPPort = "587"
		if encryption == "ssl" {
			cfg.SMTPPort = "465"
		}
	}
	cfg.Enabled = host != "" && from != ""
	return cfg
}

// Service provides email sending capabilities. Its server can change while
// it runs (Use).
type Service struct {
	config atomic.Pointer[Config]
}

// New creates a new email service
func New(cfg *Config) *Service {
	s := &Service{}
	s.config.Store(cfg)
	return s
}

// Use switches to another server.
func (s *Service) Use(cfg *Config) { s.config.Store(cfg) }

// IsEnabled returns whether the email service is configured
func (s *Service) IsEnabled() bool {
	if s == nil {
		return false
	}
	cfg := s.config.Load()
	return cfg != nil && cfg.Enabled
}

// Send sends a notification. With an attachment path the file goes with
// it (a voicemail recording); without one it is plain text. The subject
// and body come from the tenant's email templates (models.RenderEmail).
func (s *Service) Send(to, subject, body, attachmentPath string) error {
	if !s.IsEnabled() {
		return nil
	}
	if attachmentPath == "" {
		return s.send(to, subject, body)
	}
	return s.sendWithAttachment(to, subject, body, attachmentPath)
}

// SendPasswordResetEmail sends a user the link to choose a new password.
func (s *Service) SendPasswordResetEmail(to, username, link string) error {
	if !s.IsEnabled() {
		return nil
	}
	return s.send(to, "Reset your CallSign password", fmt.Sprintf(
		"Someone asked to reset the password of your CallSign account, %s.\n\n"+
			"To choose a new password, open this link within an hour:\n\n%s\n\n"+
			"The link works once. If you didn't ask for this, ignore this email: your password stays as it is.\n",
		headerSafe(username), link))
}

// send sends a plain text email
func (s *Service) send(to, subject, body string) error {
	cfg := s.config.Load()
	from := fmt.Sprintf("%s <%s>", cfg.FromName, cfg.FromAddress)

	msg := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n%s",
		from, headerSafe(to), headerSafe(subject), body)

	err := deliver(cfg, cfg.FromAddress, []string{to}, []byte(msg))
	if err != nil {
		log.WithError(err).Errorf("Failed to send email to %s", to)
		return err
	}

	log.WithFields(log.Fields{"to": to, "subject": subject}).Info("Email sent")
	return nil
}

// File is an email attachment.
type File struct {
	Name string
	Data []byte
}

// SendFiles sends a notification with attachments. Unlike Send, it fails
// when no server is set up, so the caller can record that.
func (s *Service) SendFiles(to, subject, body string, files []File) error {
	if !s.IsEnabled() {
		return fmt.Errorf("no email server is set up")
	}
	if len(files) == 0 {
		return s.send(to, subject, body)
	}
	return s.sendMultipart(to, subject, body, files)
}

// sendWithAttachment sends an email with a file attachment. A file that
// can't be read is left off.
func (s *Service) sendWithAttachment(to, subject, body, attachmentPath string) error {
	var files []File
	if data, err := os.ReadFile(attachmentPath); err != nil {
		log.WithError(err).Warnf("Could not read email attachment: %s", attachmentPath)
	} else {
		files = append(files, File{Name: filepath.Base(attachmentPath), Data: data})
	}
	return s.sendMultipart(to, subject, body, files)
}

// sendMultipart sends a text body with attachments.
func (s *Service) sendMultipart(to, subject, body string, files []File) error {
	cfg := s.config.Load()
	from := fmt.Sprintf("%s <%s>", cfg.FromName, cfg.FromAddress)

	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)

	headers := make(textproto.MIMEHeader)
	headers.Set("From", from)
	headers.Set("To", headerSafe(to))
	headers.Set("Subject", headerSafe(subject))
	headers.Set("MIME-Version", "1.0")
	headers.Set("Content-Type", fmt.Sprintf("multipart/mixed; boundary=%s", writer.Boundary()))

	for k, v := range headers {
		buf.WriteString(fmt.Sprintf("%s: %s\r\n", k, strings.Join(v, ", ")))
	}
	buf.WriteString("\r\n")

	textPart, err := writer.CreatePart(textproto.MIMEHeader{
		"Content-Type": {"text/plain; charset=utf-8"},
	})
	if err != nil {
		return fmt.Errorf("create text part: %w", err)
	}
	textPart.Write([]byte(body))

	for _, f := range files {
		ctype := mime.TypeByExtension(filepath.Ext(f.Name))
		if ctype == "" {
			ctype = "application/octet-stream"
		}
		attachPart, err := writer.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {ctype},
			"Content-Transfer-Encoding": {"base64"},
			"Content-Disposition":       {fmt.Sprintf("attachment; filename=%q", f.Name)},
		})
		if err != nil {
			continue
		}
		encoded := base64.StdEncoding.EncodeToString(f.Data)
		for i := 0; i < len(encoded); i += 76 {
			attachPart.Write([]byte(encoded[i:min(i+76, len(encoded))] + "\r\n"))
		}
	}

	writer.Close()

	err = deliver(cfg, cfg.FromAddress, []string{to}, buf.Bytes())
	if err != nil {
		log.WithError(err).Errorf("Failed to send email to %s", to)
		return err
	}

	log.WithFields(log.Fields{"to": to, "subject": subject, "files": len(files)}).Info("Email sent with attachments")
	return nil
}

// headerSafe makes text safe for a mail header. Subjects carry the caller's
// name from caller ID, which an outside caller controls: control characters
// (CR/LF would start new headers) are dropped and non-ASCII is MIME-encoded.
func headerSafe(v string) string {
	v = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, v)
	return mime.QEncoding.Encode("utf-8", v)
}
