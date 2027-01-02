// Package broadcast calls a campaign's list of people and plays them a
// message. The list and every result live in the database, so a restart
// or a pause carries on where it stopped and nobody is called twice.
package broadcast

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
)

// Every is how often campaigns are looked at.
var Every = 3 * time.Second

// LateAfter is how late a scheduled campaign may start (the API was down)
// before it waits for a person instead.
var LateAfter = time.Hour

// MaxCalls limits the broadcast calls under way over all campaigns.
const MaxCalls = 200

// maxTalk is how long an answered call counts as under way when its call
// record never comes.
const maxTalk = 15 * time.Minute

// maxFaults line faults in a row pause a campaign, rather than burning
// through its list while the carrier is down.
const maxFaults = 5

// Var tells an answered call which recipient it is (its call's UUID).
const Var = "broadcast_call"

// Dialer places calls; *esl.Manager satisfies it.
type Dialer interface {
	IsConnected() bool
	DialAPI(command string, timeout time.Duration) (string, error)
}

// Worker runs the campaigns.
type Worker struct {
	DB     *gorm.DB
	Dialer Dialer
	Now    func() time.Time // tests

	wg     sync.WaitGroup
	mu     sync.Mutex
	faults map[uint]int // line faults in a row, by campaign
}

// New returns a worker; Run starts it.
func New(db *gorm.DB, d Dialer) *Worker { return &Worker{DB: db, Dialer: d} }

func (w *Worker) now() time.Time {
	if w.Now != nil {
		return w.Now()
	}
	return time.Now()
}

// Run looks after campaigns until stop closes.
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

// Ready says why a campaign can't start, or nil.
func Ready(db *gorm.DB, c *models.BroadcastCampaign) error {
	if !models.ModuleEnabled(db, c.TenantID, models.ModuleCallBroadcast) {
		return errors.New("call broadcast is turned off for this tenant (Tenant Settings → Modules)")
	}
	if c.Say == "" && (c.Play == "" || models.ValidateIVRAudio(db, c.TenantID, c.Play) != nil) {
		return errors.New("choose a message to play")
	}
	var pending int64
	db.Model(&models.BroadcastRecipient{}).Where("campaign_id = ? AND status = ?", c.ID, models.BroadcastPending).Count(&pending)
	if pending == 0 {
		return errors.New("there is nobody left to call")
	}
	var outside models.BroadcastRecipient
	if db.Where("campaign_id = ? AND status = ? AND number LIKE ?", c.ID, models.BroadcastPending, "+%").Order("id").
		Limit(1).Find(&outside).RowsAffected == 0 {
		return nil // extensions only
	}
	if c.CallerID == "" {
		return errors.New("choose which of your numbers the calls come from")
	}
	if !models.OwnsNumber(db, c.TenantID, c.CallerID) {
		return errors.New("the caller ID is no longer one of your numbers")
	}
	if _, err := models.PickOutboundRoute(db, c.TenantID, outside.Number, classes(c)); errors.Is(err, models.ErrNoRoute) {
		return fmt.Errorf("no outbound route can carry a call to %s", outside.Number)
	}
	return nil
}

// classes are the call classes a campaign may use.
func classes(c *models.BroadcastCampaign) string {
	if c.International {
		return models.TollNoInternational + "," + models.TollInternational
	}
	return models.TollNoInternational
}

func (w *Worker) pause(c *models.BroadcastCampaign, from models.BroadcastStatus, why string) {
	w.DB.Model(&models.BroadcastCampaign{}).Where("id = ? AND status = ?", c.ID, from).
		Updates(map[string]interface{}{"status": models.BroadcastStatusPaused, "note": why})
	log.WithFields(log.Fields{"campaign_id": c.ID, "tenant_id": c.TenantID}).Warn("Broadcast paused: " + why)
}

