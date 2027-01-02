package queuecallback

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"callsign/models"
	"callsign/services/callrequest"
	eslroute "callsign/services/esl/route"

	"github.com/google/uuid"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// Every is how often callbacks are looked at.
var Every = 3 * time.Second

const (
	ringSeconds = 30
	// replyWithin is how long the switch may take to say how a try went.
	replyWithin = (ringSeconds + 15) * time.Second
	// lostAfter is when a try nothing was heard of is written off.
	lostAfter = replyWithin + time.Minute
)

// Switch runs commands on FreeSWITCH; *esl.Manager satisfies it.
type Switch interface {
	IsConnected() bool
	API(command string) (string, error)
	DialAPI(command string, timeout time.Duration) (string, error)
}

// Worker places the calls.
type Worker struct {
	DB     *gorm.DB
	Switch Switch
	Now    func() time.Time // tests

	wg sync.WaitGroup
}

// New returns a worker; Run starts it.
func New(db *gorm.DB, s Switch) *Worker { return &Worker{DB: db, Switch: s} }

func (w *Worker) now() time.Time {
	if w.Now != nil {
		return w.Now()
	}
	return time.Now()
}

// Run looks after callbacks until stop closes.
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

// Tick closes callbacks that ran out of time and rings the next ones there
// are free agents for, oldest first. Calls ring in the background.
func (w *Worker) Tick() {
	now := w.now()
	var rows []models.QueueCallback
	if err := models.Here(w.DB, "tenant_id").Where("status IN ?", open).Order("requested_at, id").Find(&rows).Error; err != nil {
		log.WithError(err).Warn("Queue callback: couldn't read the requests")
		return
	}
	var tenants []uint
	byTenant := map[uint][]models.QueueCallback{}
	for _, cb := range rows {
		if len(byTenant[cb.TenantID]) == 0 {
			tenants = append(tenants, cb.TenantID)
		}
		byTenant[cb.TenantID] = append(byTenant[cb.TenantID], cb)
	}
	var onCall map[string]bool // agents on any call, asked once a tick
	for _, id := range tenants {
		w.tenant(id, byTenant[id], now, &onCall)
	}
}

func (w *Worker) tenant(tenantID uint, rows []models.QueueCallback, now time.Time, onCall *map[string]bool) {
	queues := map[uint]*models.Queue{}
	var found []models.Queue
	if w.DB.Where("tenant_id = ?", tenantID).Find(&found).Error != nil {
		return
	}
	for i := range found {
		queues[found[i].ID] = &found[i]
	}

	var due, live []models.QueueCallback
	for _, cb := range rows {
		q := queues[cb.QueueID]
		late := cb.NextAt != nil && !cb.NextAt.After(now)
		switch {
		case cb.Status == models.CallbackCalling && late && cb.Unanswered != "":
			w.finish(q, &cb, readCause(cb.Unanswered))
		case cb.Status != models.CallbackPending && (late || cb.NextAt == nil):
			// The API went away during the call. They may have been rung, or
			// have spoken to someone, so they aren't rung again.
			w.end(&cb, models.CallbackFailed, "The call was lost before its result was known", now)
		case cb.Status != models.CallbackPending:
			live = append(live, cb)
		case q == nil:
			w.end(&cb, models.CallbackFailed, "The queue was deleted", now)
		case now.Sub(cb.RequestedAt) > time.Duration(max(q.CallbackExpireHours, 1))*time.Hour:
			result := "No agent was free in time"
			if cb.Attempts > 0 {
				result = "Not reached in time. Last try: " + cb.Result
			}
			w.end(&cb, models.CallbackExpired, result, now)
		case q.Enabled && (cb.NextAt == nil || late):
			due = append(due, cb)
		}
	}
	InOrder(due)
	if len(due) == 0 || w.Switch == nil || !w.Switch.IsConnected() || !models.ModuleEnabled(w.DB, tenantID, models.ModuleCallCenter) {
		return
	}
	var tenant models.Tenant
	if w.DB.Select("id", "name", "domain", "enabled").First(&tenant, tenantID).Error != nil || !tenant.Enabled {
		return
	}

	// Each call under way and each caller on hold will take an agent. Agents
	// can be in several queues, so one taken is gone from all of them.
	taken := map[string]bool{}
	free := map[uint][]string{}
	on := map[uint][]models.SwitchQueue{} // what each queue is on the switch
	look := func(q *models.Queue) []models.SwitchQueue {
		if on[q.ID] == nil {
			list, err := models.LoadSwitchQueues(w.DB, q, tenant.Domain)
			if err != nil {
				log.WithError(err).WithField("queue_id", q.ID).Warn("Queue callback: couldn't read the queue's skills")
				list = []models.SwitchQueue{{Name: q.Name}}
			}
			on[q.ID] = list
		}
		return on[q.ID]
	}
	// take finds a free agent of the queue, one of only if that isn't nil.
	take := func(queueID uint, only map[string]bool) bool {
		if _, asked := free[queueID]; !asked {
			free[queueID] = nil
			if q := queues[queueID]; q != nil {
				free[queueID] = w.freeAgents(models.SwitchQueueName(q.Name, tenant.Domain), onCall)
			}
		}
		for _, a := range free[queueID] {
			if !taken[a] && (only == nil || only[a]) {
				taken[a] = true
				return true
			}
		}
		return false
	}
	for _, cb := range live {
		take(cb.QueueID, nil)
	}
	counted := map[uint]bool{}
	for _, cb := range due {
		q := queues[cb.QueueID]
		if !counted[q.ID] {
			counted[q.ID] = true
			var names []string
			for _, sq := range look(q) {
				names = append(names, models.SwitchQueueName(sq.Name, tenant.Domain))
			}
			waiting, ok := CountWaiting(w.Switch, names...)
			if !ok {
				free[q.ID] = nil // unknown: ring nobody
			}
			for ; waiting > 0 && take(q.ID, nil); waiting-- {
			}
		}
		var only map[string]bool
		if skill := SkillNow(q, &cb, now); skill != 0 {
			only = WithSkill(look(q), skill)
		}
		if !take(q.ID, only) || !w.claim(&cb, len(live), now) {
			continue
		}
		live = append(live, cb)
		w.wg.Add(1)
		go func() {
			defer w.wg.Done()
			w.call(q, &tenant, &cb)
		}()
	}
}

