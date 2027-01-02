package freeswitch

import (
	"callsign/models"
	"callsign/services/broadcast"
	"callsign/services/callrequest"
	"callsign/services/esl"
	"callsign/services/events"
	"callsign/services/queuecallback"
	"callsign/services/transcription"
	"cmp"
	"encoding/xml"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// XMLCDRData represents the FreeSWITCH XML CDR structure
type XMLCDRData struct {
	XMLName     xml.Name       `xml:"cdr"`
	CoreUUID    string         `xml:"core-uuid,attr"`
	Switchname  string         `xml:"switchname,attr"`
	ChannelData XMLChannelData `xml:"channel_data"`
	Variables   XMLVariables   `xml:"variables"`
	Callflow    []XMLCallflow  `xml:"callflow"`
}

type XMLChannelData struct {
	State       string `xml:"state"`
	Direction   string `xml:"direction"`
	StateNumber string `xml:"state_number"`
}

type XMLVariables struct {
	UUID              string `xml:"uuid"`
	Direction         string `xml:"direction"`
	CallDirection     string `xml:"call_direction"` // set by the public dialplan
	CallerIDName      string `xml:"caller_id_name"`
	CallerIDNumber    string `xml:"caller_id_number"`
	DestinationNumber string `xml:"destination_number"`
	DialedNumber      string `xml:"dialed_number"`
	DomainName        string `xml:"domain_name"`
	DialedDomain      string `xml:"dialed_domain"`
	TenantID          string `xml:"tenant_id"`
	Extension         string `xml:"user_name"`
	HangupCause       string `xml:"hangup_cause"`
	BridgeChannel     string `xml:"bridge_channel"`
	LastBridgeTo      string `xml:"last_bridge_to"`
	SignalBond        string `xml:"signal_bond"`
	Duration          string `xml:"duration"`
	Billsec           string `xml:"billsec"`
	ProgressSec       string `xml:"progresssec"`
	ProgressMediaSec  string `xml:"progress_mediasec"`
	// Milliseconds from the call's start to ringing, early media and answer.
	ProgressMsec      string `xml:"progressmsec"`
	ProgressMediaMsec string `xml:"progress_mediamsec"`
	AnswerMsec        string `xml:"answermsec"`
	// Call quality FreeSWITCH works out from the received audio (1 to 5).
	AudioInMOS string `xml:"rtp_audio_in_mos"`
	// Packets received and skipped (lost or too late), the codec in use and
	// the address the audio came from.
	AudioInPackets string `xml:"rtp_audio_in_media_packet_count"`
	AudioInSkipped string `xml:"rtp_audio_in_skip_packet_count"`
	Codec          string `xml:"rtp_use_codec_name"`
	RemoteMediaIP  string `xml:"remote_media_ip"`
	RecordPath     string `xml:"record_path"`
	Context        string `xml:"context"`
	SIPProfileName string `xml:"sofia_profile_name"`
	GatewayName    string `xml:"sip_gateway_name"`
	// A phone or app signed in under its own name (d_<mac>): the extension
	// it calls as, from the directory.
	LinkedExtension         string `xml:"linked_extension"`
	EffectiveCallerIDNumber string `xml:"effective_caller_id_number"`
	EffectiveCallerIDName   string `xml:"effective_caller_id_name"`
	// A call the PBX placed itself (originate, e.g. a fax being sent): its
	// caller profile holds the number dialled on both sides, and the
	// caller ID it was sent with is here.
	OriginationCallerIDNumber string `xml:"origination_caller_id_number"`
	OriginationCallerIDName   string `xml:"origination_caller_id_name"`
	// Set by the dialplan's outbound routes before they bridge.
	RouteName    string `xml:"callsign_route"`
	RouteGateway string `xml:"callsign_gateway"`
	RouteSentAs  string `xml:"callsign_route_dest"`
	RouteClass   string `xml:"callsign_route_class"`
	Called       string `xml:"callsign_called"`
	DialedUser   string `xml:"dialed_user"`         // who was rung, once they answer
	CodeAsked    string `xml:"callsign_code_asked"` // models.CodeAskedVar
	// Billing: the extension's or number's account code, and the time
	// this side had the call on hold.
	// Set on a call placed on request (POST /v1/calls, click-to-call).
	CallRequestID    string `xml:"callsign_call_id"`
	AccountCode      string `xml:"accountcode"`
	HoldAccumSeconds string `xml:"hold_accum_seconds"`
	CallcenterQueue  string `xml:"cc_queue"`
	// When the caller joined the queue and an agent answered (the caller's
	// leg only), and the number a queue callback rang.
	QueueJoinedEpoch   string `xml:"cc_queue_joined_epoch"`
	QueueAnsweredEpoch string `xml:"cc_queue_answered_epoch"`
	// How the caller left it, and with whom.
	QueueTerminatedEpoch string `xml:"cc_queue_terminated_epoch"`
	QueueCanceledEpoch   string `xml:"cc_queue_canceled_epoch"`
	QueueCancelReason    string `xml:"cc_cancel_reason"`
	QueueAgent           string `xml:"cc_agent"`
	QueueCallback        string `xml:"queue_callback"`       // models.CallbackVar
	CallerRule           string `xml:"callsign_caller_rule"` // models.CallerRuleVar
	InboundNumber        string `xml:"inbound_number"`       // the tenant's number that was called
	// Set by the conference and by a fax being received.
	ConferenceUUID string `xml:"conference_uuid"`
	FaxResult      string `xml:"fax_result_code"`
	LastAgent      string `xml:"callsign_last_agent"`  // models.LastAgentVar
	QueueSince     string `xml:"callsign_queue_since"` // models.QueueSinceVar
	// The call block rule that refused the call (models.CallBlockVar).
	CallBlock       string `xml:"callsign_call_block"`
	LinesFull       string `xml:"callsign_lines_full"` // models.LinesFullVar
	CallsFull       string `xml:"callsign_calls_full"` // models.CallsFullVar
	MaxCalls        string `xml:"callsign_max_calls"`  // models.MaxCallsVar
	SIPResponseCode string `xml:"sip_term_status"`
	// Who ended the call: recv_bye (the caller), send_bye, recv_cancel...
	HangupDisposition string `xml:"sip_hangup_disposition"`

	// Timestamps (seconds and microseconds since the epoch)
	StartEpoch   string `xml:"start_epoch"`
	StartUepoch  string `xml:"start_uepoch"`
	AnswerEpoch  string `xml:"answer_epoch"`
	AnswerUepoch string `xml:"answer_uepoch"`
	BridgeEpoch  string `xml:"bridge_epoch"`
	BridgeUepoch string `xml:"bridge_uepoch"`
	EndEpoch     string `xml:"end_epoch"`
	EndUepoch    string `xml:"end_uepoch"`
}

type XMLCallflow struct {
	Dialplan      string           `xml:"dialplan,attr"`
	CallerProfile XMLCallerProfile `xml:"caller_profile"`
	Times         XMLTimes         `xml:"times"`
}

type XMLCallerProfile struct {
	CallerIDName      string `xml:"caller_id_name"`
	CallerIDNumber    string `xml:"caller_id_number"`
	DestinationNumber string `xml:"destination_number"`
	UUID              string `xml:"uuid"`
	Context           string `xml:"context"`
}

type XMLTimes struct {
	CreatedTime        string `xml:"created_time"`
	ProfileCreatedTime string `xml:"profile_created_time"`
	AnsweredTime       string `xml:"answered_time"`
	BridgeTime         string `xml:"bridged_time"`
	HangupTime         string `xml:"hangup_time"`
}

// HandleXMLCDR processes incoming CDR posts from FreeSWITCH mod_xml_cdr
// POST /freeswitch/cdr
//
// xml_cdr.conf (served by buildXMLCDRConfig) uses encode=true, so the body is
// application/x-www-form-urlencoded "cdr=<url-encoded xml>". A raw XML body
// (encode=false) is accepted too.
func (h *FSHandler) HandleXMLCDR(c *fiber.Ctx) error {
	cdrXML := c.FormValue("cdr")
	if cdrXML == "" {
		cdrXML = extractCDRBody(string(c.Body()))
	}
	if cdrXML == "" {
		log.Warn("CDR: empty request body")
		return c.SendStatus(http.StatusBadRequest)
	}

	xmlCDR, err := parseXMLCDR(cdrXML)
	if err != nil {
		log.Warnf("CDR: failed to parse XML: %v", err)
		return c.SendStatus(http.StatusBadRequest)
	}

	// The wait began when the agent they last dealt with rang.
	if v := &xmlCDR.Variables; parseInt(v.QueueSince) > 0 && parseInt(v.QueueJoinedEpoch) > parseInt(v.QueueSince) {
		v.QueueJoinedEpoch = v.QueueSince
	}
	// An agent rung ahead of the queue answers outside mod_callcenter, which
	// would have set this.
	if v := &xmlCDR.Variables; v.LastAgent != "" && parseInt(v.QueueAnsweredEpoch) < parseInt(v.QueueJoinedEpoch) && parseInt(v.BridgeEpoch) > 0 {
		v.QueueAnsweredEpoch = v.BridgeEpoch
	}

	// Convert to CallRecord
	record := h.xmlToCallRecord(xmlCDR)
	if id := urlDecode(xmlCDR.Variables.CallRequestID); record.Extension == "" && id != "" && id == record.UUID.String() {
		// The PBX rang their phone for them, so it signed in to nothing.
		h.DB.Model(&models.CallRequest{}).Where("tenant_id = ? AND uuid = ?", record.TenantID, id).
			Limit(1).Pluck("from_extension", &record.Extension)
	}
	if record.TenantID != 0 && record.Extension != "" {
		var ext models.Extension
		if h.DB.Select("id").Where("tenant_id = ? AND extension = ?", record.TenantID, record.Extension).First(&ext).Error == nil {
			record.ExtensionID = ext.ID
		}
	}

	record.AnsweredBy = h.answeredBy(record, xmlCDR.Variables)

	// mod_xml_cdr retries when a post fails or times out, so the same call
	// can arrive twice: acknowledge a duplicate instead of failing on the
	// unique uuid index (which would only make it retry again).
	var existing int64
	h.DB.Model(&models.CallRecord{}).Where("uuid = ?", record.UUID).Count(&existing)
	if existing > 0 {
		log.WithField("uuid", record.UUID).Debug("CDR: duplicate post ignored")
		return c.SendStatus(http.StatusOK)
	}

	// Save to PostgreSQL
	if err := h.DB.Create(record).Error; err != nil {
		log.Errorf("CDR: database save failed: %v", err)
		return c.SendStatus(http.StatusInternalServerError)
	}

	log.WithFields(log.Fields{
		"uuid":     record.UUID,
		"tenant":   record.TenantID,
		"caller":   record.CallerIDNumber,
		"dest":     record.DestinationNumber,
		"duration": record.Duration,
		"hangup":   record.HangupCause,
	}).Info("CDR: received and stored")
	models.CloseQueueVisit(h.DB, record.TenantID, record.UUID.String(), queueVisitEnd(xmlCDR.Variables))

	completeCallRecordings(h.DB, record)
	if ref := xmlCDR.Variables.CallBlock; ref != "" && record.TenantID != 0 {
		models.CountCallBlock(h.DB, record.TenantID, ref, record.StartTime)
	}
	h.recordCallJourney(record, xmlCDR)
	PublishCDR(h.DB, record, events.CDRCreated)
	// By the number, not the class: a call no route could carry is
	// recorded as internal, and people need to know of it all the more.
	if h.OnEmergency != nil && record.TenantID != 0 && record.Direction != models.CallDirectionInbound &&
		models.ReachesEmergency(h.DB, record.TenantID, record.DestinationNumber) {
		go h.OnEmergency(record)
	}
	// The caller's own leg, and not one that was blocked or did what it came
	// for without a person.
	if v := xmlCDR.Variables; h.OnMissed != nil && record.TenantID != 0 && v.InboundNumber != "" && v.Direction == "inbound" &&
		v.CallBlock == "" && v.ConferenceUUID == "" && v.FaxResult == "" && record.NobodyAnswered(strings.HasPrefix(v.HangupDisposition, "recv_")) {
		go h.OnMissed(record, urlDecode(v.InboundNumber))
	}
	// The first leg of a call placed on request closes the request.
	if id := urlDecode(xmlCDR.Variables.CallRequestID); id != "" && id == record.UUID.String() {
		callrequest.Ended(h.DB, record.TenantID, id, record.HangupCause, parseInt(xmlCDR.Variables.Billsec))
		broadcast.Ended(h.DB, record.TenantID, id, parseInt(xmlCDR.Variables.Billsec))
		_, agent := queueWait(xmlCDR.Variables)
		queuecallback.Ended(h.DB, record.TenantID, id, record.HangupCause, parseInt(xmlCDR.Variables.Billsec), agent, time.Now())
	}

	// Return 200 OK to indicate successful receipt
	return c.SendStatus(http.StatusOK)
}

// extractCDRBody returns the CDR XML from a raw request body: plain XML, or a
// form body ("cdr=...") / URL-encoded XML that was not parsed as a form.
func extractCDRBody(body string) string {
	body = strings.TrimSpace(body)
	if body == "" || strings.HasPrefix(body, "<") {
		return body
	}
	if vals, err := url.ParseQuery(body); err == nil && vals.Get("cdr") != "" {
		return vals.Get("cdr")
	}
	if decoded, err := url.QueryUnescape(body); err == nil {
		return decoded
	}
	return body
}

// parseXMLCDR parses the XML CDR document. Variable values inside it are still
// URL-encoded by FreeSWITCH; they are decoded field by field, never as a whole
// document (a decoded "&" or "<" in a caller name would break the XML).
func parseXMLCDR(cdrXML string) (*XMLCDRData, error) {
	var xmlCDR XMLCDRData
	if err := xml.Unmarshal([]byte(cdrXML), &xmlCDR); err != nil {
		return nil, err
	}
	return &xmlCDR, nil
}

// resolveTenantID returns the tenant for a CDR: the tenant_id channel variable
// when it names a tenant, else the tenant whose domain matches domain_name
// (or dialed_domain). Returns 0 when nothing matches; the record is then
// stored unattributed rather than guessed.
func (h *FSHandler) resolveTenantID(vars XMLVariables) uint {
	if id := parseUint(vars.TenantID); id != 0 {
		if h.DB == nil {
			return id
		}
		var count int64
		h.DB.Model(&models.Tenant{}).Where("id = ?", id).Count(&count)
		if count > 0 {
			return id
		}
	}
	if h.DB != nil {
		for _, d := range []string{vars.DomainName, vars.DialedDomain} {
			domain := strings.ToLower(strings.TrimSpace(urlDecode(d)))
			if domain == "" {
				continue
			}
			var tenant models.Tenant
			if h.DB.Select("id").Where("LOWER(domain) = ?", domain).Limit(1).Find(&tenant).RowsAffected > 0 {
				return tenant.ID
			}
		}
	}
	return 0
}

// cdrTimes picks the call timestamps: the *_uepoch / *_epoch channel
// variables first, then the <callflow><times> blocks. FreeSWITCH lists the
// current caller profile first and earlier ones (before transfers) after, so
// start/answer/bridge take the earliest value and hangup the latest.
func cdrTimes(x *XMLCDRData) (start, answer, bridge, end time.Time) {
	v := x.Variables
	pick := func(uepoch, epoch string) time.Time {
		if t := parseMicroseconds(uepoch); !t.IsZero() {
			return t
		}
		if s := parseInt(epoch); s > 0 {
			return time.Unix(int64(s), 0)
		}
		return time.Time{}
	}
	start = pick(v.StartUepoch, v.StartEpoch)
	answer = pick(v.AnswerUepoch, v.AnswerEpoch)
	bridge = pick(v.BridgeUepoch, v.BridgeEpoch)
	end = pick(v.EndUepoch, v.EndEpoch)

	earliest := func(cur time.Time, s string) time.Time {
		t := parseMicroseconds(s)
		if t.IsZero() || (!cur.IsZero() && !t.Before(cur)) {
			return cur
		}
		return t
	}
	var cfStart, cfAnswer, cfBridge, cfEnd time.Time
	for _, cf := range x.Callflow {
		cfStart = earliest(cfStart, cf.Times.CreatedTime)
		cfAnswer = earliest(cfAnswer, cf.Times.AnsweredTime)
		cfBridge = earliest(cfBridge, cf.Times.BridgeTime)
		if t := parseMicroseconds(cf.Times.HangupTime); t.After(cfEnd) {
			cfEnd = t
		}
	}
	if start.IsZero() {
		start = cfStart
	}
	if answer.IsZero() {
		answer = cfAnswer
	}
	if bridge.IsZero() {
		bridge = cfBridge
	}
	if end.IsZero() {
		end = cfEnd
	}
	return
}

// xmlToCallRecord converts XML CDR to CallRecord model
func (h *FSHandler) xmlToCallRecord(xmlCDR *XMLCDRData) *models.CallRecord {
	vars := xmlCDR.Variables

	// Parse UUID
	callUUID, err := uuid.Parse(urlDecode(vars.UUID))
	if err != nil {
		callUUID = uuid.New()
	}

	tenantID := h.resolveTenantID(vars)
	if tenantID == 0 {
		log.WithFields(log.Fields{
			"uuid":   urlDecode(vars.UUID),
			"domain": urlDecode(vars.DomainName),
		}).Warn("CDR: no tenant_id and domain_name matches no tenant; storing unattributed (tenant_id=0)")
	}

	startTime, answerT, bridgeT, endT := cdrTimes(xmlCDR)
	coded := vars.CodeAsked == "true"
	if coded {
		answerT = bridgeT // ours, to ask for a code, isn't the far end's
	}
	if startTime.IsZero() {
		startTime = time.Now()
	}
	var answerTime, bridgeTime, endTime *time.Time
	if !answerT.IsZero() {
		answerTime = &answerT
	}
	if !bridgeT.IsZero() {
		bridgeTime = &bridgeT
	}
	if !endT.IsZero() {
		endTime = &endT
	}

	// Durations: FreeSWITCH's own values, computed from the times if absent
	duration := parseInt(vars.Duration)
	if vars.Duration == "" && endTime != nil {
		duration = int(endTime.Sub(startTime).Seconds())
	}
	billableSec := parseInt(vars.Billsec)
	if coded {
		billableSec = 0
	}
	if (coded || vars.Billsec == "") && endTime != nil && answerTime != nil {
		billableSec = int(endTime.Sub(*answerTime).Seconds())
	}
	progressSec := parseInt(vars.ProgressSec)
	progressMedia := parseInt(vars.ProgressMediaSec)
	pdd := postDialDelay(vars)
	if coded {
		pdd = 0 // mostly the time it took to enter the code
	}

	// Check for recording
	recorded := vars.RecordPath != ""

	// Check for queue
	queue := vars.CallcenterQueue != ""

	// Parse SIP code
	sipCode := parseInt(vars.SIPResponseCode)

	// Caller and destination are rarely channel variables; they live in the
	// caller profiles. FreeSWITCH lists callflows newest first, so the last one
	// is what the call started as (the dialed number before any transfer).
	callerName, callerNum, destNum := urlDecode(vars.CallerIDName), urlDecode(vars.CallerIDNumber), urlDecode(vars.DestinationNumber)
	callContext := urlDecode(vars.Context)
	if n := len(xmlCDR.Callflow); n > 0 {
		first := xmlCDR.Callflow[n-1].CallerProfile
		// Caller profiles are plain text, not URL-encoded.
		if callerName == "" {
			callerName = first.CallerIDName
		}
		if callerNum == "" {
			callerNum = first.CallerIDNumber
		}
		if destNum == "" {
			destNum = first.DestinationNumber
		}
		// Where the call entered: "public" for a call on a number.
		if callContext == "" {
			callContext = first.Context
		}
	}

	// A phone or app that signs in under its own name sends that as its
	// number; record the extension it calls as, as the callee saw it.
	if eff := urlDecode(vars.EffectiveCallerIDNumber); urlDecode(vars.LinkedExtension) != "" && eff != "" &&
		!phoneNumberish.MatchString(callerNum) {
		if n := urlDecode(vars.EffectiveCallerIDName); n != "" && (callerName == "" || callerName == callerNum) {
			callerName = n
		}
		callerNum = eff
	}

	// A queue callback carries the number rung as its caller_id_number, for
	// the agent's phone; the call came from the tenant's number.
	if orig := urlDecode(vars.OriginationCallerIDNumber); orig != "" && (callerNum == destNum || vars.QueueCallback != "") {
		callerNum = orig
		callerName = urlDecode(vars.OriginationCallerIDName)
	}

	gateway := urlDecode(vars.GatewayName)
	if gateway == "" {
		gateway = urlDecode(vars.RouteGateway) // the carrier refused: no sip_gateway_name
	}
	// The PBX's direction, not the FreeSWITCH leg's.
	direction := models.CallDirectionOf(urlDecode(vars.CallDirection), callContext,
		gateway, urlDecode(vars.LastBridgeTo), callerNum, destNum)
	outboundRoute := ""
	if direction == models.CallDirectionOutbound {
		outboundRoute = urlDecode(vars.RouteName)
	}

	return &models.CallRecord{
		UUID:              callUUID,
		TenantID:          tenantID,
		CallerIDName:      callerName,
		CallerIDNumber:    callerNum,
		DestinationNumber: destNum,
		DialedNumber:      urlDecode(vars.DialedNumber),
		AlegUUID:          urlDecode(vars.UUID),
		BlegUUID:          urlDecode(vars.SignalBond),
		BridgedTo:         urlDecode(vars.LastBridgeTo),
		StartTime:         startTime,
		AnswerTime:        answerTime,
		BridgeTime:        bridgeTime,
		EndTime:           endTime,
		Duration:          duration,
		BillableSec:       billableSec,
		ProgressSec:       progressSec,
		ProgressMedia:     progressMedia,
		Direction:         direction,
		Context:           callContext,
		HangupCause:       urlDecode(vars.HangupCause),
		SIPCode:           sipCode,
		GatewayName:       gateway,
		SIPProfileName:    urlDecode(vars.SIPProfileName),
		OutboundRoute:     outboundRoute,
		CallClass:         models.CallClassOf(models.TenantCountry(h.DB, tenantID), direction, urlDecode(vars.RouteClass), cmp.Or(urlDecode(vars.Called), destNum)),
		AccountCode:       urlDecode(vars.AccountCode),
		HoldSeconds:       parseInt(vars.HoldAccumSeconds),
		PDDMs:             pdd,
		MOS:               parseMOS(vars.AudioInMOS),
		PacketsIn:         max(parseInt(vars.AudioInPackets), 0),
		PacketsLost:       max(parseInt(vars.AudioInSkipped), 0),
		Codec:             urlDecode(vars.Codec),
		RemoteMediaIP:     urlDecode(vars.RemoteMediaIP),
		Recorded:          recorded,
		RecordingPath:     urlDecode(vars.RecordPath),
		Queue:             queue,
		QueueName:         models.QueueOfSwitch(urlDecode(vars.CallcenterQueue)),
		QueueWaitSec:      queueWaited(vars),
		Extension:         recordExtension(vars),
	}
}

// queueWait is how long the caller waited for the agent who answered; ok is
// false when none did. A caller sent on to a second queue has the first
// one's answer from before they joined.
func queueWait(vars XMLVariables) (sec int, ok bool) {
	joined, answered := parseInt(vars.QueueJoinedEpoch), parseInt(vars.QueueAnsweredEpoch)
	if joined <= 0 || answered < joined {
		return 0, false
	}
	return answered - joined, true
}

// queueVisitEnd is how the caller's time in the last queue ended.
func queueVisitEnd(vars XMLVariables) models.QueueVisitEnd {
	agent, _, _ := strings.Cut(urlDecode(vars.QueueAgent), "@")
	e := models.QueueVisitEnd{Reason: vars.QueueCancelReason, Agent: agent,
		Joined: parseInt(vars.QueueJoinedEpoch), Answered: parseInt(vars.QueueAnsweredEpoch),
		Terminated: parseInt(vars.QueueTerminatedEpoch), Ended: parseInt(vars.EndEpoch)}
	if left := parseInt(vars.QueueCanceledEpoch); left >= e.Joined && e.Answered < e.Joined {
		e.Ended = left
	}
	return e
}

// queueWaited is queueWait for the call record. Someone rung back waited on
// hold for hardly any time, which says nothing of the queue.
func queueWaited(vars XMLVariables) *int {
	sec, ok := queueWait(vars)
	if !ok || vars.QueueCallback != "" {
		return nil
	}
	return &sec
}

// answeredBy is the extension that picked the call up. FreeSWITCH copies who
// it rang onto the caller's leg when they answer; a queue names its agent.
func (h *FSHandler) answeredBy(r *models.CallRecord, vars XMLVariables) string {
	if r.BridgeTime == nil || r.TenantID == 0 {
		return ""
	}
	user := urlDecode(vars.DialedUser)
	if user == "" && parseInt(vars.QueueAnsweredEpoch) > 0 {
		user, _, _ = strings.Cut(urlDecode(vars.QueueAgent), "@")
	}
	return models.AuthenticatedExtension(h.DB, r.TenantID, user)
}

// recordExtension is the extension the call belongs to. A browser or app
// client signs in under its own SIP name (web_1001_…), and carries the
// extension it belongs to as linked_extension.
func recordExtension(vars XMLVariables) string {
	if linked := urlDecode(vars.LinkedExtension); linked != "" {
		return linked
	}
	return urlDecode(vars.Extension)
}

// urlDecode decodes a CDR variable. FreeSWITCH encodes them with %XX
// (%2B for +, %20 for space), so a literal + stays a + (QueryUnescape
// turned +44… into " 44…").
// phoneNumberish: a caller number that is a real number, not a SIP login.
var phoneNumberish = regexp.MustCompile(`^\+?[0-9*#]+$`)

func urlDecode(s string) string {
	if decoded, err := url.PathUnescape(s); err == nil {
		return decoded
	}
	return s
}

func parseInt(s string) int {
	i, _ := strconv.Atoi(urlDecode(s))
	return i
}

func parseUint(s string) uint {
	i, _ := strconv.ParseUint(urlDecode(s), 10, 32)
	return uint(i)
}

// parseMicroseconds parses FreeSWITCH microsecond timestamps
func parseMicroseconds(s string) time.Time {
	s = urlDecode(s)
	if s == "" || s == "0" {
		return time.Time{}
	}
	microseconds, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return time.Time{}
	}
	seconds := microseconds / 1000000
	nanos := (microseconds % 1000000) * 1000
	return time.Unix(seconds, nanos)
}

