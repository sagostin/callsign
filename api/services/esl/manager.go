package esl

import (
	"callsign/config"
	"callsign/models"
	"callsign/services/email"
	"callsign/services/tts"
	"callsign/services/websocket"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fiorix/go-eventsocket/eventsocket"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// Manager manages the ESL client, servers, and session tracking
type Manager struct {
	Config    *config.Config
	DB        *gorm.DB
	Client    *Client
	Sessions  *SessionManager
	Processor *EventProcessor
	Modules   *ModuleRegistry
	WSHub     *websocket.Hub
	TTS       *tts.Service
	Email     *email.Service
	// OnEmergency is told when a call goes to an emergency number.
	OnEmergency func(tenantID uint, callID, number, from string, at time.Time)
	// OnOutsideLeg is told of each leg to a carrier as it starts, is
	// answered and ends (see outsidelegs.go). It is called in order.
	OnOutsideLeg func(OutsideLeg)
	// OnTrunkLeg is told how each call out on a trunk went: answered, or
	// ended with a cause and the carrier's SIP answer. It must not block.
	OnTrunkLeg func(trunk, number string, answered bool, cause, sip string)

	// liveMedia is whether FreeSWITCH has mod_ws_bridge loaded, checked on
	// each ESL connect (live transcription needs it).
	liveMedia atomic.Bool
	// connectHooks run after each connect, once the module check is done.
	connectHooks []func()
	checkedOnce  bool
	hooksMu      sync.Mutex

	running bool
	mu      sync.RWMutex
	// stop is closed by Stop to end background retries
	stop chan struct{}
}

// NewManager creates a new ESL manager
func NewManager(cfg *config.Config, db *gorm.DB) *Manager {
	return &Manager{
		Config:   cfg,
		DB:       db,
		Sessions: NewSessionManager(),
		Modules:  NewModuleRegistry(),
	}
}

// SetWSHub sets the WebSocket hub for real-time event broadcasting
func (m *Manager) SetWSHub(hub *websocket.Hub) {
	m.WSHub = hub
}

// SetEmailService sets the email service for notifications
func (m *Manager) SetEmailService(svc *email.Service) {
	m.Email = svc
}

// Start starts the ESL manager
func (m *Manager) Start() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.running {
		return fmt.Errorf("ESL manager already running")
	}

	// Inbound client. If FreeSWITCH is not reachable yet, the client keeps
	// retrying in the background; call handling (the outbound listener below)
	// starts regardless, so calls work as soon as FreeSWITCH comes up.
	m.Client = NewClient(
		m.Config.FreeSwitchHost,
		m.Config.FreeSwitchPort,
		m.Config.FreeSwitchPassword,
	)

	// Subscribe to events (plain names; CUSTOM subclasses use "name::sub")
	events := []string{
		"CHANNEL_CREATE",
		"CHANNEL_ANSWER",
		"CHANNEL_BRIDGE",
		"CHANNEL_UNBRIDGE",
		"CHANNEL_HANGUP_COMPLETE",
		"CHANNEL_STATE",
		"CHANNEL_PROGRESS",
		"CHANNEL_PROGRESS_MEDIA",
		"CHANNEL_HOLD",
		"CHANNEL_UNHOLD",
		"DTMF",
		"RECORD_START",
		"RECORD_STOP",
		"PLAYBACK_START",
		"PLAYBACK_STOP",
		"PRESENCE_PROBE",
		"PRESENCE_IN",
		"MESSAGE_WAITING",
		"MESSAGE_QUERY",
	}
	m.Client.SetSubscriptions(events...)
	m.Client.OnConnected(m.onConnected)

	if err := m.Client.Connect(); err != nil {
		log.Warnf("FreeSWITCH ESL not reachable yet, will keep retrying: %v", err)
	} else if err := m.Client.Subscribe(); err != nil {
		log.Warnf("ESL subscribe failed, will reconnect: %v", err)
		m.Client.dropConn()
	} else {
		m.Client.connected()
	}

	// Create event processor with default handlers
	m.Processor = NewEventProcessor(m.Client, m.Sessions)

	handlers := DefaultEventHandlers(m.Sessions)
	for eventName, handler := range handlers {
		m.Processor.On(eventName, handler)
	}
	// Phones ask for their mailbox state when they register or subscribe;
	// mod_voicemail would answer, CallSign's voicemail module isn't asked.
	m.Processor.On("MESSAGE_QUERY", func(ev *eventsocket.Event, _ *CallSession) {
		m.answerMessageQuery(ev.Get("Message-Account"))
	})

	// Live call events for the tenants' integrations.
	m.startCallEvents()
	m.startRecordingEvents()

	// Start processing events
	m.Client.StartEventLoop()
	m.Processor.Start()

	// Initialize and start all registered modules
	if err := m.Modules.InitAll(m); err != nil {
		m.Client.Close()
		return fmt.Errorf("failed to init ESL modules: %w", err)
	}
	m.stop = make(chan struct{})
	if err := m.Modules.StartAll(m.Config.ESLOutboundAddr); err != nil {
		// Keep the inbound client: reloads, status and the IP sentry still
		// work. Calls cannot be routed until the listener binds, so retry.
		log.Errorf("Outbound ESL listener failed (%v); calls cannot reach CallSign modules until it binds. Retrying in the background", err)
		go m.retryModules(m.stop)
	}

	m.running = true
	log.Info("ESL manager started")

	return nil
}