// claim starts a try. API servers take turns, and one whose view of the
// calls under way is out of date starts none: the agent it saw free may be
// taken.
func (w *Worker) claim(cb *models.QueueCallback, live int, now time.Time) bool {
	id := uuid.NewString()
	won := false
	err := w.DB.Transaction(func(tx *gorm.DB) error {
		if err := lockTenant(tx, cb.TenantID); err != nil {
			return err
		}
		var n int64
		if err := tx.Model(&models.QueueCallback{}).Where("tenant_id = ? AND status IN ?", cb.TenantID, underWay).Count(&n).Error; err != nil || int(n) != live {
			return err
		}
		res := tx.Model(&models.QueueCallback{}).
			Where("id = ? AND status = ? AND attempts = ?", cb.ID, models.CallbackPending, cb.Attempts).
			Updates(map[string]interface{}{"status": models.CallbackCalling, "attempts": cb.Attempts + 1, "call_uuid": id,
				"called_at": now, "next_at": now.Add(lostAfter), "unanswered": "", "result": "Ringing"})
		won = res.RowsAffected == 1
		return res.Error
	})
	if err != nil {
		log.WithError(err).WithField("callback_id", cb.ID).Warn("Queue callback: couldn't start a call")
		return false
	}
	if won {
		cb.Status, cb.CallUUID, cb.Attempts = models.CallbackCalling, id, cb.Attempts+1
	}
	return won
}

// freeAgents are the queue's agents mod_callcenter would offer a call to
// now, and whose phone isn't on another call.
func (w *Worker) freeAgents(queue string, onCall *map[string]bool) []string {
	out, err := w.Switch.API("callcenter_config queue list agents " + queue)
	if err != nil {
		return nil
	}
	now := models.SwitchNow().Unix()
	var free []string
	for _, a := range table(out) {
		if !freeAgent(a, now) {
			continue
		}
		if *onCall == nil {
			channels, err := w.Switch.API("show channels as json")
			if err != nil {
				return nil
			}
			in, ok := phonesInUse(channels)
			if !ok {
				return nil // unknown: nobody is free
			}
			*onCall = in
		}
		if !(*onCall)[a["name"]] {
			free = append(free, a["name"])
		}
	}
	return free
}

