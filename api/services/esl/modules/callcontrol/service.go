package callcontrol

import (
	"callsign/models"
	"callsign/services/esl"
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"time"

	"github.com/fiorix/go-eventsocket/eventsocket"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

const (
	ServiceName = "callcontrol"
)

// Service implements the general call control ESL module.
// Handles: direct extension calls, ring group routing, outbound routing.
type Service struct {
	*esl.BaseService
}

// New creates a new call control service
func New() *Service {
	return &Service{
		BaseService: esl.NewBaseService(ServiceName),
	}
}

// Init initializes the call control service
func (s *Service) Init(manager *esl.Manager) error {
	if err := s.BaseService.Init(manager); err != nil {
		return err
	}
	log.Info("Call control service initialized")
	return nil
}

// callContext holds all context for a call being handled
type callContext struct {
	conn       *esl.Call
	lastBridge string // result of the last bridge (see bridge)
	manager    *esl.Manager
	db         *gorm.DB
	uuid       string
	callerID   string
	callerName string
	// callerHidden: the caller withheld their number (*67, or a carrier's
	// privacy flag).
	callerHidden bool
	dest         string
	domain       string
	tenantID     uint
	logger       *log.Entry

	// For automatic recording (see recording.go).
	userName      string // authenticated caller (directory user), if any
	callDirection string // "inbound" for calls from an inbound number
	recordSession bool   // record_session=true set by the dialplan
	callerExt     *models.Extension
	callerLooked  bool

	// tollAllow is the call classes the authenticated caller may dial,
	// from the directory ("" = any; "none" = emergency only).
	tollAllow string

	// Caller IDs to present outside (from the directory; see
	// models.OutboundCallerIDOf and models.EmergencyCallerIDOf).
	outboundCID, emergencyCID models.CallerID
}

// Handle processes incoming call control connections
func (s *Service) Handle(conn *esl.Call, ev *eventsocket.Event) {
	defer conn.Close()

	manager := s.Manager()
	if manager == nil {
		log.Error("Callcontrol: manager not initialized")
		return
	}

	// The dispatcher has already sent "connect"; ev is its reply.
	uuid := ev.Get("Unique-Id")
	callerID := ev.Get("Caller-Caller-Id-Number")
	callerName := ev.Get("Caller-Caller-Id-Name")
	dest := ev.Get("Caller-Destination-Number")
	domain := ev.Get("Variable_domain_name")
	tenantIDStr := ev.Get("Variable_tenant_id")
	ringGroupUUID := ev.Get("Variable_ring_group_uuid")

	logger := log.WithFields(log.Fields{
		"uuid":        uuid,
		"caller":      callerID,
		"destination": dest,
		"domain":      domain,
	})
	logger.Info("Callcontrol: handling call")

	// myevents and linger are set up by esl.NewCall.

	ctx := &callContext{
		conn:         conn,
		manager:      manager,
		db:           manager.DB,
		uuid:         uuid,
		callerID:     callerID,
		callerName:   callerName,
		callerHidden: ev.Get("Caller-Privacy-Hide-Number") == "true",
		dest:         dest,
		domain:       domain,
		tenantID:     parseTenantID(tenantIDStr),
		logger:       logger,

		userName:      ev.Get("Variable_user_name"),
		callDirection: ev.Get("Variable_call_direction"),
		recordSession: ev.Get("Variable_record_session") == "true",
		tollAllow:     ev.Get("Variable_toll_allow"),
		outboundCID: models.CallerID{Name: ev.Get("Variable_outbound_caller_id_name"),
			Number: ev.Get("Variable_outbound_caller_id_number")},
		emergencyCID: models.CallerID{Name: ev.Get("Variable_emergency_caller_id_name"),
			Number: ev.Get("Variable_emergency_caller_id_number")},
	}

	// Broadcast ringing event via WebSocket
	manager.NotifyCallEvent(ctx.tenantID, "ringing", map[string]interface{}{
		"uuid":        uuid,
		"caller":      callerID,
		"destination": dest,
		"domain":      domain,
	})

	// Route: ring group takes priority, then extension, then outbound
	if ringGroupUUID != "" {
		s.handleRingGroupCall(ctx, ringGroupUUID)
		return
	}

	s.handleExtensionCall(ctx)
}

// ========== Extension Call Routing ==========

// handleExtensionCall routes a call to an internal extension with DND,
// forwarding, and voicemail fallback.
func (s *Service) handleExtensionCall(ctx *callContext) {
	var ext models.Extension
	err := ctx.db.
		Joins("JOIN tenants ON tenants.id = extensions.tenant_id").
		Where("tenants.domain = ? AND extensions.extension = ? AND extensions.enabled = ?",
			ctx.domain, ctx.dest, true).
		First(&ext).Error

	if err != nil {
		// Not an internal extension — try outbound routing
		s.handleOutboundCall(ctx)
		return
	}

	ctx.step(models.StepExtension, "Extension "+ctx.who(ext.Extension), "")

	// Call return (*69) dials whoever called last, even if DND sent them
	// elsewhere.
	if err := models.RecordLastCaller(ctx.db, ext.TenantID, ext.Extension, ctx.callerID, ctx.callerName, ctx.callerHidden); err != nil {
		ctx.logger.Warnf("Last caller not recorded: %v", err)
	}

	// Call rules: the extension's own, then its settings, then its
	// profile's, then the default (see models/call_rules.go).
	er := s.loadRules(ctx, &ext)
	own, prof := er.rules.Own, er.rules.Profile
	const ownRule, profileRule = "this extension's rule", "its profile's rule"

	// --- DND ---
	if ext.DoNotDisturb {
		ctx.logger.Info("DND active")
		ctx.step(models.StepDND, "Do not disturb is on", "")
		if done, _ := s.applyRule(ctx, er, own, models.RuleUnavailable, ownRule); done {
			return
		}
		if done, _ := s.applyRule(ctx, er, prof, models.RuleUnavailable, profileRule); done {
			return
		}
		if ext.VoicemailEnabled && vmModuleOn(ctx, ext.TenantID) {
			ctx.conn.Execute("answer", "", true)
			s.toVoicemail(ctx, ctx.dest)
		} else {
			ctx.step(models.StepBlocked, "Caller hears busy", "do not disturb")
			ctx.conn.Execute("respond", "486 Busy Here", false)
		}
		return
	}

	// Record a call to this extension wherever it rings (forwarded,
	// follow-me or the extension itself). Forwarding targets may start a
	// recording of their own in forwardTo.
	s.recordIfNeeded(ctx, &ext, ctx.dest)

	// --- Any call: own rules, forward all, follow me, profile rules ---
	dialString := fmt.Sprintf("user/%s@%s", ctx.dest, ctx.domain)
	done, devices := s.applyRule(ctx, er, own, models.RuleAnyCall, ownRule)
	if done {
		return
	}
	if devices == "" {
		if ext.ForwardAllEnabled && ext.ForwardAllDestination != "" {
			ctx.logger.Infof("Forward all to %s", ext.ForwardAllDestination)
			ctx.step(models.StepForward, "Forwarded to "+ctx.who(ext.ForwardAllDestination), "forward all calls")
			if s.forwardTo(ctx, &ext, ext.ForwardAllDestination, 0, 1) {
				return
			}
		}
		if ext.FollowMeEnabled && ext.FollowMeDestination != "" && s.followMeAllowed(ctx, &ext) {
			ctx.logger.Infof("Follow-me to %s", ext.FollowMeDestination)
			ctx.step(models.StepForward, "Follow me is on", "also rings "+ext.FollowMeDestination)
			s.handleFollowMe(ctx, &ext)
			return
		}
		if done, devices = s.applyRule(ctx, er, prof, models.RuleAnyCall, profileRule); done {
			return
		}
	}
	if devices != "" {
		dialString = devices
	}

	// --- Ring the extension ---
	ctx.conn.Execute("set", fmt.Sprintf("call_timeout=%d", models.RingTimeout(ctx.db, &ext)), true)
	ctx.conn.Execute("set", "hangup_after_bridge=true", true)
	ctx.conn.Execute("set", "continue_on_fail=true", true)
	ctx.conn.Execute("set", "ringback=${us-ring}", true)

	// Set diversion header for call routing visibility
	ctx.conn.Execute("set", fmt.Sprintf("sip_h_Diversion=<sip:%s@%s>", ctx.dest, ctx.domain), true)

	s.bridge(ctx, dialString)
	if ctx.conn.HungUp() {
		return
	}

	// --- What happened: own rules, the extension's forward, profile
	// rules, voicemail ---
	var event models.RuleEvent
	var fwdOn bool
	var fwdTo, why string
	switch s.getBridgeResult(ctx) {
	case "USER_BUSY":
		event, fwdOn, fwdTo, why = models.RuleOnPhone, ext.ForwardBusyEnabled, ext.ForwardBusyDestination, "when busy"
	case "NO_ANSWER", "ALLOTTED_TIMEOUT", "NO_USER_RESPONSE":
		event, fwdOn, fwdTo, why = models.RuleNoAnswer, ext.ForwardNoAnswerEnabled, ext.ForwardNoAnswerDestination, "on no answer"
	case "USER_NOT_REGISTERED", "SUBSCRIBER_ABSENT":
		event, fwdOn, fwdTo, why = models.RuleUnavailable, ext.ForwardUserNotRegisteredEnabled, ext.ForwardUserNotRegisteredDestination, "when the phone is offline"
	default:
		return // answered, picked up, or refused by the callee
	}
	if done, _ := s.applyRule(ctx, er, own, event, ownRule); done {
		return
	}
	if fwdOn && fwdTo != "" {
		ctx.logger.Infof("Forward %s to %s", why, fwdTo)
		ctx.step(models.StepForward, "Forwarded to "+ctx.who(fwdTo), why)
		if s.forwardTo(ctx, &ext, fwdTo, 0, 1) {
			return
		}
	}
	if done, _ := s.applyRule(ctx, er, prof, event, profileRule); done {
		return
	}
	// The extension's no-answer action: voicemail unless it says otherwise.
	if event == models.RuleNoAnswer {
		switch ext.NoAnswerAction {
		case "hangup":
			ctx.step(models.StepBlocked, "Call ended", "the extension's no-answer action")
			ctx.conn.Execute("hangup", "NO_ANSWER", false)
			return
		case "forward", "queue":
			if ext.NoAnswerForwardTo != "" {
				ctx.step(models.StepForward, "Sent to "+ctx.who(ext.NoAnswerForwardTo), "the extension's no-answer action")
				if s.forwardTo(ctx, &ext, ext.NoAnswerForwardTo, 0, 1) {
					return
				}
			}
		}
	}
	if ext.VoicemailEnabled && vmModuleOn(ctx, ext.TenantID) {
		ctx.conn.Execute("answer", "", true)
		s.toVoicemail(ctx, ctx.dest)
	}
}

// followMeAllowed checks a follow-me number outside the PBX against the
// extension's permissions.
func (s *Service) followMeAllowed(ctx *callContext, ext *models.Extension) bool {
	if !outsideNumber.MatchString(ext.FollowMeDestination) {
		return true
	}
	_, ok := s.outsideAllowed(ctx, ext, ext.FollowMeDestination)
	return ok
}

// ========== Ring Group Routing ==========

// handleRingGroupCall handles calls routed to ring groups with full feature support
func (s *Service) handleRingGroupCall(ctx *callContext, ringGroupUUID string) {
	var rg models.RingGroup
	if err := ctx.db.Where("uuid = ? AND enabled = ?", ringGroupUUID, true).
		Preload("Destinations", func(db *gorm.DB) *gorm.DB {
			return db.Order("priority ASC")
		}).
		First(&rg).Error; err != nil {
		ctx.logger.Errorf("Ring group %s not found: %v", ringGroupUUID, err)
		ctx.conn.Execute("hangup", "UNALLOCATED_NUMBER", false)
		return
	}

	ctx.logger = ctx.logger.WithField("ring_group", rg.Name)
	ctx.step(models.StepRingGroup, models.DestinationLabel(ctx.db, rg.TenantID, models.DestRingGroup, rg.Extension),
		strings.ReplaceAll(string(rg.Strategy), "_", " ")+" ring")

	// --- Ring group-level forwarding ---
	if rg.ForwardEnabled && rg.ForwardDestination != "" {
		ctx.logger.Infof("Ring group forwarded to %s", rg.ForwardDestination)
		ctx.step(models.StepForward, "Forwarded to "+ctx.who(rg.ForwardDestination), "ring group forwarding")
		ctx.conn.Execute("set", "call_timeout=30", true)
		s.recordIfNeeded(ctx, s.lookupExtension(ctx, rg.ForwardDestination), rg.ForwardDestination)
		s.bridge(ctx, fmt.Sprintf("user/%s@%s", rg.ForwardDestination, ctx.domain))
		return
	}

	if len(rg.Destinations) == 0 {
		ctx.logger.Warn("Ring group has no destinations")
		ctx.step(models.StepBlocked, "Ring group has no members", "")
		ctx.conn.Execute("hangup", "UNALLOCATED_NUMBER", false)
		return
	}

	// --- Caller ID prefix ---
	if rg.CallerIDNamePrefix != "" {
		ctx.conn.Execute("set", fmt.Sprintf("effective_caller_id_name=%s%s",
			rg.CallerIDNamePrefix, ctx.callerName), true)
	}
	if rg.CallerIDNumberPrefix != "" {
		ctx.conn.Execute("set", fmt.Sprintf("effective_caller_id_number=%s%s",
			rg.CallerIDNumberPrefix, ctx.callerID), true)
	}

	// --- Distinctive ring / Alert-Info ---
	if rg.AlertInfo != "" {
		ctx.conn.Execute("set", fmt.Sprintf("sip_h_Alert-Info=%s", rg.AlertInfo), true)
	}

	// --- Greeting playback ---
	if rg.GreetingPath != "" {
		ctx.conn.Execute("playback", rg.GreetingPath, true)
	}

	// --- Ringback tone ---
	ctx.conn.Execute("set", "hangup_after_bridge=true", true)
	ctx.conn.Execute("set", "continue_on_fail=true", true)
	if rg.RingbackTone != "" {
		ctx.conn.Execute("set", fmt.Sprintf("ringback=%s", rg.RingbackTone), true)
	} else {
		ctx.conn.Execute("set", "ringback=${us-ring}", true)
	}

	// --- Diversion header ---
	if rg.Extension != "" {
		ctx.conn.Execute("set", fmt.Sprintf("sip_h_Diversion=<sip:%s@%s>", rg.Extension, ctx.domain), true)
	}

	// --- Filter destinations: skip DND, check follow-me ---
	destinations := s.filterDestinations(ctx, &rg)
	if len(destinations) == 0 {
		ctx.logger.Warn("All destinations skipped (DND/unavailable)")
		ctx.step(models.StepNoAnswer, "Every member is on do not disturb", "")
		s.handleRingGroupTimeout(ctx, &rg)
		return
	}

	// --- Fire custom RING_GROUPS event ---
	s.fireRingGroupEvent(ctx, &rg, "ringing")

	// Members' own RecordInbound isn't known until one answers, so a ring
	// group records on the caller's setting or the inbound number's.
	s.recordIfNeeded(ctx, nil, rg.Extension)

	// --- Execute ring strategy ---
	connected := false
	switch rg.Strategy {
	case models.RingStrategySimultaneous:
		connected = s.ringSimultaneous(ctx, destinations, rg.RingTimeout)
	case models.RingStrategySequence:
		connected = s.ringSequence(ctx, destinations, rg.RingTimeout)
	case models.RingStrategyRandom:
		connected = s.ringRandom(ctx, destinations, rg.RingTimeout)
	case models.RingStrategyEnterprise:
		connected = s.ringEnterprise(ctx, destinations, rg.RingTimeout)
	case models.RingStrategyRollover:
		connected = s.ringRollover(ctx, destinations, rg.RingTimeout)
	case models.RingStrategyRoundRobin:
		connected = s.ringRoundRobin(ctx, destinations, rg.RingTimeout)
	default:
		connected = s.ringSimultaneous(ctx, destinations, rg.RingTimeout)
	}

	if !connected {
		// --- Missed call handling ---
		s.fireRingGroupEvent(ctx, &rg, "missed")
		if !ctx.conn.HungUp() {
			ctx.step(models.StepNoAnswer, "Nobody in the group answered", "")
		}

		if rg.MissedCallTracking {
			ctx.logger.Info("Ring group: missed call logged")

			record := models.MissedCallRecord{
				RingGroupID:    rg.ID,
				RingGroupUUID:  rg.UUID,
				TenantID:       rg.TenantID,
				CallerIDName:   ctx.callerName,
				CallerIDNumber: ctx.callerID,
				Destination:    rg.Extension,
			}

			if err := ctx.db.Create(&record).Error; err != nil {
				ctx.logger.WithError(err).Error("Failed to persist missed call record")
			}

			var tenant models.Tenant
			ctx.db.Select("settings").First(&tenant, rg.TenantID)
			if mailer := ctx.manager.Email.ForTenant(tenant.Settings); rg.MissedCallEmail != "" && mailer != nil {
				if err := mailer.SendMissedCallNotification(
					rg.MissedCallEmail,
					rg.Name,
					rg.Extension,
					ctx.callerID,
					ctx.callerName,
				); err != nil {
					ctx.logger.WithError(err).Error("Failed to send missed call notification email")
				} else {
					record.EmailSent = true
					record.EmailSentTo = rg.MissedCallEmail
					ctx.db.Save(&record)
				}
			}
		}

		// --- Timeout destination ---
		s.handleRingGroupTimeout(ctx, &rg)
	} else {
		s.fireRingGroupEvent(ctx, &rg, "answered")
	}
}

// filterDestinations checks each destination's DND status, optionally merges follow-me
func (s *Service) filterDestinations(ctx *callContext, rg *models.RingGroup) []models.RingGroupDestination {
	var filtered []models.RingGroupDestination

	for _, d := range rg.Destinations {
		if d.DestinationType != "extension" {
			// External destinations are always included
			filtered = append(filtered, d)
			continue
		}

		// Check if extension has DND enabled
		if rg.SkipBusyMembers {
			var ext struct {
				DoNotDisturb    bool
				FollowMeEnabled bool
				FollowMeDest    string
			}
			err := ctx.db.Table("extensions").
				Joins("JOIN tenants ON tenants.id = extensions.tenant_id").
				Where("tenants.domain = ? AND extensions.extension = ?", ctx.domain, d.Destination).
				Select("do_not_disturb, follow_me_enabled, follow_me_destination").
				First(&ext).Error

			if err == nil {
				if ext.DoNotDisturb {
					ctx.logger.Debugf("Skipping %s (DND)", d.Destination)
					continue
				}

				// Merge follow-me destinations if enabled
				if rg.FollowMeEnabled && ext.FollowMeEnabled && ext.FollowMeDest != "" {
					ctx.logger.Debugf("Merging follow-me for %s -> %s", d.Destination, ext.FollowMeDest)
					fmDest := models.RingGroupDestination{
						RingGroupID:     d.RingGroupID,
						DestinationType: "external",
						Destination:     ext.FollowMeDest,
						Delay:           d.Delay + 5, // Delay follow-me by 5s
						Timeout:         d.Timeout,
						Priority:        d.Priority + 1,
						PromptConfirm:   true, // Always confirm external
					}
					filtered = append(filtered, d, fmDest)
					continue
				}
			}
		}

		filtered = append(filtered, d)
	}

	return filtered
}

// ========== Ring Strategies ==========

// ringSimultaneous rings all destinations at once (comma-separated)
func (s *Service) ringSimultaneous(ctx *callContext, dests []models.RingGroupDestination, timeout int) bool {
	if timeout <= 0 {
		timeout = 30
	}

	var dialStrings []string
	for _, d := range dests {
		ds := s.buildDialString(d, ctx.domain)
		if ds != "" {
			dialStrings = append(dialStrings, ds)
		}
	}
	if len(dialStrings) == 0 {
		return false
	}

	ctx.conn.Execute("set", fmt.Sprintf("call_timeout=%d", timeout), true)
	s.bridge(ctx, strings.Join(dialStrings, ","))
	return s.getBridgeResult(ctx) == "SUCCESS"
}

// ringSequence rings destinations one after another
func (s *Service) ringSequence(ctx *callContext, dests []models.RingGroupDestination, defaultTimeout int) bool {
	for _, d := range dests {
		ds := s.buildDialString(d, ctx.domain)
		if ds == "" {
			continue
		}

		timeout := d.Timeout
		if timeout <= 0 {
			timeout = defaultTimeout
		}
		if timeout <= 0 {
			timeout = 30
		}

		if d.Delay > 0 {
			ctx.conn.Execute("sleep", fmt.Sprintf("%d", d.Delay*1000), true)
		}

		ctx.conn.Execute("set", fmt.Sprintf("call_timeout=%d", timeout), true)
		s.bridge(ctx, ds)

		cause := s.getBridgeResult(ctx)
		if cause == "" || cause == "SUCCESS" {
			return true
		}
	}
	return false
}

// ringRandom shuffles destinations and rings sequentially
func (s *Service) ringRandom(ctx *callContext, dests []models.RingGroupDestination, timeout int) bool {
	shuffled := make([]models.RingGroupDestination, len(dests))
	copy(shuffled, dests)
	rand.Shuffle(len(shuffled), func(i, j int) {
		shuffled[i], shuffled[j] = shuffled[j], shuffled[i]
	})
	return s.ringSequence(ctx, shuffled, timeout)
}

// ringEnterprise rings all simultaneously but with per-member delays
// Uses FreeSWITCH enterprise originate (:_: separator)
func (s *Service) ringEnterprise(ctx *callContext, dests []models.RingGroupDestination, timeout int) bool {
	if timeout <= 0 {
		timeout = 30
	}

	var legs []string
	for _, d := range dests {
		ds := s.buildDialString(d, ctx.domain)
		if ds == "" {
			continue
		}

		// Per-leg variables for enterprise originate
		legTimeout := d.Timeout
		if legTimeout <= 0 {
			legTimeout = timeout
		}
		legVars := fmt.Sprintf("[originate_timeout=%d", legTimeout)
		if d.Delay > 0 {
			legVars += fmt.Sprintf(",originate_delay_start=%d", d.Delay)
		}
		legVars += "]"

		legs = append(legs, legVars+ds)
	}
	if len(legs) == 0 {
		return false
	}

	// Enterprise: each leg gets its own originate thread
	ctx.conn.Execute("set", fmt.Sprintf("call_timeout=%d", timeout), true)
	s.bridge(ctx, strings.Join(legs, ":_:"))

	cause := s.getBridgeResult(ctx)
	return cause == "" || cause == "SUCCESS"
}

// ringRollover rings sequentially using pipe separator (no per-leg delay)
func (s *Service) ringRollover(ctx *callContext, dests []models.RingGroupDestination, timeout int) bool {
	if timeout <= 0 {
		timeout = 30
	}

	var dialStrings []string
	for _, d := range dests {
		ds := s.buildDialString(d, ctx.domain)
		if ds != "" {
			dialStrings = append(dialStrings, ds)
		}
	}
	if len(dialStrings) == 0 {
		return false
	}

	// Rollover: pipe-separated = try next leg when previous fails
	ctx.conn.Execute("set", fmt.Sprintf("call_timeout=%d", timeout), true)
	s.bridge(ctx, strings.Join(dialStrings, "|"))

	cause := s.getBridgeResult(ctx)
	return cause == "" || cause == "SUCCESS"
}

// ringRoundRobin distributes calls evenly across agents by rotating through the list.
// It shuffles destinations once per call to ensure fair distribution while maintaining
// a simple rotation-based approach.
func (s *Service) ringRoundRobin(ctx *callContext, dests []models.RingGroupDestination, timeout int) bool {
	if len(dests) == 0 {
		return false
	}
	// Rotate the list to distribute evenly across calls
	rotated := s.rotateDestinations(dests)
	return s.ringSequence(ctx, rotated, timeout)
}

// rotateDestinations rotates the destination list by one position to implement round-robin.
func (s *Service) rotateDestinations(dests []models.RingGroupDestination) []models.RingGroupDestination {
	if len(dests) <= 1 {
		return dests
	}
	rotated := make([]models.RingGroupDestination, len(dests))
	copy(rotated, dests[1:])
	rotated[len(rotated)-1] = dests[0]
	return rotated
}

// ========== Dial String Building ==========

// buildDialString creates a FreeSWITCH dial string for a ring group destination
func (s *Service) buildDialString(d models.RingGroupDestination, domain string) string {
	switch d.DestinationType {
	case "extension":
		return fmt.Sprintf("user/%s@%s", d.Destination, domain)
	case "external":
		return fmt.Sprintf("loopback/%s/%s", d.Destination, domain)
	case "gateway":
		return fmt.Sprintf("sofia/gateway/%s/%s", d.Destination, d.Destination)
	case "sip_uri":
		return d.Destination
	default:
		if d.Destination != "" {
			return fmt.Sprintf("user/%s@%s", d.Destination, domain)
		}
		return ""
	}
}

// ========== Outbound Routing ==========

// handleOutboundCall routes calls to PSTN via outbound routes and gateways
func (s *Service) handleOutboundCall(ctx *callContext) {
	// Call classes come from the authenticated channel (the directory sets
	// toll_allow), never from the caller ID number, which a phone can set.
	switch s.routeOutside(ctx, ctx.dest, ctx.tollAllow, "the caller's call permissions", 0) {
	case outsideBarred:
		ctx.conn.Execute("hangup", "OUTGOING_CALL_BARRED", false)
	case outsideNoRoute:
		ctx.conn.Execute("respond", "404 Not Found", false)
	}
}

type outsideResult int

const (
	outsideRouted  outsideResult = iota // sent to a carrier (whatever the outcome)
	outsideBarred                       // the call classes don't allow it
	outsideNoRoute                      // no route takes it
)

// routeOutside sends the call to number through the tenant's outbound
// routes, if tollAllow (the call classes of whoever is responsible for
// the call) allows it. whose names them for the journey. timeout, if set,
// limits how long it rings.
func (s *Service) routeOutside(ctx *callContext, number, tollAllow, whose string, timeout int) outsideResult {
	emergency := slices.Contains(models.EmergencyNumbers, number)
	barred := false
	// Outside numbers in the tenant's national format become E.164, as the
	// dialplan's numberTranslation does, before any check or route.
	country := models.TenantCountry(ctx.db, ctx.tenantID)
	if e := country.ToE164(number); e != number {
		ctx.logger.Infof("Translated %s to %s (%s)", number, e, country.Code)
		ctx.step(models.StepRoute, "Number translated to "+e, "from "+number+" ("+country.Name+")")
		number = e
	}
	if models.NumberBarred(tollAllow, number, country) {
		ctx.logger.Infof("Call barred: toll_allow=%s may not call %s", tollAllow, number)
		ctx.step(models.StepBlocked, "Not allowed to call "+number, whose)
		return outsideBarred
	}

	var routes []models.DefaultOutboundRoute
	ctx.db.Where("enabled = ?", true).Order("\"order\" ASC").Find(&routes)

	for _, route := range routes {
		// The same match and number the dialplan's route uses.
		dialDest, ok := route.Send(number)
		if !ok {
			continue
		}

		if !models.TollAllowed(tollAllow, route.TollAllow, emergency) {
			ctx.logger.Infof("Call barred: toll_allow=%s route %s (class=%s)", tollAllow, route.Name, route.TollAllow)
			barred = true
			continue
		}

		var gw models.Gateway
		if err := ctx.db.Where("id = ? AND enabled = ?", route.GatewayID, true).First(&gw).Error; err != nil {
			continue
		}

		ctx.logger.WithFields(log.Fields{
			"route":   route.Name,
			"gateway": gw.GatewayName,
			"dest":    dialDest,
		}).Info("Outbound route matched")
		ctx.step(models.StepRoute, "Route "+route.Name+" via "+gw.GatewayName, "sent as "+dialDest)

		ctx.conn.Execute("set", "hangup_after_bridge=true", true)
		if timeout > 0 {
			ctx.conn.Execute("set", fmt.Sprintf("call_timeout=%d", timeout), true)
		}
		presentCallerID(ctx, emergency)
		s.recordIfNeeded(ctx, nil, dialDest)
		bridgeStr := fmt.Sprintf("sofia/gateway/%s/%s", gw.GatewayName, dialDest)
		s.bridge(ctx, bridgeStr)

		// Failover gateway
		if route.Gateway2ID != nil {
			cause := s.getBridgeResult(ctx)
			if cause != "" && cause != "SUCCESS" {
				var gw2 models.Gateway
				if err := ctx.db.Where("id = ? AND enabled = ?", *route.Gateway2ID, true).First(&gw2).Error; err == nil {
					ctx.step(models.StepRoute, "Failover to "+gw2.GatewayName, "")
					s.bridge(ctx, fmt.Sprintf("sofia/gateway/%s/%s", gw2.GatewayName, dialDest))
				}
			}
		}

		return outsideRouted
	}

	if barred {
		ctx.step(models.StepBlocked, "Not allowed to call "+number, whose)
		return outsideBarred
	}
	ctx.logger.Warn("No outbound route matched")
	ctx.step(models.StepBlocked, "No route for "+number, "no outbound route matches")
	return outsideNoRoute
}

// ========== Helpers ==========

// handleRingGroupTimeout executes the timeout destination for a ring group
func (s *Service) handleRingGroupTimeout(ctx *callContext, rg *models.RingGroup) {
	if rg.TimeoutDestination == "" || ctx.conn.HungUp() {
		return // nothing to send on: no destination, or the caller is gone
	}

	ctx.logger.Infof("Ring group timeout -> %s (%s)", rg.TimeoutDestination, rg.TimeoutDestinationType)
	if rg.TimeoutDestinationType != models.DestVoicemail { // the voicemail step names the box
		ctx.step(models.StepTransfer, "Sent to "+models.DestinationLabel(ctx.db, rg.TenantID, rg.TimeoutDestinationType, rg.TimeoutDestination), "ring group's no-answer destination")
	}

	switch rg.TimeoutDestinationType {
	case models.DestVoicemail:
		ctx.conn.Execute("answer", "", true)
		s.toVoicemail(ctx, rg.TimeoutDestination)
	default:
		// Items may be named by id or extension; an id used to be
		// transferred to as if it were a number.
		a, ok := models.ResolveDestination(ctx.db, ctx.tenantID, ctx.domain, rg.TimeoutDestinationType, rg.TimeoutDestination)
		if !ok {
			ctx.logger.Warnf("Ring group timeout destination %s %q not found", rg.TimeoutDestinationType, rg.TimeoutDestination)
		}
		// The call leaves the group: an extension's dialplan doesn't reset
		// ring_group_uuid, so call control would ring the group again.
		ctx.conn.Execute("unset", "ring_group_uuid", true)
		if a.App == "transfer" {
			ctx.conn.HandOff(a.App, a.Data)
			return
		}
		ctx.conn.Execute(a.App, a.Data, true)
	}
}

// toVoicemail hands the call to CallSign's voicemail module for mailbox.
// The module runs in this process, so the call stays on this socket.
func (s *Service) toVoicemail(ctx *callContext, mailbox string) {
	vm := ctx.manager.Voicemail()
	if vm == nil {
		ctx.logger.Error("Voicemail module not registered")
		return
	}
	vm.Deposit(ctx.conn, esl.VoicemailCall{
		UUID: ctx.uuid, Domain: ctx.domain, Mailbox: mailbox,
		CallerID: ctx.callerID, CallerName: ctx.callerName,
	})
}

// bridge runs a bridge and remembers its result for getBridgeResult.
func (s *Service) bridge(ctx *callContext, dial string) string {
	if ctx.conn.HungUp() {
		// The caller is gone; don't ring the next destination.
		ctx.lastBridge = "ORIGINATOR_CANCEL"
		return ctx.lastBridge
	}
	ctx.step(models.StepRing, "Ringing "+ctx.dialTargets(dial), "")
	start := time.Now()
	ev, err := ctx.conn.Execute("bridge", dial, true)
	ctx.lastBridge = esl.BridgeResult(ev, err)
	ctx.bridgeSteps(ev, ctx.lastBridge, time.Since(start))
	ctx.logger.Debugf("bridge %s -> %s", dial, ctx.lastBridge)
	if ctx.lastBridge == "PICKED_OFF" {
		// Someone picked the call up (*8, **ext): FreeSWITCH has bridged the
		// caller to them. Closing this socket would hang the caller up, so
		// hold it until the call ends, and try nothing else.
		ctx.logger.Info("Call picked up by another extension")
		<-ctx.conn.Done()
	}
	return ctx.lastBridge
}

// getBridgeResult returns the result of the last bridge. It used to read
// the next event off the socket, which was usually unrelated to the bridge.
func (s *Service) getBridgeResult(ctx *callContext) string {
	return ctx.lastBridge
}

// fireRingGroupEvent fires a custom FreeSWITCH event for ring group state changes
func (s *Service) fireRingGroupEvent(ctx *callContext, rg *models.RingGroup, status string) {
	if ctx.manager.Client == nil {
		return
	}
	event := fmt.Sprintf(`sendevent CUSTOM
Event-Subclass: RING_GROUPS
Ring-Group-UUID: %s
Ring-Group-Name: %s
Ring-Group-Extension: %s
Ring-Group-Status: %s
Caller-Caller-ID-Number: %s
Caller-Caller-ID-Name: %s
Unique-ID: %s

`, rg.UUID, rg.Name, rg.Extension, status, ctx.callerID, ctx.callerName, ctx.uuid)
	ctx.manager.Client.Send(event)
}

func parseTenantID(s string) uint {
	var id uint = 1
	if s != "" {
		fmt.Sscanf(s, "%d", &id)
	}
	return id
}

// ========== Follow-Me ==========

// handleFollowMe rings the extension and its follow-me destination simultaneously.
// The follow-me leg gets a "Press 1 to accept" confirm prompt if PromptConfirm is set.
func (s *Service) handleFollowMe(ctx *callContext, ext *models.Extension) {
	timeout := models.RingTimeout(ctx.db, ext)

	ctx.conn.Execute("set", fmt.Sprintf("call_timeout=%d", timeout), true)
	ctx.conn.Execute("set", "hangup_after_bridge=true", true)
	ctx.conn.Execute("set", "continue_on_fail=true", true)
	ctx.conn.Execute("set", "ringback=${us-ring}", true)

	// Build dial string: local extension + follow-me with confirm
	localLeg := fmt.Sprintf("user/%s@%s", ext.Extension, ctx.domain)
	followMeLeg := fmt.Sprintf(
		"[group_confirm_key=1,group_confirm_file=ivr/ivr-accept_press_one.wav,confirm_timeout=5]loopback/%s/%s",
		ext.FollowMeDestination, ctx.domain)

	// Ring both simultaneously — first to answer wins
	dialString := localLeg + "," + followMeLeg
	s.recordIfNeeded(ctx, ext, ext.Extension)
	s.bridge(ctx, dialString)

	// Fallback to voicemail if both failed
	cause := s.getBridgeResult(ctx)
	if cause != "" && cause != "SUCCESS" {
		if ext.VoicemailEnabled && vmModuleOn(ctx, ext.TenantID) {
			ctx.conn.Execute("answer", "", true)
			s.toVoicemail(ctx, ext.Extension)
		}
	}
}

// containsString checks if a string slice contains a value (trimming whitespace)
func containsString(slice []string, val string) bool {
	for _, s := range slice {
		if strings.TrimSpace(s) == strings.TrimSpace(val) {
			return true
		}
	}
	return false
}

// vmModuleOn reports whether voicemail is turned on for the tenant. When it
// is off, the no-answer/busy/DND fallbacks behave as if the extension had
// no mailbox.
func vmModuleOn(ctx *callContext, tenantID uint) bool {
	return models.ModuleEnabled(ctx.db, tenantID, models.ModuleVoicemail)
}

// presentCallerID sets the caller ID an outside call shows: the emergency
// callback number on emergency calls, otherwise the outbound caller ID,
// instead of the extension number.
func presentCallerID(ctx *callContext, emergency bool) {
	id := ctx.outboundCID
	if emergency && ctx.emergencyCID.Number != "" {
		id = ctx.emergencyCID
	}
	if id.Number != "" {
		ctx.conn.Execute("set", "effective_caller_id_number="+id.Number, true)
	}
	if id.Name != "" {
		ctx.conn.Execute("set", "effective_caller_id_name="+id.Name, true)
	}
}
