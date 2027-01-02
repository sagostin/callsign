// Package oncall tells the people on a mailbox's on-call list about a new
// message, one after the other, until someone takes it. Everything is kept
// in the database, so an alert carries on after a restart.
package oncall

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"callsign/models"
	"callsign/services/callrequest"
	"callsign/services/esl/route"

	"github.com/google/uuid"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Every is how often alerts are looked at.
var Every = 3 * time.Second

const (
	// Var tells an answered call which alert it is about (its call's UUID).
	Var = "on_call_alert"

	ringSeconds = 30
	replyWithin = (ringSeconds + 15) * time.Second
	// lostAfter is when a call nothing was heard of is written off: two
	// gateways, and a margin.
	lostAfter = 2*replyWithin + time.Minute
	// maxTalk is how long an answered call may take.
	maxTalk = 20 * time.Minute
	// maxAge ends an alert that old: from before a long outage, or from a
	// backup that was put back.
	maxAge = 24 * time.Hour

	lineWait     = 10 * time.Second
	maxLineWaits = 12
)

// Limits of a list.
const (
	MaxContacts = 20
	MaxRounds   = 5
	MaxWait     = 60
)

// Dialer places calls; *esl.Manager satisfies it.
type Dialer interface {
	IsConnected() bool
	DialAPI(command string, timeout time.Duration) (string, error)
}

// Worker runs the alerts.
type Worker struct {
	DB        *gorm.DB
	Dialer    Dialer
	SendText  func(tenantID uint, from, to, body string) error
	SendEmail func(tenantID uint, to, subject, body string) error
	// Lamp updates a mailbox's message lamp.
	Lamp func(extension, domain string, unread, saved int)
	Now  func() time.Time // tests

	wg sync.WaitGroup
}

func (w *Worker) now() time.Time {
	if w.Now != nil {
		return w.Now()
	}
	return time.Now()
}

// Run looks after alerts until stop closes.
func (w *Worker) Run(stop <-chan struct{}) {
	t := time.NewTicker(Every)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			w.Tick()
		}
	}
}

// Wait waits for the calls Tick started (tests).
func (w *Worker) Wait() { w.wg.Wait() }

// Raise starts an alert for a new message, if its mailbox has an on-call
// list turned on.
func Raise(db *gorm.DB, box *models.VoicemailBox, boxName string, m *models.VoicemailMessage) {
	if m.ID == 0 {
		return
	}
	l, err := models.OnCallListOf(db, box.TenantID, box.ID)
	if err != nil {
		log.WithError(err).WithField("message_id", m.ID).Error("On call: couldn't read the list, nobody was told")
		return
	}
	if !l.Enabled || len(l.Contacts) == 0 {
		return
	}
	now := time.Now()
	a := models.OnCallAlert{TenantID: box.TenantID, BoxID: box.ID, MessageID: m.ID, Mailbox: box.Extension, MailboxName: boxName,
		From: m.CallerIDNumber, FromName: m.CallerIDName, Duration: m.Duration, RecordedAt: m.RecordedAt,
		Status: models.OnCallWaiting, Order: l.Order(now.In(models.TenantLocation(db, box.TenantID))), Rounds: max(l.Rounds, 1),
		NextAt: &now, Steps: []models.OnCallStep{}}
	if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&a).Error; err != nil {
		log.WithError(err).WithField("message_id", m.ID).Error("On call: couldn't start the alert, nobody was told")
	}
}

// HoldDelete puts off deleting an emailed message while people are still
// being told about it. It reports whether it did.
func HoldDelete(db *gorm.DB, messageID uint) bool {
	return db.Model(&models.OnCallAlert{}).Where("message_id = ? AND status IN ?", messageID, models.OnCallOpen).
		Update("delete_message", true).RowsAffected > 0
}

// Stop ends an alert by hand. It reports whether it was still going.
func Stop(db *gorm.DB, tenantID, id uint) bool {
	return db.Model(&models.OnCallAlert{}).Where("tenant_id = ? AND id = ? AND status IN ?", tenantID, id, models.OnCallOpen).
		Updates(closing(models.OnCallCancelled, time.Now())).RowsAffected > 0
}