func freeAgent(a map[string]string, now int64) bool {
	if a["state"] != string(models.AgentStateWaiting) ||
		a["status"] != string(models.AgentStatusAvailable) && a["status"] != string(models.AgentStatusAvailableOnDemand) {
		return false
	}
	n := func(k string) int64 { v, _ := strconv.ParseInt(a[k], 10, 64); return v }
	return n("ready_time") <= now && (n("last_bridge_end") == 0 || n("last_bridge_end")+n("wrap_up_time") <= now)
}

// phonesInUse are the extensions (ext@domain) with a call up.
func phonesInUse(channels string) (map[string]bool, bool) {
	var v struct {
		Rows []struct {
			Presence string `json:"presence_id"`
		} `json:"rows"`
	}
	if json.Unmarshal([]byte(channels), &v) != nil {
		return nil, false
	}
	in := map[string]bool{}
	for _, r := range v.Rows {
		in[r.Presence] = true
	}
	return in, true
}

// InOrder puts callbacks in the order they are made: the more urgent first,
// then who asked first.
func InOrder(list []models.QueueCallback) {
	sort.SliceStable(list, func(i, j int) bool {
		if a, b := models.PriorityLevel(list[i].Priority), models.PriorityLevel(list[j].Priority); a != b {
			return a > b
		}
		return list[i].RequestedAt.Before(list[j].RequestedAt)
	})
}

// SkillNow is the skill a callback still needs, 0 once they have waited so long
// that anyone will do.
func SkillNow(q *models.Queue, cb *models.QueueCallback, now time.Time) uint {
	if cb.SkillID == nil || q.SkillWait > 0 && now.Sub(cb.RequestedAt) >= time.Duration(q.SkillWait)*time.Second {
		return 0
	}
	return *cb.SkillID
}

// WithSkill are the agents with a skill, nil when the queue has none.
func WithSkill(queues []models.SwitchQueue, skill uint) map[string]bool {
	for _, q := range queues {
		if q.Skill == nil || q.Skill.ID != skill {
			continue
		}
		who := map[string]bool{}
		for _, t := range q.Tiers {
			if !q.SkipEmpty || t.Level == 0 {
				who[t.Agent] = true
			}
		}
		return who
	}
	return nil
}

// CountWaiting is how many callers wait in a queue for an agent. names are
// what it is called on the switch (models.SwitchQueueName), its own first.
// Those who hung up or are talking to one stay listed for a while.
func CountWaiting(s interface{ API(string) (string, error) }, names ...string) (int, bool) {
	return CountAhead(s, math.MinInt64, names...)
}

// CountAhead is CountWaiting of those with at least a score, which are
// answered before a caller who joins with it.
func CountAhead(s interface{ API(string) (string, error) }, score int64, names ...string) (int, bool) {
	n, now := 0, models.SwitchNow().Unix()
	for i, queue := range names {
		out, err := s.API("callcenter_config queue list members " + queue)
		if err != nil || strings.HasPrefix(strings.TrimSpace(out), "-") {
			if i == 0 {
				return 0, false
			}
			continue // a skill's, not on the switch yet
		}
		for _, m := range table(out) {
			if stillWaiting(m) && epoch(m, "base_score")+max(now-epoch(m, "joined_epoch"), 0) >= score {
				n++
			}
		}
	}
	return n, true
}

// table reads a mod_callcenter list: a line of column names, a line for each
// row, then "+OK" (which is all an empty list has).
func table(out string) []map[string]string {
	var cols []string
	var rows []map[string]string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		f := strings.Split(line, "|")
		switch {
		case len(f) < 2:
		case cols == nil:
			cols = f
		default:
			// Only a caller's name can have a "|" of its own.
			if at, extra := slices.Index(cols, "cid_name"), len(f)-len(cols); at >= 0 && extra > 0 {
				f = slices.Concat(f[:at], []string{strings.Join(f[at:at+extra+1], "|")}, f[at+extra+1:])
			}
			row := map[string]string{}
			for i := 0; i < len(f) && i < len(cols); i++ {
				row[cols[i]] = f[i]
			}
			rows = append(rows, row)
		}
	}
	return rows
}