// Tick starts scheduled campaigns that are due, writes off calls that were
// lost and places the next calls of each running campaign. Calls ring in
// the background.
func (w *Worker) Tick() {
	now := w.now()

	var due []models.BroadcastCampaign
	models.Here(w.DB, "tenant_id").Where("status = ? AND scheduled_at <= ?", models.BroadcastStatusScheduled, now).Find(&due)
	for i := range due {
		c := &due[i]
		if now.Sub(*c.ScheduledAt) > LateAfter {
			w.pause(c, models.BroadcastStatusScheduled, "It couldn't start on time because the phone system was down. Start it when you're ready.")
			continue
		}
		if err := Ready(w.DB, c); err != nil {
			w.pause(c, models.BroadcastStatusScheduled, "It couldn't start: "+err.Error()+".")
			continue
		}
		w.DB.Model(&models.BroadcastCampaign{}).Where("id = ? AND status = ?", c.ID, models.BroadcastStatusScheduled).
			Updates(map[string]interface{}{"status": models.BroadcastStatusRunning, "started_at": now, "note": ""})
	}

	// Nothing reported back in time: this API went away mid-call. They may
	// have heard the message, so they aren't called again.
	models.Here(w.DB, "tenant_id").Model(&models.BroadcastRecipient{}).Where("status = ? AND next_at <= ?", models.BroadcastCalling, now).
		Updates(map[string]interface{}{"status": models.BroadcastFailed, "next_at": nil, "ended_at": now,
			"result": "The call was lost before its result was known"})

	if w.Dialer == nil || !w.Dialer.IsConnected() {
		return
	}
	var running []models.BroadcastCampaign
	models.Here(w.DB, "tenant_id").Where("status = ?", models.BroadcastStatusRunning).Order("started_at").Find(&running)
	if len(running) == 0 {
		return
	}
	room := MaxCalls - w.live(0, now)
	for i := range running {
		room -= w.next(&running[i], room, now)
	}
}

// live counts the calls under way for a campaign, or all of them (0).
func (w *Worker) live(campaignID uint, now time.Time) int {
	q := w.DB.Model(&models.BroadcastRecipient{}).
		Where("(status = ? OR (status = ? AND ended_at IS NULL AND answered_at > ?))",
			models.BroadcastCalling, models.BroadcastAnswered, now.Add(-maxTalk))
	if campaignID != 0 {
		q = q.Where("campaign_id = ?", campaignID)
	}
	var n int64
	if q.Count(&n).Error != nil {
		return MaxCalls // unknown: place no more
	}
	return int(n)
}

// next places a campaign's next calls, up to room, and returns how many.
func (w *Worker) next(c *models.BroadcastCampaign, room int, now time.Time) int {
	if !models.ModuleEnabled(w.DB, c.TenantID, models.ModuleCallBroadcast) {
		w.pause(c, models.BroadcastStatusRunning, "Call broadcast was turned off for this tenant.")
		return 0
	}
	live := w.live(c.ID, now)
	if live == 0 {
		var left int64
		if w.DB.Model(&models.BroadcastRecipient{}).Where("campaign_id = ? AND status = ?", c.ID, models.BroadcastPending).
			Count(&left).Error == nil && left == 0 {
			w.DB.Model(&models.BroadcastCampaign{}).Where("id = ? AND status = ?", c.ID, models.BroadcastStatusRunning).
				Updates(map[string]interface{}{"status": models.BroadcastStatusCompleted, "completed_at": now})
			return 0
		}
	}
	room = min(room, c.ConcurrentLimit-live)
	if room <= 0 || !c.InWindow(now.In(models.TenantLocation(w.DB, c.TenantID))) {
		return 0
	}
	var tenant models.Tenant
	if w.DB.Select("id", "name", "domain", "enabled").First(&tenant, c.TenantID).Error != nil {
		return 0
	}
	if !tenant.Enabled {
		w.pause(c, models.BroadcastStatusRunning, "The tenant was turned off.")
		return 0
	}
	var rows []models.BroadcastRecipient
	w.DB.Where("campaign_id = ? AND status = ? AND (next_at IS NULL OR next_at <= ?)", c.ID, models.BroadcastPending, now).
		Order("attempts, id").Limit(room).Find(&rows)
	placed := 0
	for i := range rows {
		r := rows[i]
		var out int64
		if w.DB.Model(&models.BroadcastOptOut{}).Where("tenant_id = ? AND number = ?", c.TenantID, r.Number).Count(&out).Error != nil {
			continue // unknown: don't call
		}
		if out > 0 {
			w.DB.Model(&r).Where("status = ?", models.BroadcastPending).
				Updates(map[string]interface{}{"status": models.BroadcastSkipped, "next_at": nil, "result": "Asked not to be called"})
			continue
		}
		if !w.claim(c, &r, now) {
			continue
		}
		placed++
		w.wg.Add(1)
		go func() {
			defer w.wg.Done()
			w.call(c, &tenant, &r)
		}()
	}
	return placed
}

