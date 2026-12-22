package ivr

import (
	"callsign/models"
	"callsign/services/esl"
	"callsign/services/messaging"
	"callsign/utils/egress"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/fiorix/go-eventsocket/eventsocket"
	log "github.com/sirupsen/logrus"
)

const (
	ServiceName = "ivr"
)

// Service implements a custom IVR/Auto-Attendant engine using ESL
// Instead of FreeSWITCH mod_ivr, this walks the visual flow graph stored
// in IVRMenu.FlowData, executing each node via ESL commands.
type Service struct {
	*esl.BaseService
	messagingManager *messaging.Manager
}

// New creates a new IVR service
func New() *Service {
	return &Service{
		BaseService: esl.NewBaseService(ServiceName),
	}
}

// Init initializes the IVR service
func (s *Service) Init(manager *esl.Manager) error {
	if err := s.BaseService.Init(manager); err != nil {
		return err
	}
	log.Info("Custom IVR engine initialized")
	return nil
}

// SetMessagingManager sets the messaging manager for SMS sending
func (s *Service) SetMessagingManager(mgr *messaging.Manager) {
	s.messagingManager = mgr
}

// Handle processes incoming IVR call connections
func (s *Service) Handle(conn *esl.Call, ev *eventsocket.Event) {
	defer conn.Close()

	manager := s.Manager()
	if manager == nil {
		log.Error("IVR: manager not initialized")
		return
	}

	// The dispatcher has already sent "connect"; ev is its reply.
	uuid := ev.Get("Unique-Id")
	callerID := ev.Get("Caller-Caller-Id-Number")
	callerName := ev.Get("Caller-Caller-Id-Name")
	dest := ev.Get("Caller-Destination-Number")
	domain := ev.Get("Variable_domain_name")
	tenantIDStr := ev.Get("Variable_tenant_id")

	logger := log.WithFields(log.Fields{
		"uuid":     uuid,
		"caller":   callerID,
		"dest":     dest,
		"domain":   domain,
		"tenantID": tenantIDStr,
	})
	logger.Info("IVR: handling call")

	// myevents and linger are set up by esl.NewCall.

	// Answer the call
	conn.Execute("answer", "", true)

	// Look up the IVR menu by extension within the caller's tenant. Extensions
	// are only unique per tenant, so never look up without a tenant scope.
	var menu models.IVRMenu
	query := manager.DB.Where("ivr_menus.extension = ? AND ivr_menus.enabled = ?", dest, true)
	if tenantID, err := strconv.ParseUint(tenantIDStr, 10, 64); err == nil && tenantID > 0 {
		query = query.Where("ivr_menus.tenant_id = ?", tenantID)
	} else if domain != "" {
		query = query.Joins("JOIN tenants ON tenants.id = ivr_menus.tenant_id").
			Where("tenants.domain = ?", domain)
	} else {
		logger.Error("IVR: call has neither tenant_id nor domain_name; refusing unscoped menu lookup")
		conn.Execute("hangup", "", false)
		return
	}
	if err := query.Preload("Options").First(&menu).Error; err != nil {
		logger.Errorf("IVR: no menu found for %s", dest)
		conn.Execute("playback", "ivr/ivr-invalid_entry.wav", true)
		conn.Execute("hangup", "", false)
		return
	}

	logger = logger.WithField("ivr_menu", menu.Name)
	logger.Info("IVR: found menu, executing flow")

	// Build execution context
	ctx := &flowContext{
		conn:       conn,
		manager:    manager,
		menu:       &menu,
		uuid:       uuid,
		callerID:   callerID,
		callerName: callerName,
		dest:       dest,
		domain:     domain,
		logger:     logger,
		variables:  make(map[string]string),
	}

	// Set standard channel variables
	ctx.variables["caller_id"] = callerID
	ctx.variables["caller_name"] = callerName
	ctx.variables["destination"] = dest
	ctx.variables["domain"] = domain
	ctx.variables["ivr_name"] = menu.Name

	// Execute the flow graph if we have flow data
	if len(menu.FlowData.Nodes) > 0 {
		s.executeFlowGraph(ctx)
	} else {
		// Fallback: execute traditional IVR from menu options
		s.executeLegacyIVR(ctx)
	}
}

// flowContext holds the execution state for a flow graph
type flowContext struct {
	conn       *esl.Call
	manager    *esl.Manager
	menu       *models.IVRMenu
	nodeConfig map[string]interface{}
	uuid       string
	callerID   string
	callerName string
	dest       string
	domain     string
	logger     *log.Entry
	variables  map[string]string
}

