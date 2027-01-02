package queue

import (
	"callsign/models"
	"callsign/services/esl"
	"callsign/services/esl/modules/callcontrol"
	"callsign/services/esl/route"
	"callsign/services/queuecallback"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fiorix/go-eventsocket/eventsocket"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

const (
	ServiceName = "queue"
)

// Service implements the call queue ESL module
type Service struct {
	*esl.BaseService
}

// New creates a new queue service
func New() *Service {
	return &Service{
		BaseService: esl.NewBaseService(ServiceName),
	}
}

// Init initializes the queue service
func (s *Service) Init(manager *esl.Manager) error {
	if err := s.BaseService.Init(manager); err != nil {
		return err
	}

	// Sync agents to FreeSWITCH on startup
	go s.syncAgentsToFreeSWITCH()

	log.Info("Queue service initialized")
	return nil
}

// syncAgentsToFreeSWITCH syncs all agents from DB to FreeSWITCH mod_callcenter
func (s *Service) syncAgentsToFreeSWITCH() {
	manager := s.Manager()
	if manager == nil || manager.Client == nil {
		return
	}

	db := manager.DB
	var agents []models.QueueAgent
	models.Here(db, "tenant_id").Find(&agents)
	domains := map[uint]string{}
	var tenants []models.Tenant
	db.Select("id", "domain").Find(&tenants)
	for _, t := range tenants {
		domains[t.ID] = t.Domain
	}

	var queues []models.Queue
	models.Here(db, "tenant_id").Preload("Agents").Where("enabled = ?", true).Find(&queues)
	timings := models.TimingsByAgent(queues)

	for _, agent := range agents {
		contact, ok := agent.LiveContact(domains[agent.TenantID])
		if !ok {
			log.Warnf("Queue: agent row %d (tenant %d) is named %q, not an extension of its tenant: left out of FreeSWITCH",
				agent.ID, agent.TenantID, agent.AgentName)
			continue
		}
		if agent.Contact != "" && agent.Contact != contact {
			log.Warnf("Queue: agent row %d (tenant %d) has contact %q: using %s instead",
				agent.ID, agent.TenantID, agent.Contact, contact)
		}
		// Add agent to FreeSWITCH
		cmd := fmt.Sprintf("callcenter_config agent add %s callback", agent.AgentName)
		manager.Client.API(cmd)

		// Set contact
		cmd = fmt.Sprintf("callcenter_config agent set contact %s %s", agent.AgentName, contact)
		manager.Client.API(cmd)

		// Set status
		cmd = fmt.Sprintf("callcenter_config agent set status %s '%s'", agent.AgentName, agent.LiveStatus())
		manager.Client.API(cmd)

		if t, ok := timings[agent.AgentName]; ok {
			for _, cmd := range t.Commands(agent.AgentName, nil) {
				manager.Client.API(cmd)
			}
		}
	}

	log.Infof("Synced %d queue agents to FreeSWITCH", len(agents))
}

// Handle processes incoming queue connections
func (s *Service) Handle(conn *esl.Call, ev *eventsocket.Event) {
	defer conn.Close()

	manager := s.Manager()
	if manager == nil {
		log.Error("Queue: manager not initialized")
		return
	}

	// The dispatcher has already sent "connect"; ev is its reply.
	call := ev
	uuid := ev.Get("Unique-Id")
	callerID := ev.Get("Caller-Caller-Id-Number")
	callerName := ev.Get("Caller-Caller-Id-Name")
	dest := ev.Get("Caller-Destination-Number")
	domain := ev.Get("Variable_domain_name")
	queueName := ev.Get("Variable_queue_name") // May be set in dialplan

	// If no queue name, use destination
	if queueName == "" {
		queueName = dest
	}

	logger := log.WithFields(log.Fields{
		"uuid":   uuid,
		"caller": callerID,
		"queue":  queueName,
		"domain": domain,
	})
	logger.Info("Queue: incoming call")

	// myevents and linger are set up by esl.NewCall.

	// Find queue in database
	db := manager.DB
	var tenant models.Tenant
	if err := db.Select("id").Where("domain = ?", domain).First(&tenant).Error; err != nil {
		logger.Warnf("Queue: unknown domain %q", domain)
		conn.Execute("hangup", "UNALLOCATED_NUMBER", false)
		return
	}
	if dest == route.QueueSurvey {
		s.surveyCall(conn, call, tenant.ID, domain, logger)
		return
	}
	if number := ev.Get("Variable_" + models.CallbackVar); number != "" {
		cb, queue, ok := queuecallback.Answered(db, tenant.ID, uuid)
		if !ok {
			logger.Warn("Queue: a callback was answered, but its request or queue is gone")
			conn.Execute("hangup", "NORMAL_CLEARING", false)
			return
		}
		s.handleCallback(conn, call, queue, cb, tenant.ID, domain, logger)
		return
	}
	var queue models.Queue
	if err := db.Where("tenant_id = ? AND (extension = ? OR name = ?) AND enabled = ?",
		tenant.ID, queueName, queueName, true).First(&queue).Error; err != nil {
		logger.Warnf("Queue not found: %s", queueName)
		conn.Execute("playback", "ivr/ivr-call_cannot_be_completed_as_dialed.wav", true)
		conn.Execute("hangup", "", false)
		return
	}

	// Set caller ID info. A name set on the way here has the number's prefix,
	// or is a colleague's.
	if ev.Get("Variable_effective_caller_id_name") == "" {
		conn.Execute("set", fmt.Sprintf("effective_caller_id_name=%s", callerName), true)
	}
	conn.Execute("set", "cc_export_vars=sip_h_Alert-Info", true) // agents' phones get the number's ring tone
	conn.Execute("set", fmt.Sprintf("effective_caller_id_number=%s", callerID), true)

	// Answer
	conn.Execute("answer", "", true)

	visit := models.QueueVisit{CallUUID: uuid, CallerNumber: callerID, CallerName: callerName}
	who := caller(db, tenant.ID, domain, call)
	line := s.inLine(&queue, who.Priority, who.Skill, domain, logger)
	// A caller sent here by another queue keeps the wait it gave them.
	had, _ := strconv.Atoi(call.Get("Variable_cc_base_score"))
	score := models.PriorityScore(who.Priority) + max(had, 0)%models.PriorityScore(models.PriorityHigh)
	if score > 0 || had > 0 {
		conn.Execute("set", fmt.Sprintf("cc_base_score=%d", score), true)
	}

	// ---------- Position Announcement ----------
	// Get queue stats to announce position before joining
	positionCount := s.ahead(line, domain, score)
	if positionCount >= 0 {
		pos := positionCount + 1 // This caller will be next after existing
		logger.Infof("Caller position in queue: %d", pos)

		// Set position as channel variable for later announcements
		conn.Execute("set", fmt.Sprintf("queue_position=%d", pos), true)

		if queue.AnnouncePosition {
			conn.Execute("playback", "ivr/ivr-you_are_number.wav", true)
			conn.Execute("say", fmt.Sprintf("en number pronounced %d", pos), true)
			conn.Execute("playback", "ivr/ivr-in_line.wav", true)
		}
	}

	// ---------- Message when joining ----------
	// In minutes, to the nearest; under half a minute isn't worth saying.
	waitMinutes := sync.OnceValue(func() int {
		return int(models.EstimatedQueueWait(db, tenant.ID, queue.Name, domain, time.Now()).Round(time.Minute).Minutes())
	})
	joinMessage := sync.OnceFunc(func() {
		if queue.JoinSound == "" {
			return
		}
		if f := manager.Sound(conn, tenant.ID, queue.JoinSound, func(name string) string {
			switch name {
			case "queue_position":
				if positionCount >= 0 {
					return strconv.Itoa(positionCount + 1)
				}
			case "queue_wait":
				if n := waitMinutes(); n > 0 {
					return strconv.Itoa(n)
				}
			case "queue_name":
				return queue.Name
			case "caller_id", "caller_id_number":
				return callerID
			case "caller_name", "caller_id_name":
				return callerName
			}
			return ""
		}); f != "" {
			conn.Execute("playback", f, true)
		}
	})

	if over, agent := s.ringLastAgent(conn, call, &queue, &visit, tenant.ID, domain, joinMessage, who, line, logger); over {
		if agent != "" {
			s.survey(conn, &queue, uuid, queuecallback.Target(db, tenant.ID, who), agent, logger)
		}
		return
	}
	joinMessage()

	// ---------- Estimated Wait Time ----------
	if queue.AnnounceWaitTime {
		if minutes := waitMinutes(); minutes > 0 {
			conn.Execute("playback", "ivr/ivr-estimated_hold_time.wav", true)
			conn.Execute("say", fmt.Sprintf("en number pronounced %d", minutes), true)
			unit := "time/minutes.wav"
			if minutes == 1 {
				unit = "time/minute.wav"
			}
			conn.Execute("playback", unit, true)
		}
	}

	// Play initial announcement if configured
	if queue.AnnounceSound != "" {
		conn.Execute("playback", queue.AnnounceSound, true)
	}

	// ---------- Callback Offer ----------
	if queue.CallbackEnabled && positionCount >= queue.CallbackThreshold {
		if err := queuecallback.Allowed(db, &queue, queuecallback.Target(db, tenant.ID, who), who.Inbound); err != nil {
			logger.WithError(err).Info("Queue: no callback offered")
		} else if s.offerCallback(conn, &queue, who, logger) {
			return // they'll be called back
		}
		// Caller declined or timed out — continue to queue
	}

	if agent := s.join(conn, call, &queue, tenant.ID, visit, domain, line, logger); agent != "" {
		queuecallback.Served(db, &queue, who)
	}
}

// place is where a caller waits: what the queue is on the switch, which of
// those is theirs, and why, for the call's journey.
type place struct {
	queues []models.SwitchQueue // the queue itself first
	mine   models.SwitchQueue
	why    string
}

// inLine finds where a caller with a priority and a skill they need waits.
func (s *Service) inLine(queue *models.Queue, priority string, skill *uint, domain string, logger *log.Entry) place {
	db := s.Manager().DB
	queues, err := models.LoadSwitchQueues(db, queue, domain)
	if err != nil {
		logger.WithError(err).Error("Queue: couldn't read the queue's skills")
		queues = []models.SwitchQueue{{Name: queue.Name}}
	}
	p := place{queues: queues, mine: queues[0]}
	var why []string
	if models.PriorityLevel(priority) > 0 {
		why = append(why, priority+" priority")
	}
	if skill != nil {
		name := ""
		for _, q := range queues {
			if q.Skill != nil && q.Skill.ID == *skill {
				p.mine, name = q, "needs "+q.Skill.Name
			}
		}
		if name == "" {
			var wanted models.QueueSkill
			if db.Where("id = ? AND tenant_id = ?", *skill, queue.TenantID).Limit(1).Find(&wanted); wanted.ID != 0 {
				name = "needs " + wanted.Name + ", which no agent here has"
			}
		}
		if name != "" {
			why = append(why, name)
		}
	}
	p.why = strings.Join(why, ", ")
	return p
}

// plain makes text from a caller safe in an application's arguments, where
// FreeSWITCH fills in ${variables} and runs ${commands()}.
var plain = strings.NewReplacer("$", "", "{", "", "}", "", "\r", "", "\n", "")

// handleCallback puts someone who answered their callback in the queue,
// ahead of everyone who came after they asked.
func (s *Service) handleCallback(conn *esl.Call, call *eventsocket.Event, queue *models.Queue, cb *models.QueueCallback, tenantID uint, domain string, logger *log.Entry) {
	db := s.Manager().DB
	logger.WithField("callback_id", cb.ID).Info("Queue: callback answered")
	// The agent's phone shows who they're talking to, not the number the
	// call was made from.
	conn.Execute("set", "caller_id_number="+plain.Replace(cb.CallerNumber), true)
	conn.Execute("set", "caller_id_name="+plain.Replace(cb.CallerName), true)
	conn.Execute("set", fmt.Sprintf("cc_base_score=%d", models.PriorityScore(cb.Priority)+max(int(time.Since(cb.RequestedAt).Seconds()), 0)), true)
	var skill *uint
	if id := queuecallback.SkillNow(queue, cb, time.Now()); id != 0 {
		skill = &id
	}
	line := s.inLine(queue, cb.Priority, skill, domain, logger)
	conn.Execute("sleep", "500", true) // time to say hello
	conn.Execute("playback", "ivr/ivr-hold_connect_call.wav", true)
	visit := models.QueueVisit{CallUUID: cb.CallUUID, CallerNumber: cb.CallerNumber, CallerName: cb.CallerName, Callback: true}
	if agent := s.join(conn, call, queue, tenantID, visit, domain, line, logger); agent != "" {
		queuecallback.Finish(db, cb.CallUUID, true, "Spoke to agent "+agent)
		return
	}
	queuecallback.Finish(db, cb.CallUUID, false, "They answered, but no agent did before the call left the queue")
}

// join puts the caller in the queue until they leave it: answered by an
// agent, sent to the queue's exit destination, or gone. It returns the agent
// who answered, or "".
func (s *Service) join(conn *esl.Call, call *eventsocket.Event, queue *models.Queue, tenantID uint, visit models.QueueVisit, domain string, line place, logger *log.Entry) (answeredBy string) {
	manager := s.Manager()
	db := manager.DB
	uuid := visit.CallUUID
	ccQueue := models.SwitchQueueName(line.mine.Name, domain)

	rangFirst := visit.ID != 0
	logger.Infof("Joining caller to queue: %s", ccQueue)
	qstep := func(kind, label, detail string) { models.LogCallStep(db, tenantID, uuid, kind, label, detail) }
	if !rangFirst {
		qstep(models.StepQueue, models.DestinationLabel(db, tenantID, models.DestQueue, queue.Extension), line.why)
	}

	// ---------- Periodic Position Announcements ----------
	// Set up periodic announcement if configured
	if queue.AnnouncePosition && queue.AnnounceFrequency > 0 {
		conn.Execute("set", fmt.Sprintf(
			"cc_queue_announce_position=%d", queue.AnnounceFrequency), true)
	}

	callcontrol.RecordQueueCall(conn, manager, tenantID, domain, queue.Extension, call)

	// Join the queue; returns when the caller leaves it (answered by an
	// agent and the call ended, timed out, or hung up).
	if visit.ID == 0 {
		s.startVisit(conn, call, &visit, tenantID, queue.ID)
	}
	if line.mine.Skill != nil {
		conn.Execute("unset", "cc_cause", true)
	}
	if queue.SurveyOn {
		// callcenter below is done as soon as an agent answers, and the call is
		// over when they hang up. This has it come back (surveyCall).
		conn.Execute("set", fmt.Sprintf("%s=%d", surveyVar, queue.ID), true)
		conn.Execute("set", "transfer_after_bridge="+route.QueueSurvey+":XML:"+domain, true)
	}
	ev, err := conn.Execute("callcenter", ccQueue, true)
	if line.mine.Skill != nil && err == nil && ev.Get("Variable_cc_cause") == "" && !conn.HungUp() {
		// The switch doesn't have the skill's queue yet.
		logger.Warnf("Queue: %s isn't on the switch, joining the queue itself", ccQueue)
		ev, err = conn.Execute("callcenter", models.SwitchQueueName(queue.Name, domain), true)
	}
	result := ""
	if ev != nil {
		// cc_cause: Answered, Cancel or Timeout; cc_cancel_reason says why.
		result = ev.Get("Variable_cc_cause")
		if r := ev.Get("Variable_cc_cancel_reason"); r != "" {
			result += "/" + r
		}
	}
	logger.WithFields(log.Fields{"result": result, "err": err}).Info("Queue: caller left queue")
	if ev != nil {
		// mod_callcenter writes cc_cause in lower case ("answered",
		// "cancel"); compare without case.
		switch strings.ToLower(ev.Get("Variable_cc_cause")) {
		case "answered":
			// cc_agent is often set just after the app reports the answer.
			agent := ev.Get("Variable_cc_agent")
			for i := 0; agent == "" && i < 10; i++ {
				out, err := manager.API("uuid_getvar " + uuid + " cc_agent")
				if out = strings.TrimSpace(out); err == nil && out != "" && out != "_undef_" && !strings.HasPrefix(out, "-ERR") {
					agent = out
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			if agent = switchAgent(agent); agent == "" {
				answeredBy = "unknown"
			} else {
				answeredBy = agent
				qstep(models.StepAnswered, "Answered by agent "+agent, "")
			}
		case "cancel":
			switch r := ev.Get("Variable_cc_cancel_reason"); r {
			case "TIMEOUT":
				qstep(models.StepNoAnswer, "Waited the queue's maximum time", "")
			case "NO_AGENT_TIMEOUT":
				qstep(models.StepNoAnswer, "No agents available", "")
			case "BREAK_OUT", "EXIT_WITH_KEY":
				qstep(models.StepKey, "Caller left the queue", "")
			}
		}
	}

	if queue.SurveyOn && answeredBy == "" {
		conn.Execute("unset", "transfer_after_bridge", true)
	}

	end := visitEnd(ev, answeredBy)
	if at := int(visit.JoinedAt.Unix()); rangFirst && end.Joined > at {
		end.Joined = at // the wait began when the last agent rang
	}
	models.FinishQueueVisit(db, visit.ID, end)

	// The caller waited too long (max_wait_time) or there were no agents
	// (max_wait_time_with_no_agent): send them to the queue's exit
	// destination. Answered calls, hangups and break-outs end here.
	if err != nil || ev == nil {
		return answeredBy
	}
	reason := ev.Get("Variable_cc_cancel_reason")
	if reason != "TIMEOUT" && reason != "NO_AGENT_TIMEOUT" {
		return answeredBy
	}
	app, data := exitAction(db, tenantID, domain, queue.ExitAction, queue.ExitDestination)
	logger.Infof("Queue: %s, exit to %s %s", reason, app, data)
	if app == "transfer" {
		qstep(models.StepTransfer, "Sent to "+models.DestinationLabel(db, tenantID, queue.ExitAction, queue.ExitDestination), "the queue's exit destination")
		conn.HandOff(app, data)
		return answeredBy
	}
	conn.Execute(app, data, false)
	return answeredBy
}

// startVisit records that the caller has come to the queue, and how their
// time in the one before it ended.
func (s *Service) startVisit(conn *esl.Call, call *eventsocket.Event, visit *models.QueueVisit, tenantID, queueID uint) {
	visit.TenantID, visit.QueueID, visit.JoinedAt = tenantID, queueID, time.Now()
	// An extension that rang before they came here isn't who answers.
	conn.Execute("unset", "dialed_user", true)
	conn.Execute("unset", models.QueueSinceVar, true)
	before := visitEnd(call, switchAgent(call.Get("Variable_cc_agent")))
	if last := call.Get("Variable_" + models.LastAgentVar); last != "" {
		// Rung ahead of that queue: mod_callcenter doesn't know they answered.
		if before.Answered < before.Joined && call.Get("Variable_dialed_user") != "" {
			before.Answered, before.Agent = before.Joined, last
		}
		conn.Execute("unset", models.LastAgentVar, true)
	} else if before.Answered > 0 {
		// Set when that agent's side ends, just after the call gets here.
		if out, err := s.Manager().API("uuid_getvar " + visit.CallUUID + " cc_queue_terminated_epoch"); err == nil {
			before.Terminated, _ = strconv.Atoi(strings.TrimSpace(out))
		}
	}
	visit.ID = models.StartQueueVisit(s.Manager().DB, *visit, before)
}

// ringLastAgent rings the agent an outside caller last dealt with, if they
// are ready for a call, before the caller joins the queue. It returns true
// when the call is over. visit is started if anyone rang.
func (s *Service) ringLastAgent(conn *esl.Call, call *eventsocket.Event, queue *models.Queue, visit *models.QueueVisit, tenantID uint, domain string,
	joinMessage func(), who queuecallback.Caller, line place, logger *log.Entry) (over bool, answeredBy string) {
	if queue.ReturnHours <= 0 || who.Inbound == "" {
		return false, ""
	}
	manager := s.Manager()
	ccQueue := models.SwitchQueueName(queue.Name, domain)
	inUse, err := queuecallback.PhonesInUse(manager)
	if err != nil {
		logger.WithError(err).Warn("Queue: couldn't see which agents are free")
		return false, ""
	}
	_, agents, err := queuecallback.Look(manager, line.queues[:1], domain, inUse, time.Now())
	if err != nil {
		logger.WithError(err).Warn("Queue: couldn't see which agents are free")
		return false, ""
	}
	var able map[string]bool // nil is everyone
	if line.mine.Skill != nil {
		able = queuecallback.WithSkill(line.queues, line.mine.Skill.ID)
	}
	ready := []string{}
	for _, a := range agents {
		if a.State == queuecallback.AgentReady && (able == nil || able[a.Name]) {
			ready = append(ready, switchAgent(a.Name))
		}
	}
	set := func(name, value string) { conn.Execute("set", name+"="+value, true) }
	res := callcontrol.RingLast(conn, manager, call, callcontrol.Returning{ReturningCallers: queue.ReturningCallers, Among: ready, Keep: queue.SurveyOn,
		Before: func(ext string) {
			s.startVisit(conn, call, visit, tenantID, queue.ID)
			models.LogCallStep(s.Manager().DB, tenantID, visit.CallUUID, models.StepQueue, models.DestinationLabel(s.Manager().DB, tenantID, models.DestQueue, queue.Extension), line.why)
			// What mod_callcenter would set, for the call record.
			for _, v := range []string{"cc_queue_answered_epoch", "cc_queue_terminated_epoch", "cc_queue_canceled_epoch", "cc_cancel_reason"} {
				conn.Execute("unset", v, true)
			}
			set("cc_queue", ccQueue)
			set("cc_agent", ext+"@"+domain)
			set("cc_queue_joined_epoch", strconv.FormatInt(visit.JoinedAt.Unix(), 10))
			set(models.QueueSinceVar, strconv.FormatInt(visit.JoinedAt.Unix(), 10))
			set(models.LastAgentVar, ext)
			joinMessage()
		},
		Record: func() { callcontrol.RecordQueueCall(conn, manager, tenantID, domain, queue.Extension, call) },
	})
	if res.Ext == "" {
		return false, ""
	}
	if res.Answered {
		answeredBy = res.Ext
		queuecallback.Served(manager.DB, queue, who)
		if queue.SurveyOn && !conn.HungUp() {
			// The talk ends here, not when the survey does.
			set("cc_queue_terminated_epoch", strconv.FormatInt(time.Now().Unix(), 10))
		}
	}
	if res.Over {
		return true, answeredBy // the call record closes the visit
	}
	conn.Execute("unset", models.LastAgentVar, true)
	conn.Execute("unset", "cc_agent", true)
	// Their place in line counts from when they came.
	set("cc_base_score", strconv.Itoa(models.PriorityScore(who.Priority)+int(time.Since(visit.JoinedAt).Seconds())))
	return false, ""
}

// switchAgent is the extension in FreeSWITCH's name for an agent, "1001@domain".
func switchAgent(name string) string {
	if n, err := url.QueryUnescape(name); err == nil {
		name = n
	}
	name, _, _ = strings.Cut(name, "@")
	return name
}

// visitEnd is how a visit ended, from the variables when the caller left the
// queue.
func visitEnd(ev *eventsocket.Event, agent string) models.QueueVisitEnd {
	epoch := func(name string) int {
		n, _ := strconv.Atoi(ev.Get("Variable_cc_queue_" + name + "_epoch"))
		return n
	}
	if agent == "unknown" {
		agent = "" // the call record will have it
	}
	return models.QueueVisitEnd{Reason: ev.Get("Variable_cc_cancel_reason"), Agent: agent,
		Joined: epoch("joined"), Answered: epoch("answered"), Terminated: epoch("terminated"), Ended: epoch("canceled")}
}

var dialable = regexp.MustCompile(`^[0-9*#+]+$`)

// exitAction turns a queue's exit destination into a dialplan application,
// the same way the dialplan routes destinations: entities by id or
// extension within the tenant, voicemail through the deposit extension.
func exitAction(db *gorm.DB, tenantID uint, domain, destType, value string) (string, string) {
	value = strings.TrimSpace(value)
	transfer := func(ext string) (string, string) { return "transfer", ext + " XML " + domain }
	switch destType {
	case "", models.DestHangup:
		return "hangup", "NORMAL_CLEARING"
	case models.DestVoicemail:
		if value != "" {
			return transfer(route.VoicemailDepositExtension(value))
		}
	case models.DestExternal:
		if dialable.MatchString(value) {
			return transfer(value)
		}
	default:
		if ext, ok := models.ResolveDestinationExtension(db, tenantID, destType, value); ok {
			return transfer(ext)
		}
		if destType == models.DestExtension && dialable.MatchString(value) {
			return transfer(value)
		}
	}
	log.Warnf("Queue exit destination %s %q not found in %s", destType, value, domain)
	return "hangup", "NORMAL_CLEARING"
}

// offerCallback offers to ring the caller back and saves the request if they
// want it. It returns true when they did, and have been told so and hung up.
func (s *Service) offerCallback(conn *esl.Call, queue *models.Queue, caller queuecallback.Caller, logger *log.Entry) bool {
	// "If you would like us to call you back, press" "one". Anything else, or
	// nothing, keeps them waiting.
	ev, err := conn.Execute("play_and_get_digits",
		"1 1 1 5000 # file_string://ivr/ivr-if_you_would_like_us_to_call_back.wav!digits/1.wav silence_stream://250 callback_choice \\d 5000", true)
	if err != nil {
		return false
	}

	choice := strings.TrimSpace(ev.Get("Variable_callback_choice"))
	if choice != "1" {
		return false
	}

	if err := queuecallback.Request(s.Manager().DB, queue, caller, time.Now()); err != nil {
		// Don't promise a call nobody will make: they keep waiting.
		logger.WithError(err).Error("Queue: couldn't save a callback request")
		return false
	}
	logger.Info("Queue: caller accepted callback")

	// "We will return your call at this number as soon as possible."
	conn.Execute("playback", "ivr/ivr-we_will_return_your_call_at_this_number.wav", true)
	conn.Execute("sleep", "500", true)
	conn.Execute("hangup", "NORMAL_CLEARING", false)
	return true
}

// caller is who is calling the queue, for ringing them back: the extension
// their phone signed in as, or an outside caller's number.
func caller(db *gorm.DB, tenantID uint, domain string, ev *eventsocket.Event) queuecallback.Caller {
	c := queuecallback.Caller{Number: ev.Get("Caller-Caller-Id-Number"), Name: ev.Get("Caller-Caller-Id-Name"),
		Inbound: ev.Get("Variable_inbound_number"), Priority: ev.Get("Variable_" + models.PriorityVar)}
	if id, err := strconv.ParseUint(ev.Get("Variable_"+models.SkillVar), 10, 32); err == nil && id > 0 {
		skill := uint(id)
		c.Skill = &skill
	}
	if realm := ev.Get("Variable_sip_auth_realm"); realm == "" || strings.EqualFold(realm, domain) {
		c.Extension = models.AuthenticatedExtension(db, tenantID, ev.Get("Variable_sip_auth_username"))
	}
	return c
}

// ahead is how many callers are answered before one who joins with a score,
// -1 if unknown.
func (s *Service) ahead(line place, domain string, score int) int {
	manager := s.Manager()
	if manager == nil || manager.Client == nil {
		return -1
	}
	names := make([]string, len(line.queues))
	for i, q := range line.queues {
		names[i] = models.SwitchQueueName(q.Name, domain)
	}
	if n, ok := queuecallback.CountAhead(manager, int64(score), names...); ok {
		return n
	}
	return -1
}