// completeCallRecordings finishes the recordings of a call once its CDR is
// stored: end time, duration (billable seconds) and the CDR they belong to.
// A recording of a call that never connected has no audio, so its row (and
// any empty file) goes: automatic recordings only write once the call is
// answered and bridged. Recordings on demand are only made of answered calls
// and end on their own (esl.FinishRecording); here they get the call record,
// and an end if theirs was missed.
func completeCallRecordings(db *gorm.DB, cdr *models.CallRecord) {
	if cdr.AlegUUID == "" {
		return
	}
	var recs []models.CallRecording
	if err := db.Where("call_uuid = ? AND trigger <> ?", cdr.AlegUUID, models.RecordingOnDemand).Find(&recs).Error; err != nil {
		log.WithError(err).WithField("uuid", cdr.AlegUUID).Warn("CDR: failed to load call recordings")
		return
	}
	linkOnDemandRecordings(db, cdr)
	if len(recs) == 0 {
		// Recorded by the dialplan (outbound routes), not by call control:
		// there's no row yet, so make one from the CDR.
		if rec := recordingFromCDR(db, cdr); rec != nil {
			if err := db.Create(rec).Error; err != nil {
				log.WithError(err).WithField("uuid", cdr.AlegUUID).Warn("CDR: failed to save dialplan recording")
			} else {
				transcribeRecording(db, rec)
			}
		}
		return
	}
	for i := range recs {
		rec := &recs[i]
		noAudio := cdr.AnswerTime == nil || (rec.Notes == "auto" && cdr.BridgeTime == nil)
		if noAudio {
			if err := db.Unscoped().Delete(rec).Error; err != nil {
				log.WithError(err).WithField("recording", rec.ID).Warn("CDR: failed to drop unanswered recording")
				continue
			}
			removeRecordingFile(rec.FilePath)
			continue
		}

		end := time.Now()
		if cdr.EndTime != nil {
			end = *cdr.EndTime
		}
		updates := map[string]interface{}{
			"end_time":       end,
			"duration":       cdr.BillableSec,
			"call_record_id": cdr.ID,
		}
		if fi, err := os.Stat(rec.FilePath); err == nil {
			updates["file_size"] = fi.Size()
		}
		if err := db.Model(rec).Updates(updates).Error; err != nil {
			log.WithError(err).WithField("recording", rec.ID).Warn("CDR: failed to complete call recording")
			continue
		}
		transcribeRecording(db, rec)
	}
}

