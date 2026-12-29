// Package accountcode asks a caller for the account code a routing rule
// needs. The dialplan hands it calls it won't send out yet. With a right
// code it gives the call a pass (models.CodePass) and starts the dialplan
// again, which picks the rule afresh. Anything else ends the call.
package accountcode

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"callsign/models"
	"callsign/services/esl"
	"callsign/services/esl/route"

	"github.com/fiorix/go-eventsocket/eventsocket"
	log "github.com/sirupsen/logrus"
)

const (
	promptEnter   = "ivr/ivr-please_enter_pin_followed_by_pound.wav"
	promptInvalid = "ivr/ivr-pin_or_extension_is-invalid.wav"
	promptRefused = "ivr/ivr-call_cannot_be_completed_as_dialed.wav"

	// entryVar holds the digits only until they're read: every channel
	// variable is in the switch's call record.
	entryVar = "callsign_code_entry"

	triesPerCall = 3
)

// Service is the account code module.
type Service struct {
	*esl.BaseService
	wrong *guesses
}

// New creates the module.
func New() *Service {
	return &Service{BaseService: esl.NewBaseService(route.AccountCode), wrong: newGuesses()}
}

// Handle asks for the code.
func (s *Service) Handle(conn *esl.Call, ev *eventsocket.Event) {
	defer conn.Close()
	refuse := func() { conn.Execute("hangup", "OUTGOING_CALL_BARRED", false) }
	manager := s.Manager()
	id, _ := strconv.ParseUint(ev.Get("Variable_tenant_id"), 10, 32)
	if manager == nil || id == 0 {
		log.Error("Account code: no tenant on the call")
		refuse()
		return
	}
	db, tenantID, uuid := manager.DB, uint(id), ev.Get("Unique-Id")
	number, context := ev.Get("Caller-Destination-Number"), ev.Get("Caller-Context")
	need := route.SplitCodeTags(ev.Get("Variable_" + route.CodeTagsVar))
	step := func(kind, label, detail string) { models.LogCallStep(db, tenantID, uuid, kind, label, detail) }

	// Guesses are counted against the extension that signed in, or the
	// caller's number for a call without one.
	who := models.AuthenticatedExtension(db, tenantID, ev.Get("Variable_sip_auth_username"))
	if who == "" {
		who = ev.Get("Caller-Caller-Id-Number")
	}
	key := fmt.Sprintf("%d|%s", tenantID, who)
	logger := log.WithFields(log.Fields{"uuid": uuid, "tenant_id": tenantID, "caller": who})

	conn.Execute("answer", "", true)
	conn.Execute("sleep", "500", true)
	stop := func(why string) {
		logger.Warn("Account code: " + why)
		step(models.StepBlocked, why, "")
		conn.Execute("playback", promptRefused, true)
		refuse()
	}
	prompt := promptEnter
	for try := 0; try < triesPerCall; try++ {
		if s.wrong.locked(key) {
			stop("Too many wrong account codes from " + who)
			return
		}
		digits, err := ask(conn, prompt)
		if err != nil {
			return // hung up
		}
		if digits == "" {
			prompt = promptEnter
			continue
		}
		code, err := models.FindAccountCode(db, tenantID, digits, need)
		if err != nil {
			logger.WithError(err).Error("Account code: couldn't check")
			stop("The account code couldn't be checked")
			return
		}
		if code == nil {
			s.wrong.add(key)
			step(models.StepKey, "Wrong account code", "")
			prompt = "file_string://" + promptInvalid + "!" + promptEnter
			continue
		}
		s.wrong.clear(key)
		models.CountAccountCode(db, code.ID)
		detail := ""
		if code.OnRecord() != code.Name {
			detail = "account " + code.OnRecord()
		}
		step(models.StepKey, "Account code accepted: "+code.Name, detail)
		conn.Execute("set", "accountcode="+code.OnRecord(), true)
		conn.Execute("set", models.CodePassVar+"="+models.CodePass(uuid, number, code.ID), true)
		conn.Execute("transfer", number+" XML "+context, true)
		return
	}
	stop("No valid account code entered")
}

// ask plays the prompt and reads digits up to #. err means the call ended.
func ask(conn *esl.Call, prompt string) (string, error) {
	ev, err := conn.Execute("play_and_get_digits",
		fmt.Sprintf(`1 %d 1 8000 # %s silence_stream://250 %s ^\d+$ 5000`, models.MaxCodeLen, prompt, entryVar), true)
	if err != nil {
		return "", err
	}
	digits := strings.TrimSpace(ev.Get("Variable_" + entryVar))
	if _, err := conn.Execute("unset", entryVar, true); err != nil {
		return "", err
	}
	if digits == "_undef_" {
		digits = ""
	}
	return digits, nil
}

// guesses counts wrong codes, so they can't be tried one after another over
// many calls. In memory: enough to make guessing slow.
type guesses struct {
	mu  sync.Mutex
	at  map[string][]time.Time
	now func() time.Time
}

const (
	guessWindow = 15 * time.Minute
	maxGuesses  = 10
)

func newGuesses() *guesses { return &guesses{at: map[string][]time.Time{}, now: time.Now} }

func (g *guesses) recent(key string) []time.Time {
	kept := g.at[key]
	for len(kept) > 0 && g.now().Sub(kept[0]) >= guessWindow {
		kept = kept[1:]
	}
	if len(kept) == 0 {
		delete(g.at, key)
	} else {
		g.at[key] = kept
	}
	return kept
}

func (g *guesses) locked(key string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.recent(key)) >= maxGuesses
}

func (g *guesses) add(key string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.at[key] = append(g.recent(key), g.now())
}

func (g *guesses) clear(key string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.at, key)
}