// RegisterModule registers an ESL service module. Call before Start().
func (m *Manager) RegisterModule(service Service) error {
	return m.Modules.Register(service)
}

// Stop stops the ESL manager
func (m *Manager) Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.running {
		return
	}

	if m.stop != nil {
		close(m.stop)
	}

	// Stop modules
	m.Modules.StopAll()

	// Close client
	if m.Client != nil {
		m.Client.Close()
	}

	m.running = false
	log.Info("ESL manager stopped")
}

// IsRunning returns whether the manager is running
func (m *Manager) IsRunning() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.running
}

// IsConnected returns whether the ESL client is connected
func (m *Manager) IsConnected() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.Client != nil && m.Client.IsConnected()
}

// API sends an API command to FreeSWITCH and returns the result
func (m *Manager) API(command string) (string, error) {
	m.mu.RLock()
	client := m.Client
	m.mu.RUnlock()

	if client == nil {
		return "", fmt.Errorf("not connected")
	}
	return client.API(command)
}

// BgAPI sends a background API command to FreeSWITCH and returns the job UUID.
// Use this for long-running commands (e.g. sofia profile restart) that may
// block or disrupt the ESL connection if run synchronously.
func (m *Manager) BgAPI(command string) (string, error) {
	m.mu.RLock()
	client := m.Client
	m.mu.RUnlock()

	if client == nil {
		return "", fmt.Errorf("not connected")
	}
	return client.BgAPI(command)
}

// ReloadXML sends a reloadxml command to FreeSWITCH
// Call this after config changes that affect xml_curl-served data
func (m *Manager) ReloadXML() error {
	_, err := m.API("reloadxml")
	if err != nil {
		log.Warnf("Failed to reload XML: %v", err)
	} else {
		log.Info("FreeSWITCH XML reloaded")
	}
	return err
}

// SofiaRescan rescans a Sofia profile to pick up new gateways.
// Uses BgAPI to avoid blocking the ESL socket — rescan can take several seconds.
func (m *Manager) SofiaRescan(profileName string) error {
	cmd := fmt.Sprintf("sofia profile %s rescan", profileName)
	jobUUID, err := m.BgAPI(cmd)
	if err != nil {
		log.Warnf("Failed to rescan Sofia profile %s: %v", profileName, err)
	} else {
		log.Infof("Sofia profile %s rescan queued (job %s)", profileName, jobUUID)
	}
	return err
}

// SofiaRestart restarts a Sofia profile (for profile-level config changes).
// Uses BgAPI to avoid blocking the ESL socket — restart can take 10-30s
// and will disrupt the connection if run synchronously.
func (m *Manager) SofiaRestart(profileName string) error {
	cmd := fmt.Sprintf("sofia profile %s restart", profileName)
	jobUUID, err := m.BgAPI(cmd)
	if err != nil {
		log.Warnf("Failed to restart Sofia profile %s: %v", profileName, err)
	} else {
		log.Infof("Sofia profile %s restart queued (job %s)", profileName, jobUUID)
	}
	return err
}

// CallcenterReload reloads mod_callcenter configuration
func (m *Manager) CallcenterReload() error {
	_, err := m.API("reload mod_callcenter")
	if err != nil {
		log.Warnf("Failed to reload mod_callcenter: %v", err)
	} else {
		log.Info("mod_callcenter reloaded")
	}
	return err
}

// ReloadACL reloads the access control list configuration
func (m *Manager) ReloadACL() error {
	_, err := m.API("reloadacl")
	if err != nil {
		log.Warnf("Failed to reload ACL: %v", err)
	} else {
		log.Info("ACL reloaded")
	}
	return err
}

