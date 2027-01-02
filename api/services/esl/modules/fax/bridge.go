package fax

// Bridging: the PBX passes a fax call through between a carrier and a fax
// machine on an ATA, instead of receiving or sending the fax itself.
//
//   - Carrier → fax machine: a box whose inbound mode is "ring_extension"
//     rings its extension (bridgeIn).
//   - Fax machine → carrier: an extension marked as a fax line calls an
//     outside number; the outbound route hands the call here (bridgeOut).
//
// Toward the carrier the call follows the negotiation policy (call type
// "bridge"): with T.38 on, SpanDSP's t38_gateway turns the carrier's T.38
// into audio for the fax machine. If the fax machine's adapter takes T.38
// too, the T.38 passes straight through. With T.38 off the call stays on
// G.711 end to end, with a jitter buffer on both legs. Nothing is stored,
// so nobody is notified; the job and its bridge leg record what happened.

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"callsign/models"
	"callsign/services/esl"
	"callsign/services/fax/policy"

	"github.com/fiorix/go-eventsocket/eventsocket"
	"github.com/google/uuid"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// bridgeRingSeconds is how long a fax machine or carrier may ring.
const bridgeRingSeconds = 60

// mediaVars harden G.711 fax audio on a bridged leg.
var mediaVars = [][2]string{
	{"jitterbuffer_msec", "60:120"},
	{"rtp_jitter_buffer_during_bridge", "true"},
	{"suppress_cng", "true"},
}

// bridgePlan is how one bridged fax call negotiates.
type bridgePlan struct {
	carrier [][2]string // variables for the carrier's leg
	device  [][2]string // variables for the fax machine's leg
	mode    string      // gateway, passthrough or audio
}

// planBridge decides the variables of both legs. dec is the policy for
// the carrier side; deviceT38 says the fax machine's adapter takes T.38;
// outside says the PBX may ask the carrier for T.38; carrierHere says the
// carrier is this call (rather than the leg it bridges to).
func planBridge(dec policy.Decision, deviceT38, outside, carrierHere bool) bridgePlan {
	var p bridgePlan
	p.carrier = append(p.carrier, mediaVars...)
	p.device = append(p.device, mediaVars...)
	p.device = append(p.device, [2]string{"absolute_codec_string", "PCMU,PCMA"})
	request := dec.T38 && dec.T38Request && outside
	switch {
	case !dec.T38 || (!carrierHere && !deviceT38):
		// T.38 off by policy, or a fax line calling out: t38_gateway has
		// to run on the leg that owns the bridge, and the fax machine's
		// call is held by this module's socket, which queues any app
		// until the bridge ends. So the call stays on audio and the
		// carrier's T.38 re-invite is refused at once (a slow refusal
		// stalls the fax).
		p.mode = "audio"
		if dec.T38 {
			p.mode = "line_audio" // T.38 allowed, but not gatewayed from a fax line
		}
		p.carrier = append(p.carrier, [2]string{"fax_enable_t38", "false"})
		p.device = append(p.device, [2]string{"fax_enable_t38", "false"})
	case deviceT38:
		// Both ends speak T.38: FreeSWITCH relays it untouched.
		p.mode = "passthrough"
		for _, l := range []*[][2]string{&p.carrier, &p.device} {
			*l = append(*l, [2]string{"fax_enable_t38", "true"}, [2]string{"t38_passthru", "true"})
		}
	default:
		// T.38 with the carrier (this call), audio with the fax machine.
		// The gateway starts on this call, the leg that owns the bridge,
		// when the carrier switches to T.38. (Run on the other leg it
		// can't take that leg out of the bridge and hangs up; started
		// with execute_on_answer it resets the channel while the bridge
		// is still connecting, which aborts the bridge.)
		p.mode = "gateway"
		p.carrier = append(p.carrier,
			[2]string{"fax_enable_t38", "true"},
			[2]string{"fax_enable_t38_request", strconv.FormatBool(request)},
			[2]string{"fax_use_ecm", strconv.FormatBool(dec.ECM)},
			[2]string{"fax_disable_v17", strconv.FormatBool(!dec.V17)})
		p.carrier = append(p.carrier, [2]string{"sip_execute_on_image", "t38_gateway self nocng"})
		p.device = append(p.device, [2]string{"fax_enable_t38", "false"})
	}
	// A rule's variables (jitter buffer, codecs and so on) win.
	names := make([]string, 0, len(dec.Vars))
	for k := range dec.Vars {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		p.carrier = setVar(p.carrier, k, dec.Vars[k])
	}
	return p
}

