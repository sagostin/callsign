// Package accountcode asks a caller for the account code a routing rule
// needs. The dialplan hands it calls it won't send out yet. With a right
// code it gives the call a pass (models.CodePass) and starts the dialplan
// again, which picks the rule afresh. Anything else ends the call. A code
// that isn't on the tenant's list may be one its own system knows
// (services/codecheck). Some rules take anything, only to have it on the
// call record.
package accountcode

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"callsign/models"
	"callsign/services/codecheck"
	"callsign/services/esl"
	"callsign/services/esl/route"

	"github.com/fiorix/go-eventsocket/eventsocket"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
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
	anyCode := anyCodeOf(ev.Get("Variable_" + route.CodeAnyVar))
	longest := models.MaxCodeLen
	if anyCode != nil {
		longest = anyCode.Max
	}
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
		if anyCode == nil && s.wrong.locked(key) {
			stop("Too many wrong account codes from " + who)
			return
		}
		digits, err := ask(conn, prompt, longest)
		if err != nil {
			return // hung up
		}
		if digits == "" {
			prompt = promptEnter
			continue
		}
		if anyCode != nil && !anyCode.Takes(digits) {
			step(models.StepKey, "Entered a code of the wrong length", "it takes "+anyCode.Length())
			prompt = "file_string://" + promptInvalid + "!" + promptEnter
			continue
		}
		found, works, err := models.FindAccountCode(db, tenantID, digits, need)
		if err != nil {
			logger.WithError(err).Error("Account code: couldn't check")
			stop("The account code couldn't be checked")
			return
		}
		if anyCode != nil {
			// A code on the list goes on the record as what it's for: its
			// digits are a secret.
			entered := digits
			if found != nil {
				entered = found.OnRecord()
				models.CountAccountCode(db, found.ID)
			}
			step(models.StepKey, "Code entered: "+entered, "any is taken")
			conn.Execute("set", "accountcode="+entered, true)
			conn.Execute("set", models.CodePassVar+"="+models.CodePass(uuid, number, &models.AccountCode{Entered: true}), true)
			conn.Execute("transfer", number+" XML "+context, true)
			return
		}
		var code *models.AccountCode
		if works {
			code = found
		}
		by := "" // the connector it was checked with
		if check, connector := models.ActiveCodeCheck(db, tenantID); found == nil && check != nil {
			by = connector.Name
			conn.Execute("playback", "tone_stream://%(100,100,440)", false) // the caller hears it's working
			answer, r, err := codecheck.Ask(db, tenantID, check, connector, question(db, tenantID, ev, digits, need))
			if err != nil {
				// Not a wrong code: nobody knows. The call can't go out.
				logger.WithFields(log.Fields{"connector": by, "http": r.Status, "ms": r.MS}).Info("Account code: " + err.Error())
				stop("The account code couldn't be checked: no usable answer from " + by)
				return
			}
			if answer != nil && answer.Opens(need) {
				code = answer
			}
		}
		if code == nil {
			s.wrong.add(key)
			detail := ""
			if by != "" {
				detail = "checked with " + by
			}
			step(models.StepKey, "Wrong account code", detail)
			prompt = "file_string://" + promptInvalid + "!" + promptEnter
			continue
		}
		s.wrong.clear(key)
		label, detail := "Account code accepted", ""
		if code.Name != "" {
			label += ": " + code.Name
		}
		if code.OnRecord() != code.Name {
			detail = "account " + code.OnRecord()
		}
		if by == "" {
			models.CountAccountCode(db, code.ID)
		} else {
			detail = strings.TrimPrefix(detail+", checked with "+by, ", ")
		}
		step(models.StepKey, label, detail)
		// A system that names no account leaves the extension's own.
		if account := code.OnRecord(); account != "" {
			conn.Execute("set", "accountcode="+account, true)
		}
		conn.Execute("set", models.CodePassVar+"="+models.CodePass(uuid, number, code), true)
		conn.Execute("transfer", number+" XML "+context, true)
		return
	}
	if anyCode != nil {
		stop("No code entered")
		return
	}
	stop("No valid account code entered")
}

// anyCodeOf reads route.CodeAnyVar, nil when the code has to be a right one.
func anyCodeOf(v string) *models.AnyCode {
	var a models.AnyCode
	if n, _ := fmt.Sscanf(v, "%d-%d", &a.Min, &a.Max); n != 2 || a.Min < 1 || a.Max < a.Min || a.Max > models.MaxAnyCodeLen {
		return nil
	}
	return &a
}

// question is what the tenant's own system is asked.
func question(db *gorm.DB, tenantID uint, ev *eventsocket.Event, digits string, need [][]string) codecheck.Question {
	to := ev.Get("Caller-Destination-Number")
	dialled := models.DialledNumber(to, ev.Get("Variable_"+models.DialledVar), ev.Get("Variable_"+models.DialledAsVar))
	number := ev.Get("Variable_" + models.CalledVar)
	if number == "" {
		number = models.TenantCountry(db, tenantID).ToE164(to)
	}
	return codecheck.Question{Code: digits, Number: number, Dialed: dialled, NeedsTags: need, CallID: ev.Get("Unique-Id"),
		Caller: codecheck.Caller{Extension: models.AuthenticatedExtension(db, tenantID, ev.Get("Variable_sip_auth_username")),
			Name: ev.Get("Caller-Caller-Id-Name"), CallerID: ev.Get("Caller-Caller-Id-Number")}}
}

// ask plays the prompt and reads digits up to #. err means the call ended.
func ask(conn *esl.Call, prompt string, longest int) (string, error) {
	ev, err := conn.Execute("play_and_get_digits",
		fmt.Sprintf(`1 %d 1 8000 # %s silence_stream://250 %s ^\d+$ 5000`, longest, prompt, entryVar), true)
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
