// Package wake rings an app that's closed. It has a leg of its own in the
// call to the extension (models.WakeLegs), which rings while it shows the
// call on the device and waits for the app to open and sign in. Then it
// rings the app, and connects the two when it answers.
package wake

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"callsign/models"
	"callsign/services/esl"
	"callsign/services/esl/route"
	"callsign/services/push"

	"github.com/fiorix/go-eventsocket/eventsocket"
	log "github.com/sirupsen/logrus"
)

const (
	// look is how often it checks whether the app has signed in.
	look = 400 * time.Millisecond
	// settle is how long an app that seems signed in has to start ringing.
	// A phone that's asleep still seems so for a few minutes.
	settle = 1500 * time.Millisecond
	// again is how often the device is told while it rings: a notification
	// sounds once.
	again = 8 * time.Second
	// longest is a limit for a caller that never gives up.
	longest = 5 * time.Minute
)

// Service is the wake module.
type Service struct {
	*esl.BaseService
	push *push.Service

	mu      sync.Mutex
	ringing map[string]chan struct{} // by a ring's id: closed to decline it
}

// New creates the module.
func New(p *push.Service) *Service {
	return &Service{BaseService: esl.NewBaseService(route.Wake), push: p, ringing: map[string]chan struct{}{}}
}

// Decline ends a ring from its notification. id is only known to the device
// that got it.
func (s *Service) Decline(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch, ok := s.ringing[id]
	if ok {
		delete(s.ringing, id)
		close(ch)
	}
	return ok
}

func (s *Service) start() (id string, declined chan struct{}, done func()) {
	b := make([]byte, 24) // 32 characters, the most a push topic takes
	rand.Read(b)
	id, declined = base64.RawURLEncoding.EncodeToString(b), make(chan struct{})
	s.mu.Lock()
	s.ringing[id] = declined
	s.mu.Unlock()
	return id, declined, func() {
		s.mu.Lock()
		delete(s.ringing, id)
		s.mu.Unlock()
	}
}

// Handle rings one device.
func (s *Service) Handle(call *esl.Call, ev *eventsocket.Event) {
	defer call.Close()
	hangup := func(cause string) { call.Execute("hangup", cause, false) }
	m := s.Manager()
	id, _ := strconv.ParseUint(ev.Get("Variable_"+models.WakeVar), 10, 32)
	if m == nil || m.DB == nil {
		hangup("SUBSCRIBER_ABSENT")
		return
	}
	sub, reg, ext := models.LivePushSubscription(m.DB, uint(id))
	var tenant models.Tenant
	if sub == nil || m.DB.Select("id", "domain").First(&tenant, sub.TenantID).Error != nil {
		hangup("SUBSCRIBER_ABSENT")
		return
	}
	contacts := func() []string {
		out, err := m.API(fmt.Sprintf("sofia_contact %s@%s", reg.RegistrationUser, tenant.Domain))
		if out = strings.TrimSpace(out); err != nil || !strings.HasPrefix(out, "sofia/") {
			return nil
		}
		return strings.Split(out, ",")
	}

	call.Execute("ring_ready", "", false)
	before := contacts()
	if len(before) > 0 {
		if over, _ := pause(call, settle); over {
			return
		}
		if chans, err := m.API("show channels as json"); err == nil && inUse(chans, before) {
			hangup("USER_NOT_REGISTERED") // it's awake, and has its own leg
			return
		}
	}

	ring, declined, done := s.start()
	defer done()
	note := push.Note{Type: push.Call, ID: ring, Name: ev.Get("Caller-Caller-Id-Name"), Number: ev.Get("Caller-Caller-Id-Number")}
	if note.Name == note.Number {
		note.Name = ""
	}
	failed := make(chan error, 1)
	tell := func(n push.Note, first bool) {
		go func() {
			if err := s.push.Send(sub, n, 30*time.Second); err != nil && !first {
				log.Debugf("Wake %s: %v", reg.RegistrationUser, err)
			} else if first {
				failed <- err
			}
		}()
	}
	tell(note, true)

	began, told := time.Now(), time.Now()
	for time.Since(began) < longest {
		select {
		case <-declined:
			hangup("CALL_REJECTED")
			return
		case err := <-failed:
			if err != nil {
				if !errors.Is(err, push.ErrGone) {
					log.Warnf("%s can't be shown a call: %v", reg.RegistrationUser, err)
				}
				hangup("SUBSCRIBER_ABSENT")
				return
			}
		default:
		}
		if over, cause := pause(call, look); over {
			log.WithField("cause", cause).Debugf("Wake %s: over", reg.RegistrationUser)
			note.Type = push.Missed
			if elsewhere(cause) {
				note.Type = push.Answered
			}
			tell(note, false)
			return
		}
		if now := added(before, contacts()); now != "" {
			s.connect(call, m, ext, tenant.Domain, now, ring)
			return
		}
		if time.Since(told) >= again {
			told = time.Now()
			tell(note, false)
		}
	}
	hangup("NO_ANSWER")
}