// setVar replaces or adds a variable.
func setVar(vars [][2]string, k, v string) [][2]string {
	for i := range vars {
		if vars[i][0] == k {
			vars[i][1] = v
			return vars
		}
	}
	return append(vars, [2]string{k, v})
}

// dialValue quotes a value for a dial string's variable block when it
// holds a separator.
func dialValue(v string) string {
	if strings.ContainsAny(v, ", ]}") {
		return "'" + strings.ReplaceAll(v, "'", "") + "'"
	}
	return v
}

// dialVars renders variables as a dial string block: open and close are
// "{" "}" (every leg) or "[" "]" (one leg).
func dialVars(open, close string, vars [][2]string) string {
	parts := make([]string, len(vars))
	for i, kv := range vars {
		parts[i] = kv[0] + "=" + dialValue(kv[1])
	}
	return open + strings.Join(parts, ",") + close
}

// bridgeOutcome is what a bridge did.
type bridgeOutcome struct {
	cause      string // SUCCESS or the hangup cause
	carrier    string // the carrier leg that answered, when known
	carrierT38 bool   // the carrier's leg switched to T.38
	deviceT38  bool   // the fax machine's leg switched to T.38
	started    time.Time
	ended      time.Time
}

// runBridge bridges the call to dial and watches both legs' SDP for T.38
// while it lasts. carriers are the call IDs the carrier's leg may have
// (the first gateway's, then the failover's); deviceUUID is the fax
// machine's. One of them is this call.
func runBridge(conn *esl.Call, dial string, carriers []string, deviceUUID string) bridgeOutcome {
	out := bridgeOutcome{started: time.Now(), carrier: carriers[0]}
	var mu sync.Mutex
	// FreeSWITCH sets has_t38 once a leg is on T.38. (The remote SDP
	// holds an offer even when the PBX refused it.)
	agreed := func(id string) bool {
		reply, err := conn.Send("api uuid_getvar " + id + " has_t38")
		return err == nil && reply != nil && strings.TrimSpace(reply.Body) == "true"
	}
	check := func() {
		for _, id := range carriers {
			if agreed(id) {
				mu.Lock()
				out.carrierT38, out.carrier = true, id
				mu.Unlock()
			}
		}
		if deviceUUID != "" && agreed(deviceUUID) {
			mu.Lock()
			out.deviceT38 = true
			mu.Unlock()
		}
	}
	stop := make(chan struct{})
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				check()
			}
		}
	}()
	ev, err := conn.Execute("bridge", dial, true)
	out.cause = esl.BridgeResult(ev, err)
	if out.cause == "SUCCESS" {
		// When the carrier switches to T.38, t38_gateway takes both legs
		// out of the bridge and the bridge returns while the fax goes on.
		// Ending the module here would hang the call up, so stay until
		// the call ends.
		waitForHangup(conn, maxReceiveSeconds*time.Second)
	}
	close(stop)
	<-watched
	if ev != nil && ev.Get("Variable_has_t38") == "true" {
		// This call's own leg, as it ended.
		if slices.Contains(carriers, ev.Get("Unique-Id")) {
			out.carrierT38 = true
		} else {
			out.deviceT38 = true
		}
	}
	out.ended = time.Now()
	return out
}

// waitForHangup reads the call's events until it hangs up (or limit).
func waitForHangup(conn *esl.Call, limit time.Duration) {
	deadline := time.Now().Add(limit)
	for !conn.HungUp() && time.Now().Before(deadline) {
		if _, err := conn.ReadEventTimeout(time.Second); err != nil {
			return
		}
	}
}

// describe says in words how the call's media went.
func (o bridgeOutcome) describe(mode string) string {
	switch {
	case o.carrierT38 && o.deviceT38:
		return "T.38 passed through"
	case o.carrierT38:
		return "T.38 from the carrier, audio to the fax machine"
	case mode == "audio":
		return "Audio end to end (T.38 off by policy)"
	default:
		return "Audio end to end"
	}
}

// extensionTakesT38 says whether the fax machine on an extension sits on
// an adapter set up for T.38 (a device line on the extension with T.38 on).
func extensionTakesT38(db *gorm.DB, tenantID, extID uint) bool {
	var n int64
	db.Table("device_lines").
		Joins("JOIN devices ON devices.id = device_lines.device_id AND devices.deleted_at IS NULL").
		Where("device_lines.extension_id = ? AND devices.tenant_id = ? AND devices.t38_enabled = ?", extID, tenantID, true).
		Count(&n)
	return n > 0
}