// executeFlowGraph walks the visual flow graph, executing each node
func (s *Service) executeFlowGraph(ctx *flowContext) {
	nodes := ctx.menu.FlowData.Nodes
	connections := ctx.menu.FlowData.Connections

	// Build node map and adjacency list
	nodeMap := make(map[string]*models.IVRFlowNode)
	for i := range nodes {
		nodeMap[nodes[i].ID] = &nodes[i]
	}

	// Build connection map: sourceID+output → targetID
	connMap := make(map[string]string) // "nodeId:output" → targetNodeId
	for _, c := range connections {
		key := c.SourceID + ":" + c.SourceOutput
		connMap[key] = c.TargetID
	}

	// Find the start node — look for ivr_start type, or first node
	var currentNode *models.IVRFlowNode
	for id, node := range nodeMap {
		if node.Type == "ivr_start" {
			currentNode = nodeMap[id]
			break
		}
	}
	if currentNode == nil && len(nodes) > 0 {
		currentNode = &nodes[0]
	}
	if currentNode == nil {
		ctx.logger.Warn("IVR: no start node found in flow")
		ctx.conn.Execute("hangup", "", false)
		return
	}

	// Walk the graph (max 100 steps to prevent infinite loops)
	for step := 0; step < 100 && currentNode != nil; step++ {
		ctx.logger.WithFields(log.Fields{
			"step":      step,
			"node_id":   currentNode.ID,
			"node_type": currentNode.Type,
		}).Debug("IVR: executing node")

		output := s.executeNode(ctx, currentNode)

		if output == "__hangup__" || output == "" {
			break
		}

		// Find next node via connection
		nextID, ok := nextNodeID(connMap, currentNode.ID, output)
		if ok {
			currentNode = nodeMap[nextID]
		} else {
			ctx.logger.WithField("output", output).Debug("IVR: no connection for output, ending flow")
			currentNode = nil
		}
	}

	// If we fell through without hanging up, hang up
	ctx.conn.Execute("hangup", "", false)
}

// outputFallbacks is where an output goes when its own port isn't
// connected: a menu key without a connection follows "match", a holiday
// follows "nomatch".
func outputFallbacks(output string) []string {
	out := []string{output}
	switch {
	case strings.HasPrefix(output, models.IVROptionPortPrefix):
		out = append(out, "match")
	case output == models.TimeStateHoliday:
		out = append(out, models.TimeStateNoMatch)
	}
	return append(out, "next", "")
}

// nextNodeID finds the node an output leads to.
func nextNodeID(connMap map[string]string, nodeID, output string) (string, bool) {
	for _, o := range outputFallbacks(output) {
		if id, ok := connMap[nodeID+":"+o]; ok {
			return id, true
		}
	}
	return "", false
}

// executeNode executes a single flow node and returns the output port name
func (s *Service) executeNode(ctx *flowContext, node *models.IVRFlowNode) string {
	config := node.Config
	if config == nil {
		config = map[string]interface{}{}
	}

	switch node.Type {
	case "ivr_start":
		return "next"

	case "gather":
		return s.nodeGather(ctx, config)

	case "play_audio":
		return s.nodePlayAudio(ctx, config)

	case "play_tts":
		return s.nodePlayTTS(ctx, config)

	case "say_digits":
		return s.nodeSayDigits(ctx, config)

	case "web_request":
		return s.nodeWebRequest(ctx, config)

	case "send_sms":
		return s.nodeSendSMS(ctx, config)

	case "condition":
		return s.nodeCondition(ctx, config)

	case "set_variable":
		return s.nodeSetVariable(ctx, config)

	case models.IVRNodeTimeCondition:
		return s.nodeTimeCondition(ctx, config)

	case models.IVRNodeTransfer, "extension", "queue", "ring_group", "ivr_menu", "external", "voicemail":
		destType, target, _ := models.IVRNodeDestination(node)
		if destType == models.DestVoicemail && target == "" {
			target = ctx.dest // older nodes: the called number's mailbox
		}
		s.sendTo(ctx, destType, target)
		return "__hangup__"

	case "speech":
		return s.nodeSpeech(ctx, config)

	case "database":
		return s.nodeDatabase(ctx, node)

	case "hangup":
		ctx.conn.Execute("hangup", "", false)
		return "__hangup__"

	default:
		ctx.logger.Warnf("IVR: unknown node type: %s", node.Type)
		return "next"
	}
}

// =====================
// Node Implementations
// =====================