// ringTime is how long one originate may take to answer us.
func ringTime(c *models.BroadcastCampaign) time.Duration {
	return time.Duration(c.Timeout+15) * time.Second
}

// claim starts a try: only one worker gets the recipient, and only while
// the campaign is still running.
func (w *Worker) claim(c *models.BroadcastCampaign, r *models.BroadcastRecipient, now time.Time) bool {
	id := uuid.NewString()
	res := w.DB.Model(&models.BroadcastRecipient{}).
		Where("id = ? AND status = ? AND campaign_id IN (?)", r.ID, models.BroadcastPending,
			w.DB.Model(&models.BroadcastCampaign{}).Select("id").Where("id = ? AND status = ?", c.ID, models.BroadcastStatusRunning)).
		Updates(map[string]interface{}{"status": models.BroadcastCalling, "attempts": gorm.Expr("attempts + 1"),
			"call_uuid": id, "started_at": now, "answered_at": nil, "ended_at": nil, "duration_s": 0,
			"next_at": now.Add(2*ringTime(c) + time.Minute)}) // two gateways, and a margin
	if res.Error != nil || res.RowsAffected != 1 {
		return false
	}
	r.Status, r.CallUUID, r.Attempts = models.BroadcastCalling, id, r.Attempts+1
	return true
}

// outcome is how a try ended.
type outcome struct {
	status, result string
	final          bool // no point trying again
	fault          bool // our line or carrier, not the person called
	unplaced       bool // the call never left: doesn't count as a try
	congested      bool // refused for want of a line, ours or the carrier's
	noLine         bool // the tenant's own lines were all in use: tried again soon, and not a try
}

var (
	gatewayNameRE = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	dialNumberRE  = regexp.MustCompile(`^\+?[0-9*#]+$`)
	extensionRE   = regexp.MustCompile(`^[0-9A-Za-z_.-]{1,32}$`)
	causeRE       = regexp.MustCompile(`^[A-Z][A-Z0-9_]+$`)
)

func (w *Worker) call(c *models.BroadcastCampaign, tenant *models.Tenant, r *models.BroadcastRecipient) {
	if !strings.HasPrefix(r.Number, "+") {
		var ext models.Extension
		switch {
		case !extensionRE.MatchString(r.Number) ||
			w.DB.Where("tenant_id = ? AND extension = ? AND enabled = ?", c.TenantID, r.Number, true).First(&ext).Error != nil:
			w.finish(c, r, outcome{status: models.BroadcastFailed, result: "No such extension, or it's turned off", final: true})
		case ext.DoNotDisturb:
			w.finish(c, r, outcome{status: models.BroadcastNoAnswer, result: "On do not disturb"})
		default:
			w.finish(c, r, w.dial(c, command(c, tenant, r, "user/"+ext.Extension+"@"+tenant.Domain, nil)))
		}
		return
	}

	pick, err := models.PickOutboundRoute(w.DB, c.TenantID, r.Number, classes(c))
	switch {
	case errors.Is(err, models.ErrNumberBlocked):
		models.CountCallBlock(w.DB, c.TenantID, pick.Block.Ref(), w.now())
		w.finish(c, r, outcome{status: models.BroadcastSkipped, result: "Stopped by a call block", final: true})
		return
	case errors.Is(err, models.ErrNeedsCode), errors.Is(err, models.ErrNoCodes):
		w.finish(c, r, outcome{status: models.BroadcastFailed, result: "The route for this number needs an account code, which a broadcast can't enter", final: true})
		return
	case errors.Is(err, models.ErrCallLimit), errors.Is(err, models.ErrCountryOff):
		w.finish(c, r, outcome{status: models.BroadcastFailed, result: pick.Refusal(err), final: true})
		return
	case errors.Is(err, models.ErrNumberBarred):
		w.finish(c, r, outcome{status: models.BroadcastFailed, result: "The broadcast isn't allowed to call this number", final: true})
		return
	case err != nil:
		w.finish(c, r, outcome{status: models.BroadcastFailed, result: "No outbound route matches this number", fault: true})
		return
	case pick.Emergency || pick.Country.IsEmergency(pick.Sent):
		w.finish(c, r, outcome{status: models.BroadcastFailed, result: "Emergency numbers are never called", final: true})
		return
	case !dialNumberRE.MatchString(pick.Sent):
		w.finish(c, r, outcome{status: models.BroadcastFailed, result: "The route makes this number undiallable", final: true})
		return
	}
	var o outcome
	for i, gw := range pick.Gateways {
		if !gatewayNameRE.MatchString(gw.GatewayName) {
			o = outcome{status: models.BroadcastFailed, result: "The gateway's name can't be dialled", fault: true}
			continue
		}
		if i > 0 { // a new call needs its own id
			id := uuid.NewString()
			if w.DB.Model(&models.BroadcastRecipient{}).Where("id = ? AND call_uuid = ?", r.ID, r.CallUUID).
				Updates(map[string]interface{}{"call_uuid": id, "ended_at": nil}).RowsAffected != 1 {
				break
			}
			r.CallUUID = id
		}
		o = w.dial(c, command(c, tenant, r, gw.Leg(pick.Sent), []string{
			"callsign_route=" + varValue(pick.Route.Name), "callsign_gateway=" + gw.GatewayName,
			"callsign_route_dest=" + pick.Sent, "callsign_route_class=" + varValue(models.RouteOwnClass(pick.Route.TollAllow)),
			pick.CarrierVars(models.LineVars(w.DB, c.TenantID, false), c.TenantID, "")}))
		if o.noLine = o.congested && models.LinesFull(w.DB, w.api, c.TenantID); o.noLine {
			break
		}
		if !o.fault || o.final {
			break // it reached the number, or we can't tell: no second carrier
		}
	}
	w.finish(c, r, o)
}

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

