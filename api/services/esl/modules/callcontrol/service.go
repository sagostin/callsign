package callcontrol

import (
	"callsign/models"
	"callsign/services/esl"
	"errors"
	"fmt"
	"math/rand"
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
	groupCaller   string // the caller's name before any ring group's prefix
	recordSession bool   // record_session=true set by the dialplan
	callerExt     *models.Extension
	callerLooked  bool

	// tollAllow is the call classes the authenticated caller may dial,
	// from the directory ("" = any; "none" = emergency only).
	tollAllow string
	tags      []string // the caller's, from the directory too
	location  uint     // where the caller is (models.LocationVar)
	cidChosen bool     // models.CIDChosenVar
	cidHidden bool     // *67

	// Caller IDs to present outside (from the directory; see
	// models.OutboundCallerIDOf and models.EmergencyCallerIDOf).
	outboundCID, emergencyCID models.CallerID

	// defaultForward: the call has been sent on by a tenant's forwarding
	// default already. It isn't again, so two of them can't pass it round.
	defaultForward bool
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
		groupCaller:   groupCallerName(ev.Get("Variable_"+groupCallerVar), ev.Get("Variable_call_direction"), ev.Get("Variable_effective_caller_id_name"), callerName),
		recordSession: ev.Get("Variable_record_session") == "true",
		tollAllow:     ev.Get("Variable_toll_allow"),
		tags:          models.SplitTags(ev.Get("Variable_" + models.TagsVar)),
		location:      models.LocationOf(ev.Get("Variable_" + models.LocationVar)),
		cidChosen:     ev.Get("Variable_"+models.CIDChosenVar) == "true",
		cidHidden:     ev.Get("Variable_callsign_cid_hidden") == "true",
		outboundCID: models.CallerID{Name: ev.Get("Variable_outbound_caller_id_name"),
			Number: ev.Get("Variable_outbound_caller_id_number")},
		emergencyCID: models.CallerID{Name: ev.Get("Variable_emergency_caller_id_name"),
			Number: ev.Get("Variable_emergency_caller_id_number")},
		defaultForward: ev.Get("Variable_"+defaultForwardVar) == "true",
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
	ringTime := models.RingTimeout(ctx.db, &ext)
	done, devices := s.applyRule(ctx, er, own, models.RuleAnyCall, ownRule)
	if done {
		return
	}
	if devices == "" {
		if ext.ForwardAllEnabled && ext.ForwardAllDestination != "" {
			ctx.logger.Infof("Forward all to %s", ext.ForwardAllDestination)
			ctx.step(models.StepForward, "Forwarded to "+ctx.who(ext.ForwardAllDestination), "forward all calls")
			if s.forwardOrVoicemail(ctx, &ext, ext.ForwardAllDestination, 0) {
				return
			}
		}
		followMe := ""
		if ext.FollowMeEnabled {
			followMe, ringTime = s.followMeDial(ctx, &ext)
		}
		if followMe != "" {
			dialString = followMe
		} else {
			ringTime = models.RingTimeout(ctx.db, &ext)
			if done, devices = s.applyRule(ctx, er, prof, models.RuleAnyCall, profileRule); done {
				return
			}
		}
	}
	if devices != "" {
		dialString = devices
	}

	// --- Ring the extension ---
	ctx.conn.Execute("set", fmt.Sprintf("call_timeout=%d", ringTime), true)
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
	// rules, the no-answer action, the tenant's default forward, voicemail ---
	var event models.RuleEvent
	var why string
	switch s.getBridgeResult(ctx) {
	case "USER_BUSY":
		event, why = models.RuleOnPhone, "when busy"
	case "NO_ANSWER", "ALLOTTED_TIMEOUT", "NO_USER_RESPONSE":
		event, why = models.RuleNoAnswer, "on no answer"
	case "USER_NOT_REGISTERED", "SUBSCRIBER_ABSENT":
		event, why = models.RuleUnavailable, "when the phone is offline"
	default:
		return // answered, picked up, or refused by the callee
	}
	if done, _ := s.applyRule(ctx, er, own, event, ownRule); done {
		return
	}
	if fwdTo, _ := ext.OwnForward(event); fwdTo != "" {
		ctx.logger.Infof("Forward %s to %s", why, fwdTo)
		ctx.step(models.StepForward, "Forwarded to "+ctx.who(fwdTo), why)
		if s.forwardOrVoicemail(ctx, &ext, fwdTo, 0) {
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
				if s.forwardOrVoicemail(ctx, &ext, ext.NoAnswerForwardTo, 0) {
					return
				}
			}
		}
	}
	if s.forwardByDefault(ctx, &ext, event, why) {
		return
	}
	if ext.VoicemailEnabled && vmModuleOn(ctx, ext.TenantID) {
		ctx.conn.Execute("answer", "", true)
		s.toVoicemail(ctx, ctx.dest)
	}
}