// outcome is how a try ended.
type outcome struct {
	result    string
	final     bool // no point trying again
	fault     bool // the line, not the person called: another gateway may do
	answered  bool
	unplaced  bool // the call never left: it doesn't count as a try
	congested bool // refused for want of a line, ours or the carrier's
	noLine    bool // the tenant's own lines were all in use: tried again soon, and not a try
	unclear   bool // the switch didn't say; the call record will
}

var (
	gatewayNameRE = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	dialNumberRE  = regexp.MustCompile(`^\+?[0-9*#]+$`)
	extensionRE   = regexp.MustCompile(`^[0-9A-Za-z_.-]{1,32}$`)
	causeRE       = regexp.MustCompile(`^[A-Z][A-Z0-9_]+$`)
)

// call makes one try, over the route's gateways, and saves how it went.
func (w *Worker) call(q *models.Queue, tenant *models.Tenant, cb *models.QueueCallback) {
	log.WithFields(log.Fields{"callback_id": cb.ID, "tenant_id": cb.TenantID, "queue": q.Name, "number": cb.CallbackNumber,
		"attempt": cb.Attempts}).Info("Queue callback: calling")
	step := func(kind, label, detail string) {
		models.LogCallStep(w.DB, cb.TenantID, cb.CallUUID, kind, label, detail)
	}
	about := func() {
		step(models.StepQueue, "Calling back "+cb.CallbackNumber+" for "+models.DestinationLabel(w.DB, cb.TenantID, models.DestQueue, q.Extension),
			fmt.Sprintf("try %d of %d", cb.Attempts, cb.MaxAttempts))
	}

	if !strings.HasPrefix(cb.CallbackNumber, "+") {
		var ext models.Extension
		switch {
		case !extensionRE.MatchString(cb.CallbackNumber) ||
			w.DB.Where("tenant_id = ? AND extension = ? AND enabled = ?", cb.TenantID, cb.CallbackNumber, true).First(&ext).Error != nil:
			w.finish(q, cb, outcome{result: "No such extension, or it's turned off", final: true})
		case ext.DoNotDisturb:
			w.finish(q, cb, outcome{result: "On do not disturb"})
		default:
			about()
			w.finish(q, cb, w.dial(command(q, tenant, cb, q.Extension, "user/"+ext.Extension+"@"+tenant.Domain, nil)))
		}
		return
	}

	from := callerID(w.DB, q, cb.InboundNumber)
	pick, err := route(w.DB, q, cb.CallbackNumber)
	switch {
	case errors.Is(err, models.ErrNumberBlocked):
		models.CountCallBlock(w.DB, cb.TenantID, pick.Block.Ref(), w.now())
		w.finish(q, cb, outcome{result: "Stopped by a call block", final: true})
		return
	case errors.Is(err, models.ErrNoRoute):
		w.finish(q, cb, outcome{result: "No outbound route matches this number"})
		return
	case err != nil:
		w.finish(q, cb, outcome{result: "The queue isn't allowed to call this number", final: true})
		return
	case !dialNumberRE.MatchString(pick.Sent):
		w.finish(q, cb, outcome{result: "The route makes this number undiallable", final: true})
		return
	case from == "":
		w.finish(q, cb, outcome{result: "There is no number for the call to come from"})
		return
	}
	var o outcome
	for i, gw := range pick.Gateways {
		if !gatewayNameRE.MatchString(gw.GatewayName) {
			o = outcome{result: "The gateway's name can't be dialled", fault: true}
			continue
		}
		if i > 0 && !w.renew(cb) {
			return // it was written off meanwhile
		}
		about()
		o = w.dial(command(q, tenant, cb, from, gw.Leg(pick.Sent), []string{
			"callsign_route=" + varValue(pick.Route.Name), "callsign_gateway=" + gw.GatewayName,
			"callsign_route_dest=" + pick.Sent, "callsign_route_class=" + varValue(models.RouteOwnClass(pick.Route.TollAllow)),
			pick.CarrierVars(models.LineVars(w.DB, cb.TenantID, false), cb.TenantID, "")}))
		if o.noLine = o.congested && models.LinesFull(w.DB, w.Switch.API, cb.TenantID); o.noLine {
			break
		}
		if !o.fault {
			break
		}
	}
	w.finish(q, cb, o)
}