func closing(status string, now time.Time) map[string]interface{} {
	return map[string]interface{}{"status": status, "next_at": nil, "closed_at": now}
}

// Tick moves every alert that is due on by one step. Calls ring in the
// background.
func (w *Worker) Tick() {
	now := w.now()
	w.deleteHeld()

	var open []models.OnCallAlert
	if err := models.Here(w.DB, "tenant_id").Where("status IN ?", models.OnCallOpen).Order("id").Find(&open).Error; err != nil {
		log.WithError(err).Warn("On call: couldn't read the alerts")
		return
	}
	// One call at a time for a mailbox: its first person's phone can only
	// ring for one message.
	busy := map[uint]bool{}
	for _, a := range open {
		if a.Status != models.OnCallWaiting && a.NextAt != nil && a.NextAt.After(now) {
			busy[a.BoxID] = true
		}
	}
	for i := range open {
		a := &open[i]
		if a.NextAt != nil && a.NextAt.After(now) && a.Status != models.OnCallWaiting {
			continue
		}
		if a.Status != models.OnCallWaiting {
			result := "The call was lost before its result was known"
			if a.Status == models.OnCallTalking {
				result = "Answered, but didn't take it"
			}
			w.next(a, result, false)
			continue
		}
		if status, why := w.over(a, now); status != "" {
			if w.DB.Model(&models.OnCallAlert{}).Where("id = ? AND status = ?", a.ID, models.OnCallWaiting).
				Updates(closing(status, now)).RowsAffected == 1 && status == models.OnCallMissed {
				w.missed(a, why)
			}
			continue
		}
		if a.NextAt != nil && a.NextAt.After(now) {
			continue
		}
		c, _ := a.Contact()
		if c.By != models.OnCallByText && (busy[a.BoxID] || w.Dialer == nil || !w.Dialer.IsConnected()) {
			continue
		}
		if !w.claim(a, now) {
			continue
		}
		if c.By != models.OnCallByText {
			busy[a.BoxID] = true
		}
		w.wg.Add(1)
		go func() {
			defer w.wg.Done()
			w.tell(a, c)
		}()
	}
}

// over is the state to close a waiting alert with, or "".
func (w *Worker) over(a *models.OnCallAlert, now time.Time) (status, why string) {
	var m models.VoicemailMessage
	res := w.DB.Select("id", "is_new").Where("id = ?", a.MessageID).Limit(1).Find(&m)
	if res.Error != nil {
		return "", "" // unknown: carry on
	}
	if res.RowsAffected == 0 || !m.IsNew {
		return models.OnCallListened, ""
	}
	if l, err := models.OnCallListOf(w.DB, a.TenantID, a.BoxID); err == nil && !l.Enabled {
		return models.OnCallCancelled, ""
	}
	var t models.Tenant
	if w.DB.Select("id", "enabled").First(&t, a.TenantID).Error == nil && !t.Enabled ||
		!models.ModuleEnabled(w.DB, a.TenantID, models.ModuleVoicemail) {
		return models.OnCallCancelled, ""
	}
	if now.Sub(a.CreatedAt) > maxAge {
		return models.OnCallMissed, "The alert was held up for more than a day."
	}
	if _, more := a.Contact(); !more && (a.NextAt == nil || !a.NextAt.After(now)) {
		return models.OnCallMissed, "Everyone on the list was told, and nobody took it."
	}
	return "", ""
}

// claim starts a person's turn: only one worker gets it.
func (w *Worker) claim(a *models.OnCallAlert, now time.Time) bool {
	id := uuid.NewString()
	until := now.Add(lostAfter)
	res := w.DB.Model(&models.OnCallAlert{}).Where("id = ? AND status = ? AND step = ?", a.ID, models.OnCallWaiting, a.Step).
		Updates(map[string]interface{}{"status": models.OnCallCalling, "call_uuid": id, "next_at": until})
	if res.Error != nil || res.RowsAffected != 1 {
		return false
	}
	a.Status, a.CallUUID, a.NextAt = models.OnCallCalling, id, &until
	return true
}