// command is the originate for one recipient. The answered call comes
// back to the feature code module, which plays the message.
func command(c *models.BroadcastCampaign, tenant *models.Tenant, r *models.BroadcastRecipient, endpoint string, extra []string) string {
	name, number := c.CallerName, c.CallerID
	if name == "" {
		name = tenant.Name
	}
	if number == "" {
		number = r.Number // only extensions can be called without one
	}
	vars := append([]string{
		"origination_uuid=" + r.CallUUID,
		callrequest.IDVar + "=" + r.CallUUID, // its call record comes back to Ended
		route.VarName + "=" + route.FeatureCodes,
		Var + "=" + r.CallUUID,
		"domain_name=" + varValue(tenant.Domain),
		"ignore_early_media=true",
		fmt.Sprintf("originate_timeout=%d", c.Timeout),
		"origination_caller_id_name=" + varValue(name),
		"origination_caller_id_number=" + varValue(number),
	}, extra...)
	return fmt.Sprintf("originate {%s}%s '&socket(%s async full)'", strings.Join(vars, ","), endpoint, route.Address())
}

func (w *Worker) dial(c *models.BroadcastCampaign, cmd string) outcome {
	if !w.Dialer.IsConnected() {
		return outcome{unplaced: true}
	}
	body, err := w.Dialer.DialAPI(cmd, ringTime(c))
	return readReply(body, err)
}

// readReply reads originate's answer. A refused call comes back as
// "-ERR CAUSE", which the event socket hands over as an error.
func readReply(body string, err error) outcome {
	body = strings.TrimSpace(body)
	if err != nil {
		msg := strings.TrimSpace(err.Error())
		if msg == "not connected" || strings.HasPrefix(msg, "connecting to FreeSWITCH") {
			return outcome{unplaced: true}
		}
		body = "-ERR " + strings.TrimSpace(strings.TrimPrefix(msg, "-ERR"))
	}
	if strings.HasPrefix(body, "+OK") {
		return outcome{status: models.BroadcastAnswered}
	}
	cause := strings.TrimSpace(strings.TrimPrefix(body, "-ERR"))
	if cause == "EOF" || !causeRE.MatchString(cause) {
		// The connection dropped or timed out: the phone may have rung, so
		// it isn't tried again.
		log.WithField("reply", body).Warn("Broadcast: unclear reply to a call")
		return outcome{status: models.BroadcastFailed, result: "The phone system didn't say how the call went", final: true, fault: true}
	}
	switch cause {
	case "USER_BUSY":
		return outcome{status: models.BroadcastBusy, result: "Busy"}
	case "CALL_REJECTED":
		return outcome{status: models.BroadcastNoAnswer, result: "Declined", final: true}
	case "NO_ANSWER", "NO_USER_RESPONSE", "ORIGINATOR_CANCEL", "ALLOTTED_TIMEOUT", "NORMAL_CLEARING":
		return outcome{status: models.BroadcastNoAnswer, result: "No answer"}
	case "USER_NOT_REGISTERED", "SUBSCRIBER_ABSENT":
		return outcome{status: models.BroadcastFailed, result: "The phone isn't registered"}
	case "UNALLOCATED_NUMBER", "INVALID_NUMBER_FORMAT":
		return outcome{status: models.BroadcastFailed, result: "The number isn't in service", final: true}
	}
	return outcome{status: models.BroadcastFailed, result: "The call couldn't be placed (" + cause + ")", fault: true, congested: cause == models.LineCause}
}

