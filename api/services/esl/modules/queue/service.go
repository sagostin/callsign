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
	"strings"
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
	db.Find(&agents)
	domains := map[uint]string{}
	var tenants []models.Tenant
	db.Select("id", "domain").Find(&tenants)
	for _, t := range tenants {
		domains[t.ID] = t.Domain
	}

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

	// Set caller ID info
	conn.Execute("set", fmt.Sprintf("effective_caller_id_name=%s", callerName), true)
	conn.Execute("set", fmt.Sprintf("effective_caller_id_number=%s", callerID), true)

	// Answer
	conn.Execute("answer", "", true)

	// ---------- Position Announcement ----------
	// Get queue stats to announce position before joining
	positionCount := s.getWaitingCount(queue.Name, domain)
	if positionCount >= 0 {
		pos := positionCount + 1 // This caller will be next after existing
		logger.Infof("Caller position in queue: %d", pos)

		// Set position as channel variable for later announcements
		conn.Execute("set", fmt.Sprintf("queue_position=%d", pos), true)

		// Play position announcement
		conn.Execute("playback", "ivr/ivr-you_are_number.wav", true)
		conn.Execute("say", fmt.Sprintf("en number pronounced %d", pos), true)
		conn.Execute("playback", "ivr/ivr-in_line.wav", true)
	}

	// ---------- Estimated Wait Time ----------
	if queue.AnnounceWaitTime {
		// To the nearest minute; under half a minute isn't worth saying.
		wait := models.EstimatedQueueWait(db, tenant.ID, queue.Name, domain, time.Now())
		if minutes := int(wait.Round(time.Minute).Minutes()); minutes > 0 {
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
	who := caller(db, tenant.ID, domain, call)
	if queue.CallbackEnabled && positionCount >= queue.CallbackThreshold {
		if err := queuecallback.Allowed(db, &queue, queuecallback.Target(db, tenant.ID, who), who.Inbound); err != nil {
			logger.WithError(err).Info("Queue: no callback offered")
		} else if s.offerCallback(conn, &queue, who, logger) {
			return // they'll be called back
		}
		// Caller declined or timed out — continue to queue
	}

	if s.join(conn, call, &queue, tenant.ID, uuid, domain, logger) != "" {
		queuecallback.Served(db, &queue, who)
	}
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
	conn.Execute("set", fmt.Sprintf("cc_base_score=%d", max(int(time.Since(cb.RequestedAt).Seconds()), 0)), true)
	conn.Execute("sleep", "500", true) // time to say hello
	conn.Execute("playback", "ivr/ivr-hold_connect_call.wav", true)
	if agent := s.join(conn, call, queue, tenantID, cb.CallUUID, domain, logger); agent != "" {
		queuecallback.Finish(db, cb.CallUUID, true, "Spoke to agent "+agent)
		return
	}
	queuecallback.Finish(db, cb.CallUUID, false, "They answered, but no agent did before the call left the queue")
}

// join puts the caller in the queue until they leave it: answered by an
// agent, sent to the queue's exit destination, or gone. It returns the agent
// who answered, or "".
func (s *Service) join(conn *esl.Call, call *eventsocket.Event, queue *models.Queue, tenantID uint, uuid, domain string, logger *log.Entry) (answeredBy string) {
	manager := s.Manager()
	db := manager.DB
	ccQueue := models.SwitchQueueName(queue.Name, domain)

	logger.Infof("Joining caller to queue: %s", ccQueue)
	qstep := func(kind, label, detail string) { models.LogCallStep(db, tenantID, uuid, kind, label, detail) }
	qstep(models.StepQueue, models.DestinationLabel(db, tenantID, models.DestQueue, queue.Extension), "")

	// ---------- Periodic Position Announcements ----------
	// Set up periodic announcement if configured
	if queue.AnnouncePosition && queue.AnnounceFrequency > 0 {
		conn.Execute("set", fmt.Sprintf(
			"cc_queue_announce_position=%d", queue.AnnounceFrequency), true)
	}

	callcontrol.RecordQueueCall(conn, manager, tenantID, domain, queue.Extension, call)

	// Join the queue; returns when the caller leaves it (answered by an
	// agent and the call ended, timed out, or hung up).
	ev, err := conn.Execute("callcenter", ccQueue, true)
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
			if a, err := url.QueryUnescape(agent); err == nil {
				agent = a
			}
			if agent = strings.SplitN(agent, "@", 2)[0]; agent == "" {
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
			case "BREAK_OUT":
				qstep(models.StepKey, "Caller left the queue", "")
			}
		}
	}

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
		Inbound: ev.Get("Variable_inbound_number")}
	if realm := ev.Get("Variable_sip_auth_realm"); realm == "" || strings.EqualFold(realm, domain) {
		c.Extension = models.AuthenticatedExtension(db, tenantID, ev.Get("Variable_sip_auth_username"))
	}
	return c
}