// FreeSwitchStatus returns the status of the FreeSWITCH connection and system info
func (m *Manager) FreeSwitchStatus() map[string]interface{} {
	status := map[string]interface{}{
		"esl_connected": m.IsConnected(),
		"esl_running":   m.IsRunning(),
		"active_calls":  m.GetActiveCalls(),
	}

	if m.IsConnected() {
		if result, err := m.API("status"); err == nil {
			status["freeswitch_status"] = result
		}
		if result, err := m.API("sofia status"); err == nil {
			status["sofia_status"] = result
		}
	}

	return status
}

// SubscribeEvents subscribes to additional FreeSWITCH events
func (m *Manager) SubscribeEvents(events ...string) error {
	m.mu.RLock()
	client := m.Client
	m.mu.RUnlock()

	if client == nil {
		return fmt.Errorf("not connected")
	}
	return client.Subscribe(events...)
}

// Events returns the client's event channel. It has a single reader, the
// event processor: to consume events, register with Processor.On instead,
// or the processor and your reader will each miss events.
func (m *Manager) Events() <-chan *eventsocket.Event {
	m.mu.RLock()
	client := m.Client
	m.mu.RUnlock()

	if client == nil {
		return nil
	}
	return client.Events()
}

// GetActiveCalls returns the number of active calls
func (m *Manager) GetActiveCalls() int {
	return m.Sessions.Count()
}

// NotifyCallEvent broadcasts a call event through the WebSocket hub
func (m *Manager) NotifyCallEvent(tenantID uint, event string, data map[string]interface{}) {
	if m.WSHub != nil {
		m.WSHub.NotifyCallEvent(tenantID, event, data)
	}
}

// ========== Presence / BLF / MWI Helpers ==========
// These methods send presence and MWI events to FreeSWITCH via the inbound ESL
// connection, allowing any module or API handler to update BLF lamp states and
// voicemail indicators without needing a direct reference to the blf package.

// SendPresenceEvent sends a PRESENCE_IN event to update a BLF lamp on phones.
// `on` controls whether the lamp is lit (confirmed) or off (terminated).
// `user` is the full presence identity (e.g., "dnd+1001@example.com").
// `proto` is the presence protocol (e.g., "sip", "dnd", "forward", "voicemail").
func (m *Manager) SendPresenceEvent(user, proto string, on bool) {
	m.mu.RLock()
	client := m.Client
	m.mu.RUnlock()

	if client == nil {
		return
	}

	answerState := "terminated"
	eventCount := "0"
	rpid := ""
	if on {
		answerState = "confirmed"
		eventCount = "1"
		rpid = "unknown"
	}

	event := fmt.Sprintf("sendevent PRESENCE_IN\n"+
		"proto: %s\n"+
		"event_type: presence\n"+
		"alt_event_type: dialog\n"+
		"Presence-Call-Direction: outbound\n"+
		"from: %s\n"+
		"login: %s\n"+
		"unique-id: %s\n"+
		"status: Active (1 waiting)\n"+
		"answer-state: %s\n"+
		"rpid: %s\n"+
		"event_count: %s\n\n",
		proto, user, user, fmt.Sprintf("%d", time.Now().UnixNano()),
		answerState, rpid, eventCount)

	client.Send(event)
}

// Lamp lights or clears a feature BLF lamp (see models.LampDND and the
// others) on every phone key watching it.
func (m *Manager) Lamp(kind, target, domain string, on bool) {
	if m == nil || target == "" || domain == "" {
		return
	}
	m.SendPresenceEvent(models.LampUser(kind, target, domain), kind, on)
}

// SendDNDPresence updates the BLF lamp for DND status on an extension.
func (m *Manager) SendDNDPresence(extension, domain string, enabled bool) {
	m.Lamp(models.LampDND, extension, domain, enabled)
}

// SendForwardPresence updates the BLF lamp for call forward status.
func (m *Manager) SendForwardPresence(extension, domain string, enabled bool) {
	m.Lamp(models.LampForward, extension, domain, enabled)
}

// CallFlowLamps updates a call flow's lamps: lit in any mode but the first.
func (m *Manager) CallFlowLamps(f *models.CallFlow, domain string) {
	for _, t := range models.CallFlowLampTargets(f) {
		m.Lamp(models.LampFlow, t, domain, f.CurrentState > 0)
	}
}