// recordingEndGrace is how long after a call record the end of a recording on
// demand may still arrive: the recorded leg can hang up just after the
// caller's.
var recordingEndGrace = 3 * time.Second

// linkOnDemandRecordings ties the recordings made during a call to its call
// record and queues their transcripts.
func linkOnDemandRecordings(db *gorm.DB, cdr *models.CallRecord) {
	var recs []models.CallRecording
	if err := db.Where("trigger = ? AND call_record_id = 0 AND (call_uuid = ? OR leg_uuid = ?)",
		models.RecordingOnDemand, cdr.AlegUUID, cdr.AlegUUID).Find(&recs).Error; err != nil {
		log.WithError(err).WithField("uuid", cdr.AlegUUID).Warn("CDR: failed to load recordings on demand")
		return
	}
	now := time.Now()
	for i := range recs {
		rec := &recs[i]
		// By this clock, which the start is from, and no longer than the
		// call, whose record can come late.
		end := now
		if last := rec.StartTime.Add(time.Duration(cdr.Duration) * time.Second); end.After(last) {
			end = last
		}
		if err := db.Model(rec).Update("call_record_id", cdr.ID).Error; err != nil {
			log.WithError(err).WithField("recording", rec.ID).Warn("CDR: failed to link a recording on demand")
			continue
		}
		if !rec.InProgress {
			transcribeRecording(db, rec)
			continue
		}
		time.AfterFunc(recordingEndGrace, func() {
			esl.FinishRecording(db, rec.LegUUID, rec.FilePath, end)
			transcribeRecording(db, rec)
		})
	}
}