// bridgeIn passes a fax call from outside through to the fax machine on
// the box's extension.
func (s *Service) bridgeIn(conn *esl.Call, ev *eventsocket.Event, m *esl.Manager, logger *log.Entry,
	tenant *models.Tenant, box *models.FaxBox) {
	db := m.DB
	callUUID := ev.Get("Unique-Id")
	callerNum := ev.Get("Caller-Caller-Id-Number")
	var ext models.Extension
	if box.Extension == "" || db.Where("tenant_id = ? AND extension = ? AND enabled = ?", tenant.ID, box.Extension, true).
		First(&ext).Error != nil {
		models.LogCallStep(db, tenant.ID, callUUID, models.StepBlocked, "Fax box "+box.Name+" has no fax machine", "extension "+box.Extension+" not found")
		conn.Execute("hangup", "UNALLOCATED_NUMBER", false)
		return
	}

	now := time.Now()
	job := models.FaxJob{
		UUID: uuid.New(), TenantID: tenant.ID, FaxBoxID: &box.ID, Direction: "inbound",
		CallerNumber: callerNum, CalleeNumber: box.DID, CallerIDName: ev.Get("Caller-Caller-Id-Name"),
		Status: "bridging", Phase: models.FaxPhaseBridged, StartedAt: &now,
		SourceType: "call", SourceID: ev.Get("Variable_sip_gateway_name"),
	}
	if id, err := uuid.Parse(callUUID); err == nil {
		job.CallUUID = &id
	}
	if err := db.Create(&job).Error; err != nil {
		logger.WithError(err).Error("Fax: cannot create the job")
		conn.Execute("hangup", "TEMPORARY_FAILURE", false)
		return
	}
	models.LogCallStep(db, tenant.ID, callUUID, models.StepFax, "Fax box "+box.Name, "Passing the fax to extension "+ext.Extension)

	outside := ev.Get("Variable_call_direction") == "inbound"
	dec := policy.Resolve(db, tenant.ID, callerNum, box.DID, policy.Bridge, now)
	plan := planBridge(dec, extensionTakesT38(db, tenant.ID, ext.ID), outside, true)
	for _, kv := range plan.carrier {
		conn.Execute("set", kv[0]+"="+kv[1], true)
	}
	conn.Execute("set", "hangup_after_bridge=true", true)
	conn.Execute("sched_hangup", fmt.Sprintf("+%d ALLOTTED_TIMEOUT", maxReceiveSeconds), true)
	deviceUUID := uuid.NewString()
	device := append(append([][2]string{}, plan.device...),
		[2]string{"origination_uuid", deviceUUID}, [2]string{"leg_timeout", strconv.Itoa(bridgeRingSeconds)})
	dial := dialVars("[", "]", device) + "user/" + ext.Extension + "@" + tenant.Domain

	out := runBridge(conn, dial, []string{callUUID}, deviceUUID)
	s.finishBridge(db, m, logger, tenant, &job, dec, plan, out, outside, callUUID, callUUID, "", "extension "+ext.Extension)
}