// finish saves how a try ended, and plans the next one.
// api asks the switch something short.
func (w *Worker) api(cmd string) (string, error) { return w.Dialer.DialAPI(cmd, 5*time.Second) }

// noLineWait is how long to wait for one of the tenant's lines.
const noLineWait = 10 * time.Second

func (w *Worker) finish(c *models.BroadcastCampaign, r *models.BroadcastRecipient, o outcome) {
	now := w.now()
	q := w.DB.Model(&models.BroadcastRecipient{}).Where("id = ? AND call_uuid = ? AND status = ?", r.ID, r.CallUUID, models.BroadcastCalling)
	switch {
	case o.noLine:
		q.Updates(map[string]interface{}{"status": models.BroadcastPending, "attempts": r.Attempts - 1, "next_at": now.Add(noLineWait)})
		return
	case o.unplaced:
		q.Updates(map[string]interface{}{"status": models.BroadcastPending, "attempts": r.Attempts - 1, "next_at": nil})
		return
	case o.status == models.BroadcastAnswered:
		q.Updates(answered(now)) // ended_at comes with its call record
	default:
		upd := map[string]interface{}{"status": o.status, "result": o.result, "next_at": nil, "ended_at": now}
		if !o.final && r.Attempts <= c.RetryAttempts {
			upd["status"], upd["next_at"] = models.BroadcastPending, now.Add(time.Duration(c.RetryDelay)*time.Second)
		}
		q.Updates(upd)
	}

	w.mu.Lock()
	if w.faults == nil {
		w.faults = map[uint]int{}
	}
	if o.fault {
		w.faults[c.ID]++
	} else {
		delete(w.faults, c.ID)
	}
	stop := w.faults[c.ID] >= maxFaults
	if stop {
		delete(w.faults, c.ID)
	}
	w.mu.Unlock()
	if stop {
		w.pause(c, models.BroadcastStatusRunning, fmt.Sprintf("%d calls in a row couldn't be placed. The last one: %s. Check the outbound route and its gateway, then start again.", maxFaults, o.result))
	}
}

func answered(now time.Time) map[string]interface{} {
	return map[string]interface{}{"status": models.BroadcastAnswered, "result": "Answered", "next_at": nil,
		"answered_at": gorm.Expr("COALESCE(answered_at, ?)", now)}
}

// Answered finds the recipient an answered call belongs to and marks it.
func Answered(db *gorm.DB, tenantID uint, callUUID string) (*models.BroadcastRecipient, *models.BroadcastCampaign, bool) {
	var r models.BroadcastRecipient
	if callUUID == "" || db.Where("tenant_id = ? AND call_uuid = ?", tenantID, callUUID).First(&r).Error != nil {
		return nil, nil, false
	}
	var c models.BroadcastCampaign
	if db.Unscoped().Where("tenant_id = ?", tenantID).First(&c, r.CampaignID).Error != nil {
		return nil, nil, false
	}
	db.Model(&models.BroadcastRecipient{}).Where("id = ? AND call_uuid = ? AND status = ?", r.ID, callUUID, models.BroadcastCalling).
		Updates(answered(time.Now()))
	return &r, &c, true
}

// Ended closes a recipient's call when its call record arrives.
func Ended(db *gorm.DB, tenantID uint, callUUID string, billsec int) {
	upd := map[string]interface{}{"ended_at": time.Now(), "duration_s": billsec}
	if billsec > 0 {
		upd["status"], upd["result"], upd["next_at"] = models.BroadcastAnswered, "Answered", nil
	}
	db.Model(&models.BroadcastRecipient{}).Where("tenant_id = ? AND call_uuid = ? AND status IN ?", tenantID, callUUID,
		[]string{models.BroadcastCalling, models.BroadcastAnswered}).Updates(upd)
}