// getWaitingCount returns number of callers waiting in queue, -1 if unknown
func (s *Service) getWaitingCount(queueName, domain string) int {
	manager := s.Manager()
	if manager == nil || manager.Client == nil {
		return -1
	}
	if n, ok := queuecallback.CountWaiting(manager, models.SwitchQueueName(queueName, domain)); ok {
		return n
	}
	return -1
}

// LoginAgent logs an agent in via ESL (used by feature code *90)
func (s *Service) LoginAgent(tenantID uint, extension string) error {
	manager := s.Manager()
	if manager == nil {
		return fmt.Errorf("manager not initialized")
	}

	db := manager.DB

	// Find agent by extension
	var agent models.QueueAgent
	if err := db.Where("tenant_id = ? AND contact LIKE ?", tenantID, "%"+extension+"%").
		First(&agent).Error; err != nil {
		return fmt.Errorf("agent not found for extension %s: %w", extension, err)
	}

	return s.SetAgentStatus(agent.ID, models.AgentStatusAvailable)
}

// LogoutAgent logs an agent out via ESL (used by feature code *91)
func (s *Service) LogoutAgent(tenantID uint, extension string) error {
	manager := s.Manager()
	if manager == nil {
		return fmt.Errorf("manager not initialized")
	}

	db := manager.DB

	var agent models.QueueAgent
	if err := db.Where("tenant_id = ? AND contact LIKE ?", tenantID, "%"+extension+"%").
		First(&agent).Error; err != nil {
		return fmt.Errorf("agent not found for extension %s: %w", extension, err)
	}

	return s.SetAgentStatus(agent.ID, models.AgentStatusLoggedOut)
}

// SetAgentStatus updates an agent's status in both DB and FreeSWITCH
func (s *Service) SetAgentStatus(agentID uint, status models.AgentStatus) error {
	manager := s.Manager()
	if manager == nil {
		return fmt.Errorf("manager not initialized")
	}

	db := manager.DB

	var agent models.QueueAgent
	if err := db.First(&agent, agentID).Error; err != nil {
		return fmt.Errorf("agent not found: %w", err)
	}

	// Every row for this agent (one per queue) shares mod_callcenter's
	// single status.
	if err := db.Model(&models.QueueAgent{}).
		Where("tenant_id = ? AND agent_name = ?", agent.TenantID, agent.AgentName).
		Update("status", status).Error; err != nil {
		return err
	}

	// Sync to FreeSWITCH
	if manager.Client != nil && manager.Client.IsConnected() {
		cmd := fmt.Sprintf("callcenter_config agent set status %s '%s'", agent.AgentName, status)
		manager.Client.API(cmd)
	}

	return nil
}

// GetQueueStats retrieves real-time queue statistics from FreeSWITCH
func (s *Service) GetQueueStats(queueName string) (*models.QueueStatistics, error) {
	manager := s.Manager()
	if manager == nil {
		return nil, fmt.Errorf("manager not initialized")
	}

	stats := &models.QueueStatistics{
		QueueName:   queueName,
		LastUpdated: time.Now(),
	}

	if manager.Client == nil || !manager.Client.IsConnected() {
		return stats, nil
	}

	// Get waiting members
	result, err := manager.Client.API(fmt.Sprintf("callcenter_config queue list members %s", queueName))
	if err == nil {
		lines := strings.Split(result, "\n")
		stats.WaitingCalls = len(lines) - 1
	}

	// Get agent counts
	result, err = manager.Client.API(fmt.Sprintf("callcenter_config queue %s count agents Available", queueName))
	if err == nil {
		fmt.Sscanf(strings.TrimSpace(result), "%d", &stats.AvailableAgents)
	}

	result, err = manager.Client.API(fmt.Sprintf("callcenter_config tier list agents %s", queueName))
	if err == nil {
		lines := strings.Split(result, "\n")
		stats.TotalAgents = len(lines) - 1
	}

	return stats, nil
}