// next records how a person's turn went and moves on. With wait, the next
// person's turn comes after the list's wait.
func (w *Worker) next(a *models.OnCallAlert, result string, wait bool) {
	advance(w.DB, a, result, wait, w.now())
}

func advance(db *gorm.DB, a *models.OnCallAlert, result string, wait bool, now time.Time) {
	c, ok := a.Contact()
	steps := a.Steps
	if ok {
		steps = append(append([]models.OnCallStep{}, steps...),
			models.OnCallStep{At: now, Name: c.Name, Number: c.Number, By: c.By, Result: result})
	}
	step := a.Step + 1
	at := now
	if len(a.Order) > 0 && step < a.Rounds*len(a.Order) && step%len(a.Order) == 0 {
		wait = true // a pause between rounds
	}
	if wait {
		l, err := models.OnCallListOf(db, a.TenantID, a.BoxID)
		if err != nil || l.WaitMinutes < 1 {
			l.WaitMinutes = 5
		}
		at = now.Add(time.Duration(l.WaitMinutes) * time.Minute)
	}
	err := db.Model(&models.OnCallAlert{}).Where("id = ? AND call_uuid = ? AND step = ? AND status IN ?", a.ID, a.CallUUID, a.Step,
		[]string{models.OnCallCalling, models.OnCallTalking}).
		Select("status", "step", "steps", "next_at", "line_waits").
		Updates(&models.OnCallAlert{Status: models.OnCallWaiting, Step: step, Steps: steps, NextAt: &at}).Error
	if err != nil {
		log.WithError(err).WithField("alert_id", a.ID).Error("On call: couldn't save how a call went")
	}
}

// tell takes one person's turn.
func (w *Worker) tell(a *models.OnCallAlert, c models.OnCallContact) {
	l, err := models.OnCallListOf(w.DB, a.TenantID, a.BoxID)
	if err != nil {
		w.next(a, "The on-call list couldn't be read", false)
		return
	}
	texted, textNote := false, ""
	if c.By != models.OnCallByCall && a.LineWaits == 0 {
		if err := w.SendText(a.TenantID, l.TextFrom, c.Number, w.text(a, l)); err != nil {
			textNote = "Text not sent: " + err.Error()
		} else {
			texted, textNote = true, "Text sent"
		}
	}
	if c.By == models.OnCallByText {
		w.next(a, textNote, texted)
		return
	}
	o := w.call(a, c, l)
	switch {
	case o.answered:
		// The call's own script says how it went.
		return
	case o.noLine && a.LineWaits < maxLineWaits:
		w.DB.Model(&models.OnCallAlert{}).Where("id = ? AND call_uuid = ? AND status = ?", a.ID, a.CallUUID, models.OnCallCalling).
			Updates(map[string]interface{}{"status": models.OnCallWaiting, "next_at": w.now().Add(lineWait), "line_waits": a.LineWaits + 1})
		return
	}
	if textNote != "" {
		o.result = textNote + ". " + o.result
	}
	w.next(a, o.result, texted)
}

// text is what a texted person gets.
func (w *Worker) text(a *models.OnCallAlert, l models.OnCallList) string {
	from := a.From
	if a.FromName != "" && a.FromName != a.From {
		from = strings.TrimSpace(a.FromName + " " + a.From)
	}
	if from == "" {
		from = "an unknown number"
	}
	at := a.RecordedAt.In(models.TenantLocation(w.DB, a.TenantID)).Format("3:04 PM")
	s := fmt.Sprintf("New voicemail in %s from %s at %s (%s).", a.MailboxName, from, at, models.FormatDuration(a.Duration))
	if a.Step+1 < a.Rounds*len(a.Order) {
		s += fmt.Sprintf(" Listen to it within %d min, or the next alert goes out.", l.WaitMinutes)
	}
	return s
}

