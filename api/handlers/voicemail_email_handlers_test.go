package handlers

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"callsign/models"
	"callsign/services/email"
	"callsign/services/vmemail"
)

// mailServer is a plain SMTP server; it answers RCPT with *rcpt and keeps
// the last mail.
type mailServer struct {
	mu         sync.Mutex
	rcpt, last string
	port       string
}

func (s *mailServer) set(rcpt string) { s.mu.Lock(); s.rcpt = rcpt; s.mu.Unlock() }
func (s *mailServer) mail() string    { s.mu.Lock(); defer s.mu.Unlock(); return s.last }

func startMail(t *testing.T) *mailServer {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := &mailServer{rcpt: "250 ok"}
	_, s.port, _ = net.SplitHostPort(l.Addr().String())
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				r := bufio.NewReader(c)
				w := func(v string) { c.Write([]byte(v + "\r\n")) }
				w("220 fake")
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					switch cmd := strings.ToUpper(line); {
					case strings.HasPrefix(cmd, "RCPT"):
						s.mu.Lock()
						v := s.rcpt
						s.mu.Unlock()
						w(v)
					case strings.HasPrefix(cmd, "DATA"):
						w("354 go")
						var b strings.Builder
						for {
							l, err := r.ReadString('\n')
							if err != nil || l == ".\r\n" {
								break
							}
							b.WriteString(l)
						}
						s.mu.Lock()
						s.last = b.String()
						s.mu.Unlock()
						w("250 ok")
					case strings.HasPrefix(cmd, "QUIT"):
						w("221 bye")
						return
					default:
						w("250 ok")
					}
				}
			}()
		}
	}()
	return s
}

func TestVoicemailEmails(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.TenantProfile{}, &models.User{}, &models.Extension{}, &models.VoicemailBox{},
		&models.VoicemailMessage{}, &models.VoicemailEmail{}, &models.OnCallAlert{}, &models.EmailTemplate{}, &models.TranscriptSummary{},
		&models.SettingValue{}, &models.ModuleState{})
	srv := startMail(t)
	db.Create(&models.Tenant{ID: 71, Name: "A", Domain: "a71.test", Enabled: true})
	box := models.VoicemailBox{TenantID: 71, Extension: "9000", Email: "desk@a71.test"}
	db.Create(&box)
	wav := filepath.Join(t.TempDir(), "m.wav")
	os.WriteFile(wav, []byte("RIFFsound"), 0o600)
	m := models.VoicemailMessage{TenantID: 71, BoxID: box.ID, CallerIDNumber: "+15125559001", Duration: 9, FilePath: wav, FileSize: 9, RecordedAt: time.Now(), IsNew: true}
	db.Create(&m)

	h := &Handler{DB: db}
	app := tenantApp(71)
	app.Get("/emails", h.ListVoicemailEmails)
	app.Post("/emails/:id/retry", h.RetryVoicemailEmail)
	type list struct {
		Data []struct {
			Status, Error, To string
			Tries             int
			CanRetry          bool `json:"can_retry"`
		}
		SentToday   int    `json:"sent_today"`
		FailedWeek  int    `json:"failed_week"`
		StoredBytes int    `json:"stored_bytes"`
		MailServer  string `json:"mail_server"`
	}
	get := func() (l list) {
		t.Helper()
		st, raw := doJSON(t, app, "GET", "/emails", "")
		if st != 200 || json.Unmarshal(raw, &l) != nil || len(l.Data) > 1 {
			t.Fatalf("%d %s", st, raw)
		}
		return l
	}

	// Nowhere to send through: said so, not lost.
	if _, err := vmemail.Send(db, nil, &box, &m, false); err != vmemail.ErrNoServer {
		t.Fatal(err)
	}
	if l := get(); l.MailServer != "none" || l.FailedWeek != 1 || l.StoredBytes != 9 || !l.Data[0].CanRetry || l.Data[0].Error != vmemail.ErrNoServer.Error() {
		t.Fatalf("%+v", l)
	}

	db.Model(&models.Tenant{}).Where("id = 71").Update("settings",
		`{"smtp_override":true,"smtp_host":"127.0.0.1","smtp_port":"`+srv.port+`","smtp_from_email":"pbx@a71.test","smtp_encryption":"none"}`)
	srv.set("550 no such user")
	if st, raw := doJSON(t, app, "POST", "/emails/1/retry", ""); st != 422 || !strings.Contains(string(raw), "550 no such user") {
		t.Fatalf("refused address: %d %s", st, raw)
	}
	srv.set("250 ok")
	if st, raw := doJSON(t, app, "POST", "/emails/1/retry", ""); st != 200 {
		t.Fatalf("%d %s", st, raw)
	}
	l := get()
	if l.MailServer != "own" || l.SentToday != 1 || l.FailedWeek != 0 || l.Data[0].Tries != 3 || l.Data[0].Error != "" || l.Data[0].CanRetry {
		t.Errorf("%+v", l)
	}
	if !strings.Contains(srv.mail(), "attachment") || !strings.Contains(srv.mail(), "UklGRnNvdW5k") {
		t.Error("the recording didn't go along")
	}
	if st, _ := doJSON(t, app, "POST", "/emails/1/retry", ""); st != 409 {
		t.Error("sent twice", st)
	}

	// The system's server failing isn't described to a tenant.
	shared := email.New(&email.Config{SMTPHost: "127.0.0.1", SMTPPort: "1", FromAddress: "pbx@sys.test", Enabled: true})
	if _, err := vmemail.Send(db, shared, &box, &m, false); err == nil || strings.Contains(err.Error(), "127.0.0.1") {
		t.Error(err)
	}
	db.Delete(&m)
	if get().Data[0].CanRetry {
		t.Error("a deleted message can't be sent")
	}
	if st, _ := doJSON(t, app, "POST", "/emails/1/retry", ""); st != 409 {
		t.Error("deleted message", st)
	}
	db.Model(&models.VoicemailEmail{}).Where("id = 1").Update("tenant_id", 72)
	if st, _ := doJSON(t, app, "POST", "/emails/1/retry", ""); st != 404 {
		t.Error("another tenant's email", st)
	}
}