// transcribeRecording queues a finished recording for automatic
// transcription, when the tenant has it on for this call.
func transcribeRecording(db *gorm.DB, rec *models.CallRecording) {
	// A live transcript of the call goes with its recording from now on.
	if rec.Trigger != models.RecordingOnDemand { // which only has part of it
		models.LinkLiveTranscript(db, rec)
	}
	if _, err := transcription.Enqueue(db, transcription.Request{TenantID: rec.TenantID,
		SourceType: models.AISourceRecording, SourceID: rec.ID, Trigger: models.AITriggerAutomatic}); err != nil {
		log.WithError(err).WithField("recording", rec.ID).Warn("CDR: couldn't queue the recording's transcript")
	}
}

// removeRecordingFile deletes a recording file, only under the recordings
// root. Missing files are fine (FreeSWITCH may not have created one).
func removeRecordingFile(path string) {
	if path == "" {
		return
	}
	clean := filepath.Clean(path)
	if !strings.HasPrefix(clean, models.CallRecordingsRoot+string(filepath.Separator)) {
		return
	}
	if err := os.Remove(clean); err != nil && !os.IsNotExist(err) {
		log.WithError(err).WithField("path", clean).Debug("CDR: could not remove empty recording file")
	}
}

// recordingFromCDR builds the row for a call the dialplan recorded (the CDR
// has a record_path under the recordings root). Calls that were never
// answered have no audio: their file is removed and nil is returned.
func recordingFromCDR(db *gorm.DB, cdr *models.CallRecord) *models.CallRecording {
	path := filepath.Clean(cdr.RecordingPath)
	if cdr.RecordingPath == "" || cdr.TenantID == 0 ||
		!strings.HasPrefix(path, models.CallRecordingsRoot+string(filepath.Separator)) {
		return nil
	}
	if cdr.AnswerTime == nil {
		removeRecordingFile(path)
		return nil
	}
	start := time.Now()
	if cdr.AnswerTime != nil {
		start = *cdr.AnswerTime
	}
	end := time.Now()
	if cdr.EndTime != nil {
		end = *cdr.EndTime
	}
	days := models.RecordingRetentionDays(db, cdr.TenantID)
	rec := &models.CallRecording{
		TenantID:      cdr.TenantID,
		CallRecordID:  cdr.ID,
		CallUUID:      cdr.AlegUUID,
		Direction:     string(cdr.Direction),
		CallerNumber:  cdr.CallerIDNumber,
		CallerName:    cdr.CallerIDName,
		CalleeNumber:  cdr.DestinationNumber,
		StartTime:     start,
		EndTime:       end,
		Duration:      cdr.BillableSec,
		FileName:      filepath.Base(path),
		FilePath:      path,
		FileFormat:    strings.TrimPrefix(filepath.Ext(path), "."),
		SampleRate:    8000,
		Channels:      2,
		StorageType:   "local",
		RetentionDays: days,
		ExpiresAt:     start.AddDate(0, 0, days),
		Trigger:       models.RecordingAutomatic,
		Notes:         "auto",
	}
	var ext models.Extension
	if db.Select("id").Where("tenant_id = ? AND extension = ?", cdr.TenantID, cdr.CallerIDNumber).First(&ext).Error == nil {
		rec.ExtensionID = &ext.ID
	}
	if fi, err := os.Stat(path); err == nil {
		rec.FileSize = fi.Size()
	}
	return rec
}

// postDialDelay is how long the caller waited for the first sign of the
// call going through (ringing, early media or answer), in milliseconds;
// 0 when none came.
func postDialDelay(vars XMLVariables) int {
	best := 0
	for _, v := range []string{vars.ProgressMsec, vars.ProgressMediaMsec, vars.AnswerMsec} {
		if ms := parseInt(v); ms > 0 && (best == 0 || ms < best) {
			best = ms
		}
	}
	return best
}

// parseMOS reads FreeSWITCH's MOS (1 to 5); anything else is 0 (unknown).
func parseMOS(v string) float64 {
	// FreeSWITCH writes "nan" for a call with no audio: ParseFloat takes
	// it, and NaN fails every comparison, so test for the range instead.
	f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil || !(f >= 1 && f <= 5) {
		return 0
	}
	return math.Round(f*100) / 100
}