// outcome is how a call went.
type outcome struct {
	result   string
	answered bool
	fault    bool // the line, not the person: another gateway may do
	noLine   bool // the tenant's own lines were all in use
}

var (
	gatewayNameRE = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	dialNumberRE  = regexp.MustCompile(`^\+?[0-9*#]+$`)
	extensionRE   = regexp.MustCompile(`^[0-9A-Za-z_.-]{1,32}$`)
	causeRE       = regexp.MustCompile(`^[A-Z][A-Z0-9_]+$`)
)

// PickRoute is the outbound route to a person's number.
func PickRoute(db *gorm.DB, tenantID uint, number string) (models.OutboundPick, error) {
	pick, err := models.PickOutboundRoute(db, tenantID, number, models.TollNoInternational)
	switch {
	case errors.Is(err, models.ErrTenantOff):
		return pick, errors.New("the tenant is turned off")
	case errors.Is(err, models.ErrNumberBlocked):
		return pick, errors.New("a call block stops calls to this number")
	case errors.Is(err, models.ErrNeedsCode), errors.Is(err, models.ErrNoCodes):
		return pick, errors.New("the route for this number needs an account code, which an alert can't enter")
	case errors.Is(err, models.ErrCallLimit), errors.Is(err, models.ErrCountryOff):
		return pick, errors.New(strings.ToLower(pick.Refusal(err)[:1]) + pick.Refusal(err)[1:])
	case errors.Is(err, models.ErrNumberBarred):
		return pick, errors.New("on-call alerts can't call international or premium numbers")
	case err != nil:
		return pick, errors.New("no outbound route matches this number")
	case pick.Emergency || pick.Country.IsEmergency(pick.Sent):
		return pick, errors.New("emergency numbers are never called")
	case !dialNumberRE.MatchString(pick.Sent):
		return pick, errors.New("the route makes this number undiallable")
	}
	return pick, nil
}

func (w *Worker) call(a *models.OnCallAlert, c models.OnCallContact, l models.OnCallList) outcome {
	var tenant models.Tenant
	if w.DB.Select("id", "name", "domain").First(&tenant, a.TenantID).Error != nil {
		return outcome{result: "The call couldn't be placed"}
	}
	if !strings.HasPrefix(c.Number, "+") {
		var ext models.Extension
		if !extensionRE.MatchString(c.Number) ||
			w.DB.Where("tenant_id = ? AND extension = ? AND enabled = ?", a.TenantID, c.Number, true).First(&ext).Error != nil {
			return outcome{result: "No such extension, or it's turned off"}
		}
		// Do not disturb doesn't hold it up: they are on call.
		return w.dial(command(a, &tenant, a.Mailbox, "user/"+ext.Extension+"@"+tenant.Domain, nil))
	}
	pick, err := PickRoute(w.DB, a.TenantID, c.Number)
	if err != nil {
		return outcome{result: "Not called: " + err.Error()}
	}
	if !models.OwnsNumber(w.DB, a.TenantID, l.CallFrom) {
		return outcome{result: "Not called: the number to call from is no longer yours"}
	}
	o := outcome{result: "The route has no gateway"}
	for i, gw := range pick.Gateways {
		if !gatewayNameRE.MatchString(gw.GatewayName) {
			o = outcome{result: "The gateway's name can't be dialled", fault: true}
			continue
		}
		if i > 0 { // a new call needs its own id
			id := uuid.NewString()
			if w.DB.Model(&models.OnCallAlert{}).Where("id = ? AND call_uuid = ? AND status = ?", a.ID, a.CallUUID, models.OnCallCalling).
				Update("call_uuid", id).RowsAffected != 1 {
				break // stopped meanwhile
			}
			a.CallUUID = id
		}
		o = w.dial(command(a, &tenant, l.CallFrom, gw.Leg(pick.Sent), []string{
			"callsign_route=" + varValue(pick.Route.Name), "callsign_gateway=" + gw.GatewayName,
			"callsign_route_dest=" + pick.Sent, "callsign_route_class=" + varValue(models.RouteOwnClass(pick.Route.TollAllow)),
			pick.CarrierVars(models.LineVars(w.DB, a.TenantID, false), a.TenantID, "")}))
		if o.noLine = o.noLine && models.LinesFull(w.DB, w.api, a.TenantID); o.noLine || !o.fault {
			break
		}
	}
	return o
}