// nodeGather is a menu: it plays a prompt, collects digits and routes them.
//
// With options configured, a key with a destination sends the call there,
// a key without one follows its own port (opt_<digits>, or "match"), and
// any other entry is invalid — unless direct dial is on and the digits are
// one of the tenant's extensions. Without options any entry accepted by the
// valid pattern follows "match". Invalid entries and timeouts are retried
// up to their own limits (maxRetries, maxTimeouts) before the invalid or
// timeout port is taken.
func (s *Service) nodeGather(ctx *flowContext, config map[string]interface{}) string {
	minDigits := clamp(models.IVRConfigInt(config, "minDigits", 1), 1, 20)
	maxDigits := clamp(models.IVRConfigInt(config, "maxDigits", 1), minDigits, 20)
	timeout := clamp(models.IVRConfigInt(config, "timeout", 10), 1, 60)
	interDigit := clamp(models.IVRConfigInt(config, "interDigitTimeout", 2000), 500, 10000)
	maxRetries := clamp(models.IVRConfigInt(config, "maxRetries", 3), 1, 10)
	maxTimeouts := clamp(models.IVRConfigInt(config, "maxTimeouts", 3), 1, 10)
	terminator := getConfigStr(config, "terminator", "#")
	if terminator == "" {
		terminator = "none"
	}
	validPattern := getConfigStr(config, "validPattern", "")
	directDial := getConfigBool(config, "directDial", false)
	options := models.IVRGatherOptions(config)
	invalidSound := s.audio(ctx, getConfigStr(config, "invalidSound", ""))
	if invalidSound == "" {
		invalidSound = "ivr/ivr-that_was_an_invalid_entry.wav"
	}
	timeoutSound := s.audio(ctx, getConfigStr(config, "timeoutSound", ""))

	// Options longer than maxDigits could never be entered.
	for _, o := range options {
		if len(o.Digits) > maxDigits {
			maxDigits = len(o.Digits)
		}
	}

	prompt := s.gatherPrompt(ctx, config, false)
	invalids, timeouts := 0, 0
	for attempt := 0; attempt < maxRetries+maxTimeouts; attempt++ {
		file := prompt
		if attempt > 0 && getConfigBool(config, "loopPrompt", true) {
			file = s.gatherPrompt(ctx, config, true)
		} else if attempt > 0 {
			file = "silence_stream://250"
		}

		digits, err := s.collectDigits(ctx, file, minDigits, maxDigits, timeout, interDigit, terminator)
		if err != nil {
			ctx.logger.Errorf("IVR gather: call ended: %v", err)
			return "__hangup__"
		}

		if digits == "" {
			timeouts++
			if timeouts >= maxTimeouts {
				return "timeout"
			}
			if timeoutSound != "" {
				ctx.conn.Execute("playback", timeoutSound, true)
			}
			continue
		}

		ctx.variables["caller_input"] = digits
		ctx.variables["gathered_digits"] = digits

		if port, handled := s.routeGatherInput(ctx, options, directDial, validPattern, digits); handled {
			ctx.logger.WithFields(log.Fields{"digits": digits, "port": port}).Info("IVR: menu input")
			return port
		}

		invalids++
		ctx.logger.WithField("digits", digits).Info("IVR: invalid menu input")
		if invalids >= maxRetries {
			return "invalid"
		}
		ctx.conn.Execute("playback", invalidSound, true)
	}
	return "timeout"
}

// routeGatherInput decides what an entry does. handled is false for an
// invalid entry; port "__hangup__" means the call was sent elsewhere.
func (s *Service) routeGatherInput(ctx *flowContext, options []models.IVRGatherOption, directDial bool, validPattern, digits string) (port string, handled bool) {
	for _, o := range options {
		if o.Digits != digits {
			continue
		}
		if o.DestType == "" {
			return models.IVROptionPortPrefix + digits, true
		}
		s.sendTo(ctx, o.DestType, o.DestTarget)
		return "__hangup__", true
	}
	if directDial {
		if _, ok := models.ResolveDestinationExtension(ctx.manager.DB, ctx.menu.TenantID, models.DestExtension, digits); ok {
			s.sendTo(ctx, models.DestExtension, digits)
			return "__hangup__", true
		}
	}
	if len(options) > 0 {
		return "", false
	}
	if validPattern != "" && !isValidInput(digits, validPattern) {
		return "", false
	}
	return "match", true
}

// gatherPrompt is the file a gather node plays: its recording, or its text
// spoken by Flite. retry picks the retry prompt when there is one.
func (s *Service) gatherPrompt(ctx *flowContext, config map[string]interface{}, retry bool) string {
	if retry {
		if f := s.audio(ctx, getConfigStr(config, "retryAudioFile", "")); f != "" {
			return f
		}
	}
	if getConfigStr(config, "promptType", "tts") == "audio" {
		if f := s.audio(ctx, getConfigStr(config, "audioFile", "")); f != "" {
			return f
		}
		return "silence_stream://250"
	}
	text := s.resolveVars(ctx, getConfigStr(config, "ttsText", "Please make your selection"))
	return s.ttsFile(ctx, text, getConfigStr(config, "ttsVoice", "kal"))
}

// collectDigits plays file and reads digits. An empty result is a timeout.
func (s *Service) collectDigits(ctx *flowContext, file string, minDigits, maxDigits, timeout, interDigit int, terminator string) (string, error) {
	// play_and_get_digits splits its arguments on spaces, so a prompt that
	// can't be passed as one argument is played first.
	if file == "" || strings.ContainsAny(file, " \t") {
		if file != "" {
			if strings.HasPrefix(file, "say:") {
				ctx.conn.Execute("speak", "flite|kal|"+strings.TrimPrefix(file, "say:"), true)
			} else {
				ctx.conn.Execute("playback", file, true)
			}
		}
		file = "silence_stream://250"
	}
	cmd := fmt.Sprintf("%d %d 1 %d %s %s silence_stream://250 ivr_digits [0-9*#]+ %d",
		minDigits, maxDigits, timeout*1000, terminator, file, interDigit)
	ev, err := ctx.conn.Execute("play_and_get_digits", cmd, true)
	if err != nil {
		return "", err
	}
	digits := strings.TrimSpace(ev.Get("Variable_ivr_digits"))
	if digits == "_undef_" {
		digits = ""
	}
	return digits, nil
}

// ttsFile is a playable file for text: Flite's cached rendering, or a
// say: prompt when it can't be rendered.
func (s *Service) ttsFile(ctx *flowContext, text, voice string) string {
	if voice == "" || voice == "default" {
		voice = "kal"
	}
	if ctx.manager.TTS != nil {
		if cached := ctx.manager.TTS.PlaybackCommand(text, "flite", voice); cached != "" {
			return cached
		}
	}
	return "say:" + text
}