// SendMWI sends a Message Waiting Indicator event to FreeSWITCH.
// This causes phones to light their voicemail lamp / show envelope icon.
func (m *Manager) SendMWI(extension, domain string, newMsgs, savedMsgs int) {
	m.mu.RLock()
	client := m.Client
	m.mu.RUnlock()

	if client == nil {
		return
	}

	waiting := "no"
	if newMsgs > 0 {
		waiting = "yes"
	}

	event := fmt.Sprintf("sendevent MESSAGE_WAITING\n"+
		"MWI-Messages-Waiting: %s\n"+
		"MWI-Message-Account: sip:%s@%s\n"+
		"MWI-Voice-Message: %d/%d (0/0)\n\n",
		waiting, extension, domain, newMsgs, savedMsgs)

	client.Send(event)

	log.WithFields(log.Fields{
		"extension": extension,
		"new":       newMsgs,
		"saved":     savedMsgs,
	}).Debug("MWI sent via ESL Manager")
}

// retryModules keeps trying to start the outbound listener (for example
// while a previous process still holds the port) until it binds or the
// manager stops.
func (m *Manager) retryModules(stop <-chan struct{}) {
	delay := time.Second
	for {
		select {
		case <-stop:
			return
		case <-time.After(delay):
		}
		err := m.Modules.StartAll(m.Config.ESLOutboundAddr)
		if err == nil {
			log.Info("Outbound ESL listener recovered")
			return
		}
		log.WithError(err).Warn("Outbound ESL listener still failing")
		if delay < 30*time.Second {
			delay *= 2
		}
	}
}

// DialAPI runs one API command on a connection of its own, for commands
// that block for a long time (an originate waits for the far end to
// answer) and would otherwise hold up every other API call. The
// connection is closed when the command returns or timeout passes.
func (m *Manager) DialAPI(command string, timeout time.Duration) (string, error) {
	if err := CheckCommand("api " + command); err != nil {
		return "", err
	}
	m.mu.RLock()
	client := m.Client
	m.mu.RUnlock()
	if client == nil {
		return "", fmt.Errorf("not connected")
	}
	conn, err := eventsocket.Dial(fmt.Sprintf("%s:%d", client.Host, client.Port), client.Password)
	if err != nil {
		return "", fmt.Errorf("connecting to FreeSWITCH: %w", err)
	}
	type result struct {
		body string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		ev, err := conn.Send("api " + command)
		if err != nil {
			done <- result{err: err}
			return
		}
		done <- result{body: ev.Body}
	}()
	select {
	case r := <-done:
		conn.Close()
		return r.body, r.err
	case <-time.After(timeout):
		conn.Close()
		return "", fmt.Errorf("FreeSWITCH didn't answer within %s", timeout)
	}
}

// LiveMediaAvailable reports whether FreeSWITCH can stream call audio
// (mod_ws_bridge is loaded), as of the last ESL connect.
func (m *Manager) LiveMediaAvailable() bool {
	return m.liveMedia.Load()
}

// AddConnectHook runs fn after every ESL connect, once FreeSWITCH has been
// asked for mod_ws_bridge. If that has already happened, fn also runs now.
func (m *Manager) AddConnectHook(fn func()) {
	m.hooksMu.Lock()
	m.connectHooks = append(m.connectHooks, fn)
	now := m.checkedOnce
	m.hooksMu.Unlock()
	if now && m.Client != nil && m.Client.IsConnected() {
		go fn()
	}
}

// onConnected checks for mod_ws_bridge, then runs the connect hooks.
func (m *Manager) onConnected() {
	m.checkLiveMedia()
	m.hooksMu.Lock()
	m.checkedOnce = true
	hooks := append([]func(){}, m.connectHooks...)
	m.hooksMu.Unlock()
	for _, fn := range hooks {
		fn()
	}
}

// checkLiveMedia asks FreeSWITCH whether mod_ws_bridge is loaded.
func (m *Manager) checkLiveMedia() {
	out, err := m.Client.API("module_exists mod_ws_bridge")
	if err != nil {
		log.Warnf("Couldn't ask FreeSWITCH for mod_ws_bridge: %v", err)
		return
	}
	ok := moduleExists(out)
	if m.liveMedia.Swap(ok) != ok || !ok {
		if ok {
			log.Info("FreeSWITCH has mod_ws_bridge: live transcription can stream calls")
		} else {
			log.Info("FreeSWITCH has no mod_ws_bridge loaded: live transcription is unavailable")
		}
	}
}

// moduleExists reads module_exists's answer ("true" or "false").
func moduleExists(out string) bool {
	return strings.TrimSpace(out) == "true"
}