// api asks the switch something short.
func (w *Worker) api(cmd string) (string, error) { return w.Dialer.DialAPI(cmd, 5*time.Second) }

// varValue makes a value safe inside an originate's {…}.
func varValue(v string) string {
	v = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 || strings.ContainsRune(`,'"{}[]^\|$`, r) {
			return -1
		}
		return r
	}, v)
	if strings.Contains(v, " ") {
		return "'" + v + "'"
	}
	return v
}

// command is the originate for a person. The answered call comes back to
// the feature code module, which offers them the message.
func command(a *models.OnCallAlert, tenant *models.Tenant, from, endpoint string, extra []string) string {
	vars := append([]string{
		"origination_uuid=" + a.CallUUID,
		callrequest.IDVar + "=" + a.CallUUID,
		route.VarName + "=" + route.FeatureCodes,
		Var + "=" + a.CallUUID,
		"domain_name=" + varValue(tenant.Domain),
		"ignore_early_media=true",
		fmt.Sprintf("originate_timeout=%d", ringSeconds),
		"origination_caller_id_name=" + varValue("On call "+a.MailboxName),
		"origination_caller_id_number=" + varValue(from),
	}, extra...)
	return fmt.Sprintf("originate {%s}%s '&socket(%s async full)'", strings.Join(vars, ","), endpoint, route.Address())
}

func (w *Worker) dial(cmd string) outcome {
	body, err := w.Dialer.DialAPI(cmd, replyWithin)
	return readReply(body, err)
}

// readReply reads originate's answer. A refused call comes back as
// "-ERR CAUSE", which the event socket hands over as an error.
func readReply(body string, err error) outcome {
	body = strings.TrimSpace(body)
	if err != nil {
		body = "-ERR " + strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(err.Error()), "-ERR"))
	}
	if strings.HasPrefix(body, "+OK") {
		return outcome{answered: true}
	}
	cause := strings.TrimSpace(strings.TrimPrefix(body, "-ERR"))
	switch cause {
	case "USER_BUSY":
		return outcome{result: "Busy"}
	case "CALL_REJECTED":
		return outcome{result: "Declined"}
	case "NO_ANSWER", "NO_USER_RESPONSE", "ORIGINATOR_CANCEL", "ALLOTTED_TIMEOUT", "NORMAL_CLEARING":
		return outcome{result: "No answer"}
	case "USER_NOT_REGISTERED", "SUBSCRIBER_ABSENT":
		return outcome{result: "The phone isn't registered"}
	case "UNALLOCATED_NUMBER", "INVALID_NUMBER_FORMAT":
		return outcome{result: "The number isn't in service"}
	}
	if cause == "EOF" || !causeRE.MatchString(cause) {
		log.WithField("reply", body).Warn("On call: unclear reply to a call")
		return outcome{result: "The phone system didn't say how the call went"}
	}
	return outcome{result: "The call couldn't be placed (" + cause + ")", fault: true, noLine: cause == models.LineCause}
}