// audio resolves an audio reference (recording:<id>, custom:<path>, a
// sound path or a tone) to what FreeSWITCH plays; "" if it can't be.
func (s *Service) audio(ctx *flowContext, ref string) string {
	if ref == "" {
		return ""
	}
	f := models.ResolveIVRAudio(ctx.manager.DB, ctx.menu.TenantID, ref)
	if f == "" {
		ctx.logger.WithField("audio", ref).Warn("IVR: sound not found or not allowed")
	}
	return f
}

// nodePlayAudio plays a sound file
func (s *Service) nodePlayAudio(ctx *flowContext, config map[string]interface{}) string {
	audioFile := s.audio(ctx, getConfigStr(config, "audioFile", ""))
	if audioFile == "" {
		return "next"
	}

	if getConfigBool(config, "loop", false) {
		// Plays until the caller hangs up: nothing after this node runs.
		ctx.conn.Execute("endless_playback", audioFile, true)
		return "__hangup__"
	}
	ctx.conn.Execute("playback", audioFile, true)
	return "next"
}

// nodePlayTTS speaks text with the local Flite engine
func (s *Service) nodePlayTTS(ctx *flowContext, config map[string]interface{}) string {
	text := s.resolveVars(ctx, getConfigStr(config, "text", ""))
	if text == "" {
		return "next"
	}
	voice := getConfigStr(config, "voice", "kal")
	if voice == "" || voice == "default" {
		voice = "kal"
	}
	if f := s.ttsFile(ctx, text, voice); !strings.HasPrefix(f, "say:") {
		ctx.conn.Execute("playback", f, true)
		return "next"
	}
	ctx.conn.Execute("speak", fmt.Sprintf("flite|%s|%s", voice, text), true)
	return "next"
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// nodeSayDigits reads digits/numbers aloud
func (s *Service) nodeSayDigits(ctx *flowContext, config map[string]interface{}) string {
	value := s.resolveVars(ctx, getConfigStr(config, "value", ""))
	if value == "" {
		return "next"
	}

	format := getConfigStr(config, "format", "digits")
	switch format {
	case "number":
		ctx.conn.Execute("say", fmt.Sprintf("en number pronounced %s", value), true)
	case "currency":
		ctx.conn.Execute("say", fmt.Sprintf("en currency pronounced %s", value), true)
	default:
		ctx.conn.Execute("say", fmt.Sprintf("en number iterated %s", value), true)
	}
	return "next"
}

// nodeWebRequest makes an HTTP request to an external API
func (s *Service) nodeWebRequest(ctx *flowContext, config map[string]interface{}) string {
	method := getConfigStr(config, "method", "GET")
	url := s.resolveVars(ctx, getConfigStr(config, "url", ""))
	if url == "" {
		return "error"
	}

	timeout := getConfigInt(config, "timeout", 5)
	responseVar := getConfigStr(config, "responseVar", "api_response")
	bodyStr := s.resolveVars(ctx, getConfigStr(config, "body", ""))
	jsonPath := getConfigStr(config, "jsonPath", "")
	extractedVar := getConfigStr(config, "extractedVar", "")

	var body io.Reader
	if bodyStr != "" && method != "GET" {
		body = strings.NewReader(bodyStr)
	}

	req, err := http.NewRequest(method, url, body)
	if err != nil {
		ctx.logger.Errorf("IVR web_request: failed to create request: %v", err)
		return "error"
	}

	// Parse headers
	headersStr := getConfigStr(config, "headers", "")
	if headersStr != "" {
		var headers map[string]string
		if err := json.Unmarshal([]byte(headersStr), &headers); err == nil {
			for k, v := range headers {
				req.Header.Set(k, v)
			}
		}
	}

	if method != "GET" && bodyStr != "" {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := egress.Do(req, time.Duration(timeout)*time.Second)
	if err != nil {
		ctx.logger.Errorf("IVR web_request: request failed: %v", err)
		ctx.variables[responseVar] = ""
		return "error"
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	ctx.variables[responseVar] = string(respBody)
	ctx.logger.WithFields(log.Fields{
		"status":   resp.StatusCode,
		"response": string(respBody[:min(len(respBody), 200)]),
	}).Info("IVR: web request completed")

	// Extract JSON path if configured
	if jsonPath != "" {
		extracted, err := extractJSONPath(string(respBody), jsonPath)
		if err != nil {
			ctx.logger.WithFields(log.Fields{
				"jsonPath": jsonPath,
				"error":    err,
			}).Warn("IVR web_request: failed to extract JSON path")
		} else {
			varName := extractedVar
			if varName == "" {
				varName = sanitizeJSONPathVarName(jsonPath)
			}
			ctx.variables[varName] = extracted
			ctx.logger.WithFields(log.Fields{
				"jsonPath":  jsonPath,
				"variable":  varName,
				"extracted": extracted,
			}).Debug("IVR web_request: JSON path extracted")
		}
	}

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return "success"
	}
	return "error"
}

// nodeSendSMS sends an SMS message (via configured provider)
func (s *Service) nodeSendSMS(ctx *flowContext, config map[string]interface{}) string {
	to := s.resolveVars(ctx, getConfigStr(config, "to", ""))
	from := s.resolveVars(ctx, getConfigStr(config, "from", ""))
	msgBody := s.resolveVars(ctx, getConfigStr(config, "body", ""))

	// Validate required fields
	if to == "" || msgBody == "" {
		ctx.logger.Warn("IVR send_sms: missing required fields (to or body)")
		return "error"
	}

	// Check if messaging manager is available
	if s.messagingManager == nil {
		ctx.logger.Error("IVR send_sms: messaging manager not available")
		return "error"
	}

	// Get tenant ID from the IVR menu
	tenantID := ctx.menu.TenantID
	if tenantID == 0 {
		ctx.logger.Error("IVR send_sms: no tenant ID available")
		return "error"
	}

	// Send only from one of the tenant's own SMS numbers; with none set, the
	// first of them.
	if from == "" {
		var dest models.Destination
		if ctx.manager.DB.Where("tenant_id = ? AND sms_enabled = ?", tenantID, true).
			Order("destination_number").First(&dest).Error == nil {
			from = dest.DestinationNumber
		}
	}
	if from == "" || strings.Contains(from, "${") || !models.IVRSMSNumberAllowed(ctx.manager.DB, tenantID, from) {
		ctx.logger.WithField("from", from).Warn("IVR send_sms: not one of the tenant's SMS numbers")
		return "error"
	}

	ctx.logger.WithFields(log.Fields{
		"to":   to,
		"from": from,
		"body": msgBody[:min(len(msgBody), 50)],
	}).Info("IVR: sending SMS")

	// Send the SMS via the messaging manager
	err := s.messagingManager.SendMessage(tenantID, from, to, msgBody, nil, 0)
	if err != nil {
		ctx.logger.WithError(err).Error("IVR send_sms: failed to send SMS")
		return "error"
	}

	ctx.logger.Info("IVR: SMS sent successfully")
	return "sent"
}

// nodeCondition evaluates a condition and branches
func (s *Service) nodeCondition(ctx *flowContext, config map[string]interface{}) string {
	variable := getConfigStr(config, "variable", "")
	jsonPath := getConfigStr(config, "jsonPath", "")
	operator := getConfigStr(config, "operator", "==")
	value := getConfigStr(config, "value", "")
	variable2 := getConfigStr(config, "variable2", "")
	jsonPath2 := getConfigStr(config, "jsonPath2", "")

	// Extract left-hand value from variable (with optional JSON path).
	// A bare name ("caller_input") means that variable.
	leftRaw := s.resolveVars(ctx, varRef(variable))
	var leftValue string
	if jsonPath != "" {
		extracted, err := extractJSONPath(leftRaw, jsonPath)
		if err != nil {
			ctx.logger.WithFields(log.Fields{
				"variable": variable,
				"jsonPath": jsonPath,
				"error":    err,
			}).Warn("IVR condition: failed to extract JSON path from left operand")
			leftValue = leftRaw
		} else {
			leftValue = extracted
		}
	} else {
		leftValue = leftRaw
	}

	// Determine right-hand value: either static value or second variable
	var rightValue string
	if variable2 != "" {
		rightRaw := s.resolveVars(ctx, varRef(variable2))
		if jsonPath2 != "" {
			extracted, err := extractJSONPath(rightRaw, jsonPath2)
			if err != nil {
				ctx.logger.WithFields(log.Fields{
					"variable": variable2,
					"jsonPath": jsonPath2,
					"error":    err,
				}).Warn("IVR condition: failed to extract JSON path from right operand")
				rightValue = rightRaw
			} else {
				rightValue = extracted
			}
		} else {
			rightValue = rightRaw
		}
	} else {
		rightValue = s.resolveVars(ctx, value)
	}

	result := evaluateCondition(leftValue, operator, rightValue)

	ctx.logger.WithFields(log.Fields{
		"left":   leftValue,
		"op":     operator,
		"right":  rightValue,
		"result": result,
	}).Debug("IVR: condition evaluated")

	if result {
		return "true"
	}
	return "false"
}

// varRef turns a bare variable name into a ${reference}; anything else
// (a reference, or text mixing references) is used as written.
func varRef(v string) string {
	v = strings.TrimSpace(v)
	if v != "" && !strings.Contains(v, "${") && bareVarName.MatchString(v) {
		return "${" + v + "}"
	}
	return v
}

var bareVarName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// evaluateCondition compares two values using the specified operator
func evaluateCondition(left, operator, right string) bool {
	switch operator {
	case "regex":
		re, err := regexp.Compile(right)
		return err == nil && re.MatchString(left)
	case "==":
		return left == right
	case "!=":
		return left != right
	case "contains":
		return strings.Contains(left, right)
	case ">":
		return compareNumeric(left, right) > 0
	case "<":
		return compareNumeric(left, right) < 0
	case ">=":
		return compareNumeric(left, right) >= 0
	case "<=":
		return compareNumeric(left, right) <= 0
	case "starts_with":
		return strings.HasPrefix(left, right)
	case "ends_with":
		return strings.HasSuffix(left, right)
	case "is_empty":
		return left == ""
	case "is_not_empty":
		return left != ""
	default:
		return false
	}
}

// compareNumeric compares two numeric strings, returning -1, 0, or 1
func compareNumeric(a, b string) int {
	// Try parsing as floats first
	af, errA := strconv.ParseFloat(a, 64)
	bf, errB := strconv.ParseFloat(b, 64)

	if errA == nil && errB == nil {
		if af < bf {
			return -1
		}
		if af > bf {
			return 1
		}
		return 0
	}

	// Fall back to string comparison
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

// nodeSetVariable stores a value in the flow context
func (s *Service) nodeSetVariable(ctx *flowContext, config map[string]interface{}) string {
	name := getConfigStr(config, "name", "")
	value := s.resolveVars(ctx, getConfigStr(config, "value", ""))
	if name != "" {
		ctx.variables[name] = value
	}
	return "next"
}

// sendTo sends the call to a destination (registry type and target) in the
// tenant's own context, with the menu's caller ID prefix and ringback.
// A ${variable} target is resolved first; an extension reached that way
// must be one of the tenant's extensions, so callers can't dial out.
func (s *Service) sendTo(ctx *flowContext, destType, target string) {
	raw := target
	target = strings.TrimSpace(s.resolveVars(ctx, target))
	if raw != target && strings.Contains(raw, "${") {
		if destType != models.DestExtension {
			ctx.logger.WithField("type", destType).Warn("IVR: variable destinations are only allowed for extensions")
			ctx.conn.Execute("hangup", "UNALLOCATED_NUMBER", false)
			return
		}
		if _, ok := models.ResolveDestinationExtension(ctx.manager.DB, ctx.menu.TenantID, models.DestExtension, target); !ok {
			ctx.logger.WithField("extension", target).Info("IVR: dialled extension doesn't exist")
			ctx.conn.Execute("playback", "ivr/ivr-that_was_an_invalid_entry.wav", true)
			ctx.conn.Execute("hangup", "UNALLOCATED_NUMBER", false)
			return
		}
	}

	a, ok := models.ResolveDestination(ctx.manager.DB, ctx.menu.TenantID, ctx.domain, destType, target)
	if !ok {
		ctx.logger.WithFields(log.Fields{"type": destType, "target": target}).Warn("IVR: destination not found")
	}
	if a.App == "transfer" {
		if p := ctx.menu.CallerIDPrefix; p != "" {
			ctx.conn.Execute("set", "effective_caller_id_name="+p+ctx.callerName, true)
		}
		if rb := models.IVRRingbacks[ctx.menu.Ringback]; rb != "" {
			ctx.conn.Execute("set", "ringback="+rb, true)
			ctx.conn.Execute("set", "transfer_ringback="+rb, true)
		}
		if f := s.audio(ctx, ctx.menu.TransferSound); f != "" {
			ctx.conn.Execute("playback", f, true)
		}
	}
	ctx.logger.WithFields(log.Fields{"type": destType, "target": target, "app": a.App}).Info("IVR: sending call")
	ctx.conn.Execute(a.App, a.Data, false)
}

// nodeTimeCondition branches on a time condition's schedule: match,
// nomatch or holiday (which follows nomatch when not connected).
func (s *Service) nodeTimeCondition(ctx *flowContext, config map[string]interface{}) string {
	id := models.IVRConfigInt(config, "timeConditionId", 0)
	var tc models.TimeCondition
	if id <= 0 || ctx.manager.DB.Where("id = ? AND tenant_id = ?", id, ctx.menu.TenantID).First(&tc).Error != nil {
		ctx.logger.WithField("time_condition", id).Warn("IVR: time condition not found")
		return models.TimeStateNoMatch
	}
	state := tc.StateAt(models.TimeConditionHolidayDates(ctx.manager.DB, &tc), time.Now())
	ctx.variables["time_condition"] = state
	ctx.logger.WithFields(log.Fields{"time_condition": tc.Name, "state": state}).Info("IVR: time condition")
	return state
}

// nodeDatabase looks a value up over REST. Queries against the PBX's own
// database and direct MySQL connections are refused: the first would read
// every tenant's data and the second bypasses the outbound address rules.
func (s *Service) nodeDatabase(ctx *flowContext, node *models.IVRFlowNode) string {
	connection := getConfigStr(node.Config, "connection", "default")
	operation := getConfigStr(node.Config, "operation", "query")
	query := s.resolveVars(ctx, getConfigStr(node.Config, "query", ""))
	resultVar := getConfigStr(node.Config, "result_variable", getConfigStr(node.Config, "resultVar", "db_result"))

	if connection != "rest" {
		ctx.logger.WithField("connection", connection).Warn("IVR database: only REST lookups are allowed")
		return "error"
	}
	if query == "" {
		ctx.logger.Warn("IVR database: no query specified")
		return "error"
	}

	result, err := s.executeRestQuery(ctx, query, operation)
	if err != nil {
		ctx.logger.WithFields(log.Fields{
			"operation": operation,
			"error":     err,
		}).Warn("IVR database: query failed")
		return "error"
	}

	ctx.variables[resultVar] = result
	if result != "" {
		return "success"
	}
	return "empty"
}

// executeRestQuery performs a REST API query
func (s *Service) executeRestQuery(ctx *flowContext, query, operation string) (string, error) {
	var req *http.Request
	var err error

	switch operation {
	case "query":
		req, err = http.NewRequest("GET", query, nil)
	case "insert", "update", "delete":
		req, err = http.NewRequest("POST", query, strings.NewReader("{}"))
	default:
		req, err = http.NewRequest("GET", query, nil)
	}

	if err != nil {
		return "", fmt.Errorf("failed to create request: %w", err)
	}

	resp, err := egress.Do(req, 10*time.Second)
	if err != nil {
		return "", fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("failed to read response: %w", err)
	}

	return string(body), nil
}

// =====================
// Speech Recognition
// =====================

// SpeechResult holds the result of speech recognition
type SpeechResult struct {
	Text       string
	Confidence float64
}

// nodeSpeech handles speech recognition using FreeSWITCH detect_speech
func (s *Service) nodeSpeech(ctx *flowContext, config map[string]interface{}) string {
	provider := getConfigStr(config, "provider", "google")
	language := getConfigStr(config, "language", "en-US")
	hints := getConfigStr(config, "hints", "")
	timeout := getConfigInt(config, "timeout", 10)
	_ = getConfigInt(config, "maxSpeechNodes", 1) // maxNodes - reserved for multi-utterance support
	variable := getConfigStr(config, "variable", "speech_text")

	ctx.logger.WithFields(log.Fields{
		"provider": provider,
		"language": language,
		"timeout":  timeout,
		"variable": variable,
	}).Info("IVR: speech recognition started")

	// Play the prompt: a recording, or text spoken by Flite.
	if getConfigStr(config, "promptType", "tts") == "audio" {
		if f := s.audio(ctx, getConfigStr(config, "audioFile", "")); f != "" {
			ctx.conn.Execute("playback", f, true)
		}
	} else if text := s.resolveVars(ctx, getConfigStr(config, "ttsText", getConfigStr(config, "prompt", ""))); text != "" {
		if f := s.ttsFile(ctx, text, getConfigStr(config, "ttsVoice", "kal")); !strings.HasPrefix(f, "say:") {
			ctx.conn.Execute("playback", f, true)
		} else {
			ctx.conn.Execute("speak", "flite|kal|"+text, true)
		}
	}

	// detect_speech is a dialplan application (it starts recognition in the
	// background and returns); it used to be sent as a raw socket command,
	// which FreeSWITCH rejects. Needs an ASR module (e.g. mod_unimrcp).
	// Format: detect_speech <grammar_name> <language> [timeout [params]]
	detectArgs := fmt.Sprintf("speech %s %d", language, timeout)
	if hints != "" {
		detectArgs += " " + hints
	}
	if _, err := ctx.conn.Execute("detect_speech", detectArgs, true); err != nil {
		ctx.logger.Errorf("IVR speech: failed to start speech recognition: %v", err)
		return "error"
	}

	// Wait for speech event or timeout
	result := s.waitForSpeechEvent(ctx, timeout)

	// Stop speech recognition
	ctx.conn.Execute("detect_speech", "stop", true)

	if result != nil {
		// Store recognized text
		ctx.variables[variable] = result.Text
		ctx.variables[variable+"_confidence"] = fmt.Sprintf("%.2f", result.Confidence)
		ctx.logger.WithFields(log.Fields{
			"text":       result.Text,
			"confidence": result.Confidence,
		}).Info("IVR: speech recognized")
		return "recognized"
	}

	ctx.logger.Info("IVR: speech recognition timed out")
	return "timeout"
}

// waitForSpeechEvent waits for speech to be detected or timeout to occur
func (s *Service) waitForSpeechEvent(ctx *flowContext, timeout int) *SpeechResult {
	deadline := time.Now().Add(time.Duration(timeout) * time.Second)

	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil
		}

		ev, err := ctx.conn.ReadEventTimeout(remaining)
		if err != nil {
			return nil // call ended
		}
		if ev == nil {
			continue // deadline reached; the loop returns
		}

		// Check for speech detected event
		speechType := ev.Get("Speech-Type")
		if speechType == "detected" || speechType == "speech-detected" {
			text := ev.Get("Speech-Text")
			if text != "" {
				confidence := 0.85 // Default confidence
				if confStr := ev.Get("Confidence"); confStr != "" {
					if conf, err := strconv.ParseFloat(confStr, 64); err == nil {
						confidence = conf
					}
				}
				return &SpeechResult{
					Text:       text,
					Confidence: confidence,
				}
			}
		}

		// Check for ASR result alternative header
		if resultText := ev.Get("Variable_speech_text"); resultText != "" {
			return &SpeechResult{
				Text:       resultText,
				Confidence: 0.85,
			}
		}
	}
}

// =====================
// Legacy IVR (fallback for menus without flow data)
// =====================

// executeLegacyIVR runs a traditional IVR using the IVRMenuOption rows
func (s *Service) executeLegacyIVR(ctx *flowContext) {
	menu := ctx.menu
	logger := ctx.logger

	for attempt := 0; attempt < menu.MaxFailures+menu.MaxTimeouts; attempt++ {
		// Play greeting
		greeting := menu.GreetLong
		if attempt > 0 {
			greeting = menu.GreetShort
			if greeting == "" {
				greeting = menu.GreetLong
			}
		}

		prompt := s.audio(ctx, greeting)
		if prompt == "" {
			prompt = "silence_stream://250"
		}

		// Collect digits
		timeout := menu.Timeout
		if timeout == 0 {
			timeout = 10
		}
		maxDigits := menu.DigitLen
		if maxDigits == 0 {
			maxDigits = 1
		}

		digits, err := s.collectDigits(ctx, prompt, 1, maxDigits, timeout,
			clamp(menu.InterDigitTime, 500, 10000), "#")
		if err != nil {
			logger.Errorf("IVR legacy: call ended: %v", err)
			break
		}
		if digits == "" {
			// Timeout
			logger.Debug("IVR legacy: timeout, retrying")
			continue
		}

		// Find matching option
		matched := false
		for _, opt := range menu.Options {
			if !opt.Enabled {
				continue
			}
			if opt.Digits == digits {
				matched = true
				logger.WithFields(log.Fields{"digits": digits, "action": opt.Action, "param": opt.ActionParam}).
					Info("IVR legacy: matched option")

				switch opt.Action {
				case models.IVRActionPlayback:
					if f := s.audio(ctx, opt.ActionParam); f != "" {
						ctx.conn.Execute("playback", f, true)
					}
					continue // Stay in IVR after playback
				case models.IVRActionHangup:
					ctx.conn.Execute("hangup", "", false)
				case models.IVRActionRepeat:
					continue // Re-enter loop
				default:
					a, ok := models.ResolveDestination(ctx.manager.DB, ctx.menu.TenantID, ctx.domain,
						models.IVROptionDestType(string(opt.Action)), opt.ActionParam)
					if !ok {
						logger.Warnf("IVR legacy: option %s destination %q not found", opt.Digits, opt.ActionParam)
					}
					ctx.conn.Execute(a.App, a.Data, false)
				}
				return
			}
		}

		if !matched {
			if f := s.audio(ctx, menu.InvalidSound); f != "" {
				ctx.conn.Execute("playback", f, true)
			}
		}
	}

	// Exhausted retries
	if f := s.audio(ctx, menu.ExitSound); f != "" {
		ctx.conn.Execute("playback", f, true)
	}
	ctx.conn.Execute("hangup", "", false)
}

// =====================
// Helpers
// =====================

// resolveVars replaces ${variable_name} with context variable values
func (s *Service) resolveVars(ctx *flowContext, input string) string {
	result := input
	for k, v := range ctx.variables {
		result = strings.ReplaceAll(result, "${"+k+"}", v)
	}
	return result
}

// isValidInput reports whether digits match a gather node's valid pattern
// (a regular expression). An unusable pattern accepts any entry.
func isValidInput(digits, pattern string) bool {
	if digits == "" {
		return false
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return true
	}
	return re.MatchString(digits)
}

func getConfigStr(config map[string]interface{}, key, defaultVal string) string {
	if v, ok := config[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return defaultVal
}

func getConfigInt(config map[string]interface{}, key string, defaultVal int) int {
	return models.IVRConfigInt(config, key, defaultVal)
}

func getConfigBool(config map[string]interface{}, key string, defaultVal bool) bool {
	return models.IVRConfigBool(config, key, defaultVal)
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// extractJSONPath extracts a value from JSON using a dot-notation path (e.g., "customer.balance")
func extractJSONPath(jsonStr, path string) (string, error) {
	if jsonStr == "" {
		return "", fmt.Errorf("empty JSON string")
	}

	var data interface{}
	if err := json.Unmarshal([]byte(jsonStr), &data); err != nil {
		return "", fmt.Errorf("invalid JSON: %w", err)
	}

	keys := strings.Split(path, ".")
	current := data

	for _, key := range keys {
		key = strings.TrimPrefix(key, "$.")
		if key == "" {
			continue
		}

		switch c := current.(type) {
		case map[string]interface{}:
			var ok bool
			current, ok = c[key]
			if !ok {
				return "", fmt.Errorf("path not found: %s", key)
			}
		case []interface{}:
			idx, err := strconv.Atoi(key)
			if err != nil {
				return "", fmt.Errorf("cannot index array with non-numeric key: %s", key)
			}
			if idx < 0 || idx >= len(c) {
				return "", fmt.Errorf("array index out of bounds: %d", idx)
			}
			current = c[idx]
		default:
			return "", fmt.Errorf("cannot traverse non-object/non-array at key: %s", key)
		}
	}

	switch result := current.(type) {
	case string:
		return result, nil
	case float64:
		return strconv.FormatFloat(result, 'f', -1, 64), nil
	case bool:
		return strconv.FormatBool(result), nil
	case nil:
		return "", nil
	default:
		// For arrays and objects, return JSON representation
		out, _ := json.Marshal(result)
		return string(out), nil
	}
}

// sanitizeJSONPathVarName converts a JSON path like "$.customer.balance" to a valid variable name "json_customer_balance"
func sanitizeJSONPathVarName(path string) string {
	path = strings.TrimPrefix(path, "$.")
	parts := strings.Split(path, ".")
	varName := "json"
	for _, part := range parts {
		if part != "" {
			varName += "_" + part
		}
	}
	return varName
}