// renew gives a try's second gateway a call id of its own.
func (w *Worker) renew(cb *models.QueueCallback) bool {
	id := uuid.NewString()
	if w.DB.Model(&models.QueueCallback{}).Where("id = ? AND call_uuid = ? AND status = ?", cb.ID, cb.CallUUID, models.CallbackCalling).
		Updates(map[string]interface{}{"call_uuid": id, "unanswered": "", "next_at": w.now().Add(lostAfter)}).RowsAffected != 1 {
		return false
	}
	cb.CallUUID = id
	return true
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

// command is the originate for one try. The answered call comes back to the
// queue module, which puts it in the queue.
func command(q *models.Queue, tenant *models.Tenant, cb *models.QueueCallback, from, endpoint string, extra []string) string {
	name := tenant.Name
	if !strings.HasPrefix(cb.CallbackNumber, "+") {
		name = q.Name
	}
	vars := append([]string{
		"origination_uuid=" + cb.CallUUID,
		callrequest.IDVar + "=" + cb.CallUUID, // its call record comes back to Ended
		eslroute.VarName + "=" + eslroute.Queue,
		models.CallbackVar + "=" + cb.CallbackNumber,
		"domain_name=" + varValue(tenant.Domain),
		"ignore_early_media=true",
		fmt.Sprintf("originate_timeout=%d", ringSeconds),
		"origination_caller_id_name=" + varValue(name),
		"origination_caller_id_number=" + varValue(from),
	}, extra...)
	return fmt.Sprintf("originate {%s}%s '&socket(%s async full)'", strings.Join(vars, ","), endpoint, eslroute.Address())
}

func (w *Worker) dial(cmd string) outcome {
	if !w.Switch.IsConnected() {
		return outcome{unplaced: true}
	}
	return readReply(w.Switch.DialAPI(cmd, replyWithin))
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
		return outcome{answered: true}
	}
	cause := strings.TrimSpace(strings.TrimPrefix(body, "-ERR"))
	if cause == "EOF" || !causeRE.MatchString(cause) {
		log.WithField("reply", body).Warn("Queue callback: unclear reply to a call")
		return outcome{unclear: true}
	}
	return readCause(cause)
}

func readCause(cause string) outcome {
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
		return outcome{result: "The number isn't in service", final: true}
	}
	return outcome{result: "The call couldn't be placed (" + cause + ")", fault: true, congested: cause == models.LineCause}
}

// finish saves how a try ended, and plans the next one.
// noLineWait is how long to wait for one of the tenant's lines.
const noLineWait = 10 * time.Second

func (w *Worker) finish(q *models.Queue, cb *models.QueueCallback, o outcome) {
	now := w.now()
	switch {
	case o.unclear:
		// The phone may have rung, or be ringing still. Its call record
		// says, or else it is written off (Tick).
		return
	case o.answered:
		connect(w.DB, cb.CallUUID, now)
		return
	case o.noLine:
		w.update(cb, map[string]interface{}{"status": models.CallbackPending, "attempts": cb.Attempts - 1, "next_at": now.Add(noLineWait), "result": "Waiting for a free line"})
		return
	case o.unplaced:
		w.update(cb, map[string]interface{}{"status": models.CallbackPending, "attempts": cb.Attempts - 1, "next_at": nil, "result": ""})
		return
	case o.final || q == nil || cb.Attempts >= max(cb.MaxAttempts, 1):
		w.end(cb, models.CallbackFailed, o.result, now)
	default:
		w.update(cb, map[string]interface{}{"status": models.CallbackPending, "result": o.result,
			"next_at": now.Add(time.Duration(max(q.CallbackRetryDelay, 30)) * time.Second)})
	}
	log.WithFields(log.Fields{"callback_id": cb.ID, "attempt": cb.Attempts, "result": o.result}).Info("Queue callback: not reached")
}

// end closes a callback, unless something else moved it on first.
func (w *Worker) end(cb *models.QueueCallback, status, result string, now time.Time) {
	w.update(cb, final(status, result, now))
}

func (w *Worker) update(cb *models.QueueCallback, set map[string]interface{}) {
	if err := w.DB.Model(&models.QueueCallback{}).Where("id = ? AND status = ? AND COALESCE(call_uuid, '') = ?", cb.ID, cb.Status, cb.CallUUID).
		Updates(set).Error; err != nil {
		log.WithError(err).WithField("callback_id", cb.ID).Error("Queue callback: couldn't save how a call went")
	}
}