// bridgeOut passes a fax line's call to an outside number through to the
// carrier, on the route an ordinary call would take.
func (s *Service) bridgeOut(conn *esl.Call, ev *eventsocket.Event) {
	defer conn.Close()
	m := s.Manager()
	if m == nil {
		return
	}
	db := m.DB
	callUUID := ev.Get("Unique-Id")
	domain := ev.Get("Variable_domain_name")
	dest := ev.Get("Caller-Destination-Number")
	line := ev.Get("Variable_callsign_fax_line")
	logger := log.WithFields(log.Fields{"uuid": callUUID, "domain": domain, "fax_line": line, "to": dest})

	var tenant models.Tenant
	if err := db.Where("domain = ?", domain).First(&tenant).Error; err != nil {
		conn.Execute("hangup", "UNALLOCATED_NUMBER", false)
		return
	}
	if !models.ModuleEnabled(db, tenant.ID, models.ModuleFax) {
		// Fax is off: the call goes out as an ordinary call would.
		models.LogCallStep(db, tenant.ID, callUUID, models.StepRoute, "Fax is turned off", "sent as a voice call")
	}
	caller := cmp.Or(ev.Get("Variable_linked_extension"), ev.Get("Variable_user_name"))
	p, err := models.PickRoute(db, tenant.ID, models.RouteCall{
		Extension: caller,
		Number:    dest,
		Dialled:   models.DialledNumber(dest, ev.Get("Variable_"+models.DialledVar), ev.Get("Variable_"+models.DialledAsVar)),
		TollAllow: ev.Get("Variable_toll_allow"),
		Tags:      models.SplitTags(ev.Get("Variable_" + models.TagsVar)),
		Location:  models.LocationOf(ev.Get("Variable_" + models.LocationVar)),
	})
	switch {
	case errors.Is(err, models.ErrNumberBlocked):
		models.CountCallBlock(db, tenant.ID, p.Block.Ref(), time.Now())
		models.LogCallStep(db, tenant.ID, callUUID, models.StepBlocked, "Stopped by call block", p.Block.Label())
		conn.Execute("hangup", "OUTGOING_CALL_BARRED", false)
		return
	case errors.Is(err, models.ErrTenantOff):
		models.LogCallStep(db, tenant.ID, callUUID, models.StepBlocked, "The tenant is turned off", "only emergency calls go out")
		conn.Execute("hangup", "OUTGOING_CALL_BARRED", false)
		return
	case errors.Is(err, models.ErrCallLimit), errors.Is(err, models.ErrCountryOff):
		models.LogCallStep(db, tenant.ID, callUUID, models.StepBlocked, p.Refusal(err), p.Number)
		conn.Execute("hangup", "OUTGOING_CALL_BARRED", false)
		return
	case errors.Is(err, models.ErrNumberBarred):
		models.LogCallStep(db, tenant.ID, callUUID, models.StepBlocked, "Not allowed to call "+p.Number, "the fax line's call permissions")
		conn.Execute("hangup", "OUTGOING_CALL_BARRED", false)
		return
	case err != nil:
		models.LogCallStep(db, tenant.ID, callUUID, models.StepBlocked, "No route for "+p.Number, "no outbound route matches")
		conn.Execute("hangup", "NO_ROUTE_DESTINATION", false)
		return
	}

	// A box whose fax machine this is shows the call in its sent faxes.
	var boxID *uint
	var box models.FaxBox
	if db.Where("tenant_id = ? AND extension = ? AND inbound_mode = ?", tenant.ID, line, models.FaxInboundRingExtension).
		First(&box).Error == nil {
		boxID = &box.ID
	}
	src := firstNonEmpty(ev.Get("Variable_effective_caller_id_number"), ev.Get("Caller-Caller-Id-Number"))
	now := time.Now()
	job := models.FaxJob{
		UUID: uuid.New(), TenantID: tenant.ID, FaxBoxID: boxID, Direction: "outbound",
		CallerNumber: src, CalleeNumber: p.Number, CallerIDName: ev.Get("Variable_effective_caller_id_name"),
		Status: "bridging", Phase: models.FaxPhaseBridged, StartedAt: &now, SourceType: "fax_line", SourceID: line,
	}
	if id, err := uuid.Parse(callUUID); err == nil {
		job.CallUUID = &id
	}
	if err := db.Create(&job).Error; err != nil {
		logger.WithError(err).Error("Fax: cannot create the job")
		conn.Execute("hangup", "TEMPORARY_FAILURE", false)
		return
	}
	models.LogCallStep(db, tenant.ID, callUUID, models.StepRoute, "Route "+p.Route.Name+" via "+p.Gateways[0].GatewayName, "fax line, sent as "+p.Sent)

	var ext models.Extension
	deviceT38 := false
	if db.Where("tenant_id = ? AND extension = ?", tenant.ID, line).First(&ext).Error == nil {
		deviceT38 = extensionTakesT38(db, tenant.ID, ext.ID)
	}
	conn.Execute("set", "hangup_after_bridge=true", true)
	conn.Execute("sched_hangup", fmt.Sprintf("+%d ALLOTTED_TIMEOUT", maxReceiveSeconds), true)

	dec := policy.Resolve(db, tenant.ID, src, p.Number, policy.Bridge, now)
	var plan bridgePlan
	var out bridgeOutcome
	var carrierUUID, gateway string
	for try := 1; try <= 2; try++ {
		plan = planBridge(dec, deviceT38, false, false)
		for _, kv := range plan.device {
			if kv[0] != "absolute_codec_string" {
				conn.Execute("set", kv[0]+"="+kv[1], true)
			}
		}
		var legs, ids []string
		for i, gw := range p.Gateways {
			if i > 1 {
				break
			}
			id := uuid.NewString()
			ids = append(ids, id)
			vars := append(append([][2]string{}, plan.carrier...),
				[2]string{"origination_uuid", id}, [2]string{"leg_timeout", strconv.Itoa(bridgeRingSeconds)})
			legs = append(legs, models.WithLegVars(p.CarrierVars(models.LineVars(db, tenant.ID, p.Emergency), tenant.ID, caller), models.WithLegVars(dialVars("", "", vars), gw.DialString(p.Sent))))
		}
		gateway = p.Gateways[0].GatewayName
		out = runBridge(conn, strings.Join(legs, "|"), ids, callUUID)
		carrierUUID = out.carrier
		// A carrier that refuses the call over T.38 teaches a bridge rule;
		// the fax machine is still waiting, so try once more without it.
		if try == 1 && out.cause != "SUCCESS" && !conn.HungUp() &&
			policy.LearnBridgeFailure(db, tenant.ID, p.Number, out.cause, dec.T38, time.Now()) {
			logger.WithField("cause", out.cause).Info("Fax: carrier refused T.38 on a bridge; trying without")
			models.LogCallStep(db, tenant.ID, callUUID, models.StepRoute, "Carrier refused the fax call ("+out.cause+")", "trying again without T.38")
			s.recordBridgeLeg(db, &tenant, &job, dec, plan, out, false, carrierUUID, gateway, p.Number, try)
			dec = policy.Resolve(db, tenant.ID, src, p.Number, policy.Bridge, time.Now())
			continue
		}
		break
	}
	s.finishBridge(db, m, logger, &tenant, &job, dec, plan, out, false, carrierUUID, callUUID, gateway, p.Number)
}