// Delete after emailing needs the recording to have gone along.
func TestVoicemailEmailDelete(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.TenantProfile{}, &models.User{}, &models.Extension{}, &models.VoicemailBox{},
		&models.VoicemailMessage{}, &models.VoicemailEmail{}, &models.OnCallAlert{}, &models.EmailTemplate{}, &models.TranscriptSummary{},
		&models.SettingValue{}, &models.ModuleState{})
	srv := startMail(t)
	mail := email.New(&email.Config{SMTPHost: "127.0.0.1", SMTPPort: srv.port, FromAddress: "pbx@sys.test", Enabled: true, Encryption: "none"})
	db.Create(&models.Tenant{ID: 71, Name: "A", Domain: "a71.test", Enabled: true})
	box := models.VoicemailBox{TenantID: 71, Extension: "9000", Email: "desk@a71.test"}
	db.Create(&box)
	db.Create(&models.SettingValue{Scope: models.SettingScopeTenant, ScopeID: 71, Module: models.ModuleVoicemail, Key: models.SetVMDeleteAfterMail, Value: "true"})
	wav := filepath.Join(t.TempDir(), "m.wav")
	m := models.VoicemailMessage{TenantID: 71, BoxID: box.ID, FilePath: wav, RecordedAt: time.Now(), IsNew: true}
	db.Create(&m)
	if deleted, err := vmemail.Send(db, mail, &box, &m, false); err != nil || deleted {
		t.Fatalf("no recording: deleted %v, %v", deleted, err)
	}
	os.WriteFile(wav, []byte("RIFF"), 0o600)
	if deleted, err := vmemail.Send(db, mail, &box, &m, false); err != nil || !deleted {
		t.Fatalf("deleted %v, %v", deleted, err)
	}
	if _, err := os.Stat(wav); err == nil {
		t.Error("the file stayed")
	}
}
