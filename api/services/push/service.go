package push

import (
	"context"
	"crypto/ecdsa"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"callsign/models"
	"callsign/utils/egress"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// What a Note tells the app's service worker (ui/public/sw.js).
const (
	Call     = "call"      // it's ringing; sent again while it does
	Missed   = "missed"    // it stopped, and nobody answered
	Answered = "elsewhere" // it stopped: another phone has it
	SignIn   = "signin"    // the sign-in ran out, so calls won't show
)

// Note is the message a device gets.
type Note struct {
	Type   string `json:"type"`
	ID     string `json:"id,omitempty"` // of the ring; also what declines it
	Name   string `json:"name,omitempty"`
	Number string `json:"number,omitempty"`
}

// Service sends notes to devices.
type Service struct {
	db      *gorm.DB
	contact string
	client  *http.Client
	// Active is whether this server is the one that tidies up. Nil: it is.
	Active func() bool

	mu     sync.Mutex
	key    *ecdsa.PrivateKey
	public string
}

// New makes the service. publicURL is the site's address: push services
// want to know who is sending.
func New(db *gorm.DB, publicURL string) *Service {
	s := &Service{db: db, contact: "mailto:postmaster@example.com", client: egress.Client(10 * time.Second)}
	if strings.HasPrefix(publicURL, "https://") {
		s.contact = publicURL
	}
	return s
}

// keys are the server's own, made the first time they're needed.
func (s *Service) keys() (*ecdsa.PrivateKey, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.key != nil {
		return s.key, s.public, nil
	}
	var row models.PushKey
	err := s.db.Order("id").First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		text, kerr := newKey()
		if kerr != nil {
			return nil, "", kerr
		}
		row.Private = models.SealSecret(text)
		if err = s.db.Create(&row).Error; err == nil {
			err = s.db.Order("id").First(&row).Error // another server's, if it was first
		}
	}
	if err != nil {
		return nil, "", err
	}
	key, public, err := readKey(models.OpenSecret(row.Private))
	if err != nil {
		return nil, "", err
	}
	s.key, s.public = key, public
	return key, public, nil
}

// PublicKey is what a browser needs to subscribe.
func (s *Service) PublicKey() (string, error) {
	_, public, err := s.keys()
	return public, err
}

// Send shows a note on a device within ttl, or not at all. A subscription
// that no longer works is removed.
func (s *Service) Send(sub *models.PushSubscription, n Note, ttl time.Duration) error {
	key, public, err := s.keys()
	if err != nil {
		return err
	}
	body, err := json.Marshal(n)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err = deliver(ctx, s.client, key, public, s.contact, message{
		endpoint: sub.Endpoint, p256dh: sub.P256dh, auth: models.OpenSecret(sub.Auth), topic: n.ID, body: body, ttl: ttl})
	if errors.Is(err, ErrGone) {
		s.db.Where("endpoint = ?", sub.Endpoint).Delete(&models.PushSubscription{ID: sub.ID})
	}
	return err
}

// Run tidies up subscriptions until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	for {
		if s.Active == nil || s.Active() {
			s.tidy(time.Now())
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// tidy removes subscriptions whose sign-in has ended. If it ran out by
// itself, the device is told, or its calls would stop without a word.
func (s *Service) tidy(now time.Time) {
	var subs []models.PushSubscription
	s.db.Find(&subs)
	for i := range subs {
		sub := &subs[i]
		var ses models.AuthSession
		err := s.db.Where("key = ?", sub.SessionKey).First(&ses).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) || err == nil && ses.Live(now) {
			continue
		}
		s.db.Delete(sub)
		if err == nil && ses.RevokedAt == nil {
			if err := s.Send(sub, Note{Type: SignIn}, 24*time.Hour); err != nil {
				log.Debugf("Push: %v", err)
			}
		}
	}
}