// missed says loudly that nobody took a message.
func (w *Worker) missed(a *models.OnCallAlert, why string) {
	log.WithFields(log.Fields{"tenant_id": a.TenantID, "mailbox": a.Mailbox, "message_id": a.MessageID}).Warn("On call: nobody took a message")
	l, err := models.OnCallListOf(w.DB, a.TenantID, a.BoxID)
	if err != nil || l.MissedEmail == "" || w.SendEmail == nil {
		return
	}
	at := a.RecordedAt.In(models.TenantLocation(w.DB, a.TenantID))
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\nMailbox: %s\nFrom: %s\nLeft: %s\nLength: %s\n\nWho was told:\n", why, a.MailboxName,
		strings.TrimSpace(a.FromName+" "+a.From), at.Format("Mon, Jan 2 2006, 3:04 PM MST"), models.FormatDuration(a.Duration))
	for _, s := range a.Steps {
		fmt.Fprintf(&b, "- %s  %s (%s): %s\n", s.At.In(at.Location()).Format("3:04 PM"), s.Name, s.Number, s.Result)
	}
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		if err := w.SendEmail(a.TenantID, l.MissedEmail, "Nobody took the voicemail in "+a.MailboxName, b.String()); err != nil {
			log.WithError(err).WithField("tenant_id", a.TenantID).Error("On call: couldn't email that nobody took a message")
		}
	}()
}

// deleteHeld deletes messages whose "delete after emailing" waited for
// their alert, which is now over.
func (w *Worker) deleteHeld() {
	var rows []models.OnCallAlert
	models.Here(w.DB, "tenant_id").Where("delete_message = ? AND status NOT IN ?", true, models.OnCallOpen).Find(&rows)
	for _, a := range rows {
		if w.DB.Model(&models.OnCallAlert{}).Where("id = ? AND delete_message = ?", a.ID, true).Update("delete_message", false).RowsAffected != 1 {
			continue
		}
		var m models.VoicemailMessage
		if w.DB.Where("id = ?", a.MessageID).Limit(1).Find(&m).RowsAffected == 0 || w.DB.Delete(&m).Error != nil {
			continue
		}
		models.DeleteSummaries(w.DB, models.AISourceVoicemail, m.ID)
		models.RemoveVoicemailFileIfUnused(w.DB, m.FilePath)
		var box models.VoicemailBox
		var t models.Tenant
		if w.DB.First(&box, a.BoxID).Error == nil && w.DB.Select("id", "domain").First(&t, a.TenantID).Error == nil {
			unread, saved := box.Recount(w.DB)
			if w.Lamp != nil {
				w.Lamp(box.Extension, t.Domain, unread, saved)
			}
		}
	}
}

// Answered finds the alert an answered call is about and marks it.
func Answered(db *gorm.DB, tenantID uint, callUUID string) (*models.OnCallAlert, bool) {
	var a models.OnCallAlert
	if callUUID == "" || db.Where("tenant_id = ? AND call_uuid = ? AND status = ?", tenantID, callUUID, models.OnCallCalling).
		First(&a).Error != nil {
		return nil, false
	}
	until := time.Now().Add(maxTalk)
	if db.Model(&models.OnCallAlert{}).Where("id = ? AND call_uuid = ? AND status = ?", a.ID, callUUID, models.OnCallCalling).
		Updates(map[string]interface{}{"status": models.OnCallTalking, "next_at": until}).RowsAffected != 1 {
		return nil, false
	}
	a.Status, a.NextAt = models.OnCallTalking, &until
	return &a, true
}

// Take ends an alert: the person on the call has it. It reports whether
// that was still possible.
func Take(db *gorm.DB, a *models.OnCallAlert) bool {
	now := time.Now()
	c, _ := a.Contact()
	steps := append(append([]models.OnCallStep{}, a.Steps...),
		models.OnCallStep{At: now, Name: c.Name, Number: c.Number, By: c.By, Result: "Took it"})
	return db.Model(&models.OnCallAlert{}).Where("id = ? AND call_uuid = ? AND status = ?", a.ID, a.CallUUID, models.OnCallTalking).
		Select("status", "steps", "taken_by", "next_at", "closed_at").
		Updates(&models.OnCallAlert{Status: models.OnCallTaken, Steps: steps, TakenBy: c.Name, ClosedAt: &now}).RowsAffected == 1
}

// PassOn moves an alert to the next person after a call that was answered.
func PassOn(db *gorm.DB, a *models.OnCallAlert, result string) {
	advance(db, a, result, false, time.Now())
}