// ========== Ring Group Routing ==========

// groupCallerVar keeps the caller's name for the next ring group, if this
// one passes the call on: prefixes replace each other, they don't add up.
const groupCallerVar = "ring_group_caller_name"

// groupCallerName is the name a ring group puts its prefix before. A
// colleague's is the one their extension shows; an outside caller's is what
// the carrier sent, without the number's own prefix.
func groupCallerName(saved, direction, effective, caller string) string {
	switch {
	case saved != "":
		return saved
	case direction != "inbound" && effective != "":
		return effective
	}
	return caller
}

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
		ctx.conn.Execute("set", groupCallerVar+"="+ctx.groupCaller, true)
		ctx.conn.Execute("set", "effective_caller_id_name="+models.CallerNameText(rg.CallerIDNamePrefix+ctx.groupCaller), true)
	}
	if rg.CallerIDNumberPrefix != "" {
		ctx.conn.Execute("set", fmt.Sprintf("effective_caller_id_number=%s%s",
			rg.CallerIDNumberPrefix, ctx.callerID), true)
	}

	// --- Distinctive ring / Alert-Info ---
	if a := models.AlertInfoHeader(rg.AlertInfo); a != "" {
		ctx.conn.Execute("set", "sip_h_Alert-Info="+a, true)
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
	// group records on the tenant's default, the caller's setting or the
	// inbound number's.
	s.recordGroupIfNeeded(ctx, rg.Extension)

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
				subject, body := models.RenderEmail(ctx.db, rg.TenantID, models.EmailMissedCall, map[string]string{
					"group_name":      rg.Name,
					"group_extension": rg.Extension,
					"caller_name":     ctx.callerName,
					"caller_number":   ctx.callerID,
				})
				if err := mailer.Send(rg.MissedCallEmail, subject, body, ""); err != nil {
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
			var ext models.Extension
			err := ctx.db.
				Joins("JOIN tenants ON tenants.id = extensions.tenant_id").
				Where("tenants.domain = ? AND extensions.extension = ?", ctx.domain, d.Destination).
				First(&ext).Error

			if err == nil {
				if ext.DoNotDisturb {
					ctx.logger.Debugf("Skipping %s (DND)", d.Destination)
					continue
				}

				// Add the member's follow me numbers after its own phones.
				if list := ext.FollowMeList(); rg.FollowMeEnabled && ext.FollowMeEnabled && len(list) > 0 {
					filtered = append(filtered, d)
					for i, t := range list {
						if t.Number == ext.Extension {
							continue
						}
						typ := "extension"
						if outsideNumber.MatchString(t.Number) {
							if _, ok := s.outsideAllowed(ctx, &ext, t.Number); !ok {
								continue
							}
							typ = "external"
						}
						ctx.logger.Debugf("Merging follow-me for %s -> %s", d.Destination, t.Number)
						filtered = append(filtered, models.RingGroupDestination{
							RingGroupID:     d.RingGroupID,
							DestinationType: typ,
							Destination:     t.Number,
							Delay:           d.Delay + t.Delay,
							Timeout:         t.Timeout,
							Priority:        d.Priority + 1 + i,
							PromptConfirm:   t.Confirms(typ == "external"),
						})
					}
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
		ds := s.buildDialString(ctx, d)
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
		ds := s.buildDialString(ctx, d)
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
		ds := s.buildDialString(ctx, d)
		if ds == "" {
			continue
		}

		// Per-leg variables for enterprise originate
		legTimeout := d.Timeout
		if legTimeout <= 0 {
			legTimeout = timeout
		}
		legVars := fmt.Sprintf("originate_timeout=%d", legTimeout)
		if d.Delay > 0 {
			legVars += fmt.Sprintf(",originate_delay_start=%d", d.Delay)
		}

		legs = append(legs, models.WithLegVars(legVars, ds))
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
		ds := s.buildDialString(ctx, d)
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
func (s *Service) buildDialString(ctx *callContext, d models.RingGroupDestination) string {
	domain := ctx.domain
	switch d.DestinationType {
	case "extension":
		return fmt.Sprintf("user/%s@%s", d.Destination, domain)
	case "external":
		return fmt.Sprintf("loopback/%s/%s", d.Destination, domain)
	case "gateway":
		return models.WithLegVars(models.LineVars(ctx.db, ctx.tenantID, false), fmt.Sprintf("sofia/gateway/%s/%s", d.Destination, d.Destination))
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
	switch s.routeOutside(ctx, ctx.dest, ctx.tollAllow, ctx.tags, "the caller's call permissions", 0) {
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
func (s *Service) routeOutside(ctx *callContext, number, tollAllow string, tags []string, whose string, timeout int) outsideResult {
	pick, res := s.pickRoute(ctx, number, tollAllow, tags, whose)
	if res != outsideRouted {
		return res
	}
	ctx.conn.Execute("set", "hangup_after_bridge=true", true)
	if timeout > 0 {
		ctx.conn.Execute("set", fmt.Sprintf("call_timeout=%d", timeout), true)
	}
	presentCallerID(ctx, pick.emergency, pick.callerID)
	s.recordIfNeeded(ctx, nil, pick.sent)
	s.bridge(ctx, pick.dial)

	// Failover gateways
	for _, next := range pick.failover {
		if cause := s.getBridgeResult(ctx); cause == "" || cause == "SUCCESS" || ctx.conn.HungUp() {
			break
		}
		ctx.step(models.StepRoute, "Failover to "+next.name, "")
		s.bridge(ctx, next.dial)
	}
	return outsideRouted
}

// routePick is the outbound route chosen for a number: what to bridge,
// and the gateways to try after it fails.
type routePick struct {
	dial      string
	failover  []failoverGateway
	sent      string // the number as the route sends it
	emergency bool
	callerID  models.CallerID // the rule's, if it has one
}

type failoverGateway struct{ name, dial string }

// pickRoute translates number to E.164, checks it against tollAllow and
// finds the first enabled route (and gateway) allowed to carry it. whose
// names the permissions in the journey when the number is barred.
func (s *Service) pickRoute(ctx *callContext, number, tollAllow string, tags []string, whose string) (routePick, outsideResult) {
	p, err := models.PickRoute(ctx.db, ctx.tenantID, models.RouteCall{Number: number, TollAllow: tollAllow, Tags: tags, Location: ctx.location})
	if p.Translated {
		ctx.logger.Infof("Translated %s to %s (%s)", number, p.Number, p.Country.Code)
		ctx.step(models.StepRoute, "Number translated to "+p.Number, "from "+number+" ("+p.Country.Name+")")
	}
	for _, r := range p.SkippedRoutes {
		ctx.logger.Infof("Call barred: toll_allow=%s route %s (class=%s)", tollAllow, r.Name, r.TollAllow)
	}
	switch {
	case errors.Is(err, models.ErrNumberBlocked):
		ctx.logger.Infof("Call block %s stops the call to %s", p.Block.Ref(), p.Number)
		models.CountCallBlock(ctx.db, ctx.tenantID, p.Block.Ref(), time.Now())
		ctx.step(models.StepBlocked, "Stopped by call block", p.Block.Label())
		return routePick{}, outsideBarred
	case errors.Is(err, models.ErrRuleRefuses):
		ctx.step(models.StepBlocked, "Refused by routing rule "+p.SkippedRoutes[0].Name, p.Number)
		return routePick{}, outsideBarred
	case errors.Is(err, models.ErrRuleTags):
		ctx.step(models.StepBlocked, "Routing rule "+p.SkippedRoutes[0].Name+" is for other extensions", p.Number)
		return routePick{}, outsideBarred
	case errors.Is(err, models.ErrNeedsCode), errors.Is(err, models.ErrNoCodes):
		ctx.step(models.StepBlocked, "Routing rule "+p.Route.Name+" needs an account code", "nobody is on this call to enter one")
		return routePick{}, outsideBarred
	case errors.Is(err, models.ErrNumberBarred):
		ctx.logger.Infof("Call barred: toll_allow=%s may not call %s", tollAllow, p.Number)
		ctx.step(models.StepBlocked, "Not allowed to call "+p.Number, whose)
		return routePick{}, outsideBarred
	case err != nil:
		ctx.logger.Warn("No outbound route matched")
		ctx.step(models.StepBlocked, "No route for "+p.Number, "no outbound route matches")
		return routePick{}, outsideNoRoute
	}

	gw := p.Gateways[0]
	ctx.logger.WithFields(log.Fields{
		"route":   p.Route.Name,
		"gateway": gw.GatewayName,
		"dest":    p.Sent,
	}).Info("Outbound route matched")
	ctx.step(models.StepRoute, "Route "+p.Route.Name+" via "+gw.GatewayName, "sent as "+p.Sent)
	// For the call record, as the XML dialplan's routes set them.
	for _, v := range []string{"callsign_route=" + p.Route.Name, "callsign_gateway=" + gw.GatewayName,
		"callsign_route_dest=" + p.Sent, "callsign_route_class=" + models.RouteOwnClass(p.Route.TollAllow),
		models.CalledVar + "=" + p.Called} {
		ctx.conn.Execute("set", v, true)
	}

	lines := models.LineVars(ctx.db, ctx.tenantID, p.Emergency)
	pick := routePick{dial: models.WithLegVars(lines, gw.DialString(p.Sent)), sent: p.Sent, emergency: p.Emergency, callerID: p.CallerID}
	for _, next := range p.Gateways[1:] {
		pick.failover = append(pick.failover, failoverGateway{next.GatewayName, models.WithLegVars(lines, next.DialString(p.Sent))})
	}
	return pick, outsideRouted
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
		if rg.AlertInfo != "" { // back to the number's ring tone, if it has one
			ctx.conn.Execute("set", "sip_h_Alert-Info=${"+models.NumberAlertInfoVar+"}", true)
		}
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

`, rg.UUID, esl.HeaderValue(rg.Name), esl.HeaderValue(rg.Extension), status,
		esl.HeaderValue(ctx.callerID), esl.HeaderValue(ctx.callerName), ctx.uuid)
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

// followMeDial builds one dial string for follow me: the extension's own
// phones ring at once for its ring time, and each follow me number joins
// after its delay for its own ring time. Numbers outside the PBX go out
// through the outbound routes, only if the extension may call them, and ask
// for a key press first unless that is turned off. It returns the dial
// string and how long the whole attempt lasts, or "" if nothing can ring.
func (s *Service) followMeDial(ctx *callContext, ext *models.Extension) (string, int) {
	own := models.RingTimeout(ctx.db, ext)
	legs := []string{fmt.Sprintf("[leg_timeout=%d]user/%s@%s", own, ext.Extension, ctx.domain)}
	total := own
	var rung []string
	for _, t := range ext.FollowMeList() {
		n := t.Number
		if n == ext.Extension {
			continue
		}
		timeout := t.Timeout
		if timeout <= 0 {
			timeout = 30
		}
		vars := []string{fmt.Sprintf("leg_timeout=%d", timeout)}
		if t.Delay > 0 {
			vars = append(vars, fmt.Sprintf("leg_delay_start=%d", t.Delay))
		}
		var leg string
		outside := false
		switch {
		case models.ExtensionDisplayName(ctx.db, ctx.tenantID, n) != "":
			leg = fmt.Sprintf("user/%s@%s", n, ctx.domain)
		case outsideNumber.MatchString(n):
			p, ok := s.outsideAllowed(ctx, ext, n)
			if !ok {
				continue
			}
			pick, res := s.pickRoute(ctx, n, p.TollAllow, p.Tags, ctx.who(ext.Extension)+"'s call permissions")
			if res != outsideRouted {
				continue
			}
			leg, outside = pick.dial, true
		default:
			leg = fmt.Sprintf("loopback/%s/%s", n, ctx.domain)
		}
		if t.Confirms(outside) {
			vars = append(vars, "group_confirm_key=1", "group_confirm_file=ivr/ivr-to_accept_press_one.wav")
		}
		legs = append(legs, models.WithLegVars(strings.Join(vars, ","), leg))
		rung = append(rung, followMeLabel(ctx, t))
		if t.Delay+timeout > total {
			total = t.Delay + timeout
		}
	}
	if len(rung) == 0 {
		return "", 0
	}
	ctx.step(models.StepForward, "Follow me is on", "also rings "+strings.Join(rung, ", "))
	return strings.Join(legs, ","), total
}

// followMeLabel describes a follow me number for the journey: "07700 900123
// after 10s".
func followMeLabel(ctx *callContext, t models.FollowMeTarget) string {
	if t.Delay > 0 {
		return fmt.Sprintf("%s after %ds", ctx.who(t.Number), t.Delay)
	}
	return ctx.who(t.Number)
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
// instead of the extension number. A routing rule's comes before the
// caller's usual one, but not before the one they picked for this call, and
// someone calling in keeps their own when they are sent back out.
func presentCallerID(ctx *callContext, emergency bool, rule models.CallerID) {
	id := ctx.outboundCID
	if rule.Number != "" && !ctx.cidChosen && ctx.callDirection != "inbound" {
		id.Number = rule.Number
		if rule.Name != "" {
			id.Name = rule.Name
		}
	}
	if emergency && ctx.emergencyCID.Number != "" {
		id = ctx.emergencyCID
	}
	if id.Number != "" {
		ctx.conn.Execute("set", "effective_caller_id_number="+id.Number, true)
	}
	if id.Name != "" && (emergency || !ctx.cidHidden) {
		ctx.conn.Execute("set", "effective_caller_id_name="+id.Name, true)
	}
}