// connect rings the app, now that it's there.
func (s *Service) connect(call *esl.Call, m *esl.Manager, ext *models.Extension, domain, contact, ring string) {
	call.Execute("set", "hangup_after_bridge=true", true)
	call.Execute("set", "continue_on_fail=true", true)
	call.Execute("set", fmt.Sprintf("call_timeout=%d", int(longest.Seconds())), true)
	vars := append(models.LegVars(m.DB, ext, domain), [2]string{"sip_h_" + models.WakeHeader, ring})
	ev, err := call.Execute("bridge", models.ContactDialString(ext.Extension, domain, contact, vars), true)
	if cause := esl.BridgeResult(ev, err); cause != "SUCCESS" && !call.HungUp() {
		call.Execute("hangup", cause, false)
	}
}

// pause waits, and reports whether the call ended meanwhile, and why.
func pause(call *esl.Call, d time.Duration) (over bool, cause string) {
	for until := time.Now().Add(d); ; {
		left := time.Until(until)
		if left <= 0 {
			return call.HungUp(), ""
		}
		ev, err := call.ReadEventTimeout(left)
		if err != nil {
			return true, ""
		}
		if ev != nil && strings.HasPrefix(ev.Get("Event-Name"), "CHANNEL_HANGUP") {
			return true, ev.Get("Hangup-Cause")
		}
	}
}

// elsewhere reports whether a ring stopped because another phone took it.
func elsewhere(cause string) bool {
	return cause == "LOSE_RACE" || cause == "PICKED_OFF" || cause == "ANSWERED_ELSEWHERE"
}

// added returns the addresses the app signed in with since, to ring. Where
// it was before may be listed for a while after it closed.
func added(before, now []string) string {
	var fresh []string
	for _, c := range now {
		if !slices.Contains(before, c) {
			fresh = append(fresh, c)
		}
	}
	return strings.Join(fresh, ",")
}

// inUse reports whether an app has a call ringing or up, in "show channels
// as json". Its channels are named after the address it signed in with, not
// its user: "sofia/internal/sip:6ei6qk9a@…" is "sofia/internal/6ei6qk9a@…".
func inUse(channels string, contacts []string) bool {
	var users []string
	for _, c := range contacts {
		_, user, _ := strings.Cut(c, "sip:")
		if user, _, ok := strings.Cut(user, "@"); ok && user != "" {
			users = append(users, "/"+user+"@")
		}
	}
	var list struct {
		Rows []struct {
			Name  string `json:"name"`
			State string `json:"callstate"`
		} `json:"rows"`
	}
	if json.Unmarshal([]byte(channels), &list) != nil {
		return false
	}
	for _, r := range list.Rows {
		up := r.State != "DOWN" && r.State != "DIALING" && r.State != "HANGUP"
		if up && slices.ContainsFunc(users, func(u string) bool { return strings.Contains(r.Name, u) }) {
			return true
		}
	}
	return false
}