// recordBridgeLeg writes one bridge leg.
func (s *Service) recordBridgeLeg(db *gorm.DB, tenant *models.Tenant, job *models.FaxJob, dec policy.Decision,
	plan bridgePlan, out bridgeOutcome, outside bool, callUUID, gateway, target string, attempt int) {
	outcome := models.FaxOutcomeFailure
	if out.cause == "SUCCESS" {
		outcome = models.FaxOutcomeSuccess
	}
	t38 := ""
	if out.carrierT38 {
		t38 = "negotiated"
	}
	leg := models.FaxAttempt{
		FaxJobID: job.ID, TenantID: tenant.ID, Kind: models.FaxLegBridge, Attempt: attempt,
		Channel: plan.mode, Target: target, Gateway: gateway,
		Policy: dec.Summary(), PolicyRuleIDs: dec.RuleIDList(), T38Requested: dec.T38 && dec.T38Request && outside,
		UsedT38: out.carrierT38, T38Status: t38, ECM: dec.ECM, V17Disabled: !dec.V17,
		Outcome: outcome, HangupCause: out.cause, ResultText: out.describe(plan.mode),
		StartedAt: &out.started, EndedAt: &out.ended,
	}
	if id, err := uuid.Parse(callUUID); err == nil {
		leg.CallUUID = &id
	}
	db.Create(&leg)
}

// finishBridge records the bridge leg (carrierUUID is the carrier's call)
// and the job's outcome; callUUID is the call the PBX handled.
func (s *Service) finishBridge(db *gorm.DB, m *esl.Manager, logger *log.Entry, tenant *models.Tenant, job *models.FaxJob,
	dec policy.Decision, plan bridgePlan, out bridgeOutcome, outside bool, carrierUUID, callUUID, gateway, target string) {
	var n int64
	db.Model(&models.FaxAttempt{}).Where("fax_job_id = ? AND kind = ?", job.ID, models.FaxLegBridge).Count(&n)
	s.recordBridgeLeg(db, tenant, job, dec, plan, out, outside, carrierUUID, gateway, target, int(n)+1)

	status, label := "complete", "Fax passed through"
	if out.cause != "SUCCESS" {
		status, label = "failed", "Fax not passed through"
	}
	updates := map[string]interface{}{
		"status": status, "phase": models.FaxPhaseBridged, "success": out.cause == "SUCCESS",
		"hangup_cause": out.cause, "result_text": out.describe(plan.mode), "completed_at": out.ended,
		"attempts": int(n) + 1, "t38_status": map[bool]string{true: "negotiated", false: ""}[out.carrierT38],
	}
	if out.cause != "SUCCESS" {
		updates["last_error"] = out.cause
	}
	db.Model(job).Updates(updates)
	models.LogCallStep(db, tenant.ID, callUUID, models.StepFax, label, out.describe(plan.mode))
	m.NotifyCallEvent(tenant.ID, "fax_bridged", map[string]interface{}{
		"job_id": job.ID, "from": job.CallerNumber, "to": job.CalleeNumber, "outcome": status,
	})
	logger.WithFields(log.Fields{"cause": out.cause, "mode": plan.mode, "carrier_t38": out.carrierT38,
		"device_t38": out.deviceT38, "took": out.ended.Sub(out.started).Round(time.Second)}).Info("Fax: bridge finished")
}
