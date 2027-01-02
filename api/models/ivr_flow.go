package models

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"callsign/utils/egress"

	"gorm.io/gorm"
)

// The IVR editor saves a graph of nodes (IVRMenu.FlowData) and the ESL IVR
// engine (services/esl/modules/ivr) walks it. This file is what both sides
// agree on: which node types exist, which output ports each has, where a
// node sends the call, how an audio reference becomes a file FreeSWITCH can
// play, and the checks run before a menu is saved.

// IVR flow node types the engine executes.
const (
	IVRNodeStart         = "ivr_start"
	IVRNodeGather        = "gather" // the menu: prompt, collect digits, per-key options
	IVRNodeSpeech        = "speech"
	IVRNodePlayAudio     = "play_audio"
	IVRNodePlayTTS       = "play_tts"
	IVRNodeSayDigits     = "say_digits"
	IVRNodeWebRequest    = "web_request"
	IVRNodeSendSMS       = "send_sms"
	IVRNodeCondition     = "condition"
	IVRNodeSetVariable   = "set_variable"
	IVRNodeTimeCondition = "time_condition" // branch on a time condition's schedule
	IVRNodeTransfer      = "transfer"       // any destination from the registry
	IVRNodeExtension     = "extension"
	IVRNodeQueue         = "queue"
	IVRNodeRingGroup     = "ring_group"
	IVRNodeIVRMenu       = "ivr_menu"
	IVRNodeExternal      = "external"
	IVRNodeVoicemail     = "voicemail"
	IVRNodeHangup        = "hangup"
)

// IVROptionPortPrefix prefixes the output port of a gather option that has
// no destination of its own ("opt_1" for key 1).
const IVROptionPortPrefix = "opt_"

// ivrFixedOutputs are each node type's output ports. A gather node also has
// one port per option without a destination (IVRNodeOutputs).
var ivrFixedOutputs = map[string][]string{
	IVRNodeStart:         {"next"},
	IVRNodeGather:        {"match", "timeout", "invalid"},
	IVRNodeSpeech:        {"recognized", "timeout", "error"},
	IVRNodePlayAudio:     {"next"},
	IVRNodePlayTTS:       {"next"},
	IVRNodeSayDigits:     {"next"},
	IVRNodeWebRequest:    {"success", "error"},
	IVRNodeSendSMS:       {"sent", "error"},
	IVRNodeCondition:     {"true", "false"},
	IVRNodeSetVariable:   {"next"},
	IVRNodeTimeCondition: {"match", "nomatch", "holiday"},
	IVRNodeTransfer:      {},
	IVRNodeExtension:     {},
	IVRNodeQueue:         {},
	IVRNodeRingGroup:     {},
	IVRNodeIVRMenu:       {},
	IVRNodeExternal:      {},
	IVRNodeVoicemail:     {},
	IVRNodeHangup:        {},
}

// IVRNodeTypeKnown reports whether the engine executes a node type.
func IVRNodeTypeKnown(t string) bool {
	_, ok := ivrFixedOutputs[t]
	return ok
}

// IVRGatherOption is one key of a menu (gather) node. With a destination
// the engine sends the call there; without one it follows the option's own
// port (opt_<digits>), or the match port when that isn't connected.
type IVRGatherOption struct {
	Digits     string `json:"digits"`
	Label      string `json:"label"`
	DestType   string `json:"destType"`
	DestTarget string `json:"destTarget"`
	// What the key says of the caller for a queue, whichever way it leads.
	QueuePriority string      `json:"queuePriority"`
	QueueSkillID  interface{} `json:"queueSkillId"` // a number, or text from an older editor
}

// Wants is that as the queue takes it.
func (o IVRGatherOption) Wants() QueueWants {
	return IVRQueueWants(map[string]interface{}{"queuePriority": o.QueuePriority, "queueSkillId": o.QueueSkillID})
}

// IVRGatherOptions reads a gather node's options.
func IVRGatherOptions(config map[string]interface{}) []IVRGatherOption {
	raw, ok := config["options"]
	if !ok || raw == nil {
		return nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var opts []IVRGatherOption
	if json.Unmarshal(b, &opts) != nil {
		return nil
	}
	for i := range opts {
		opts[i].Digits = strings.TrimSpace(opts[i].Digits)
		opts[i].DestTarget = strings.TrimSpace(opts[i].DestTarget)
	}
	return opts
}

// IVRNodeOutputs lists a node's output ports.
func IVRNodeOutputs(n *IVRFlowNode) []string {
	out := append([]string{}, ivrFixedOutputs[n.Type]...)
	if n.Type == IVRNodeGather {
		for _, o := range IVRGatherOptions(n.Config) {
			if o.DestType == "" && o.Digits != "" {
				out = append(out, IVROptionPortPrefix+o.Digits)
			}
		}
	}
	return out
}

// IVRFlowDestRef is a place in a flow that sends the call somewhere.
type IVRFlowDestRef struct {
	NodeID string
	Field  string // "node Sales queue", "key 1 of Main menu"
	Type   string // destination registry type
	Target string
}

// ivrNodeDest maps a destination node to its registry type and config key.
var ivrNodeDest = map[string][2]string{
	IVRNodeExtension: {DestExtension, "extension"},
	IVRNodeQueue:     {DestQueue, "queueId"},
	IVRNodeRingGroup: {DestRingGroup, "groupId"},
	IVRNodeIVRMenu:   {DestIVR, "menuId"},
	IVRNodeExternal:  {DestExternal, "number"},
	IVRNodeVoicemail: {DestVoicemail, "mailboxId"},
}

// IVRNodeDestination is where a destination node sends the call: its
// registry type and target. ok is false for nodes that aren't destinations.
func IVRNodeDestination(n *IVRFlowNode) (destType, target string, ok bool) {
	if n.Type == IVRNodeTransfer {
		return IVRConfigString(n.Config, "destType"), strings.TrimSpace(IVRConfigString(n.Config, "destTarget")), true
	}
	if n.Type == IVRNodeHangup {
		return DestHangup, "", true
	}
	if d, found := ivrNodeDest[n.Type]; found {
		return d[0], strings.TrimSpace(IVRConfigString(n.Config, d[1])), true
	}
	return "", "", false
}

func ivrNodeName(n *IVRFlowNode) string {
	if strings.TrimSpace(n.Label) != "" {
		return strings.TrimSpace(n.Label)
	}
	return n.Type
}

// IVRFlowDestinations lists every destination a flow can send the call to:
// destination nodes, gather options with a destination, and time condition
// nodes (which reference a time condition by id).
func IVRFlowDestinations(f *IVRFlowData) []IVRFlowDestRef {
	var out []IVRFlowDestRef
	for i := range f.Nodes {
		n := &f.Nodes[i]
		name := ivrNodeName(n)
		if t, target, ok := IVRNodeDestination(n); ok && t != DestHangup {
			out = append(out, IVRFlowDestRef{NodeID: n.ID, Field: "node " + name, Type: t, Target: target})
		}
		if n.Type == IVRNodeGather {
			for _, o := range IVRGatherOptions(n.Config) {
				if o.DestType != "" && o.DestType != DestHangup {
					out = append(out, IVRFlowDestRef{NodeID: n.ID, Field: fmt.Sprintf("key %s of %s", o.Digits, name),
						Type: o.DestType, Target: o.DestTarget})
				}
			}
		}
		if n.Type == IVRNodeTimeCondition {
			out = append(out, IVRFlowDestRef{NodeID: n.ID, Field: "node " + name, Type: DestTimeCondition,
				Target: IVRConfigString(n.Config, "timeConditionId")})
		}
	}
	return out
}

// =====================
// Config values
// =====================

// IVRConfigString reads a string config value; numbers are formatted.
func IVRConfigString(config map[string]interface{}, key string) string {
	switch v := config[key].(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case int:
		return strconv.Itoa(v)
	case bool:
		return strconv.FormatBool(v)
	}
	return ""
}

// IVRConfigInt reads a number config value (JSON numbers or numeric
// strings); def when missing, empty or not a number.
func IVRConfigInt(config map[string]interface{}, key string, def int) int {
	switch v := config[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case int64:
		return int(v)
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return n
		}
	}
	return def
}

// IVRConfigBool reads a boolean config value.
func IVRConfigBool(config map[string]interface{}, key string, def bool) bool {
	switch v := config[key].(type) {
	case bool:
		return v
	case string:
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return def
}

// =====================
// Audio references
// =====================

// SoundsRoot is FreeSWITCH's sound directory, shared with the API.
const SoundsRoot = "/usr/share/freeswitch/sounds"

// Audio references an IVR stores (greetings, prompts, play_audio nodes):
//
//	/usr/share/freeswitch/sounds/tenants/<id>/media/<type>/<file>
//	                 an Audio Library file (media_files.path under the
//	                 sound directory); the editor stores this absolute path
//	custom:<path>    a file the tenant uploaded under Sounds, relative to
//	                 its sound directory (sounds/tenants/<id>/<path>)
//	recording:<id>   a row of the older recordings table
//	ivr/ivr-welcome.wav  a stock sound, relative to the channel's sound
//	                 prefix (FreeSWITCH picks language and sample rate)
//	tone_stream://…, silence_stream://…
//
// Absolute paths are accepted only inside the sound directory and never in
// another tenant's folder.
const (
	AudioRefRecording = "recording:"
	AudioRefCustom    = "custom:"
)

// safeSoundPath: no control characters, variables or braces (uploaded
// file names may have spaces, apostrophes or parentheses).
func safeSoundPath(p string) bool {
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return !strings.ContainsAny(p, "$\\{}\"") && !strings.Contains(p, "..") && !strings.Contains(p, "://")
}

func checkRelSoundPath(p string) error {
	if p == "" {
		return errors.New("empty sound path")
	}
	if strings.HasPrefix(p, "/") || !safeSoundPath(p) {
		return fmt.Errorf("%q is not a valid sound path", p)
	}
	return nil
}

// ValidateIVRAudio checks an audio reference before it is saved.
func ValidateIVRAudio(db *gorm.DB, tenantID uint, ref string) error {
	ref = strings.TrimSpace(ref)
	switch {
	case ref == "":
		return nil
	case strings.HasPrefix(ref, AudioRefRecording):
		id, err := strconv.ParseUint(strings.TrimPrefix(ref, AudioRefRecording), 10, 64)
		if err != nil || id == 0 {
			return fmt.Errorf("%q is not a recording", ref)
		}
		var n int64
		db.Model(&Recording{}).Where("id = ? AND tenant_id = ?", id, tenantID).Count(&n)
		if n == 0 {
			return fmt.Errorf("recording %d doesn't exist in this tenant", id)
		}
		return nil
	case strings.HasPrefix(ref, AudioRefPhrase):
		_, err := PhraseByRef(db, tenantID, ref)
		return err
	case strings.HasPrefix(ref, AudioRefCustom):
		return checkRelSoundPath(strings.TrimPrefix(ref, AudioRefCustom))
	case strings.HasPrefix(ref, "tone_stream://"), strings.HasPrefix(ref, "silence_stream://"):
		if strings.ContainsAny(ref, "\r\n${}") {
			return fmt.Errorf("%q is not a valid tone", ref)
		}
		return nil
	case strings.Contains(ref, "://") || strings.Contains(ref, "$"):
		return fmt.Errorf("%q: choose a recording, a sound or a tone", ref)
	case strings.HasPrefix(ref, "/"):
		clean := path.Clean(ref)
		if clean != ref || !strings.HasPrefix(clean, SoundsRoot+"/") || !safeSoundPath(clean) {
			return fmt.Errorf("%q is outside the sound directory", ref)
		}
		return ownSoundFile(tenantID, clean)
	}
	return checkRelSoundPath(ref)
}

// ResolveIVRAudio turns an audio reference into what FreeSWITCH plays, or
// "" when it is empty, missing or not allowed. A phrase is "" too: it's put
// together for each call (esl.Manager.Sound).
func ResolveIVRAudio(db *gorm.DB, tenantID uint, ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" || strings.HasPrefix(ref, AudioRefPhrase) || ValidateIVRAudio(db, tenantID, ref) != nil {
		return ""
	}
	switch {
	case strings.HasPrefix(ref, AudioRefRecording):
		var rec Recording
		if db.Where("id = ? AND tenant_id = ?", strings.TrimPrefix(ref, AudioRefRecording), tenantID).
			First(&rec).Error != nil || rec.FilePath == "" {
			return ""
		}
		if filepath.IsAbs(rec.FilePath) {
			return rec.FilePath
		}
		abs, err := filepath.Abs(rec.FilePath)
		if err != nil {
			return ""
		}
		return abs
	case strings.HasPrefix(ref, AudioRefCustom):
		return fmt.Sprintf("%s/tenants/%d/%s", SoundsRoot, tenantID, strings.TrimPrefix(ref, AudioRefCustom))
	}
	return ref
}

// =====================
// Time conditions
// =====================

// TimeConditionHolidayDates returns the YYYY-MM-DD dates of a time
// condition: its holiday list (same tenant, enabled) and older inline dates.
func TimeConditionHolidayDates(db *gorm.DB, tc *TimeCondition) []string {
	seen := map[string]bool{}
	var out []string
	add := func(d string) {
		if _, err := time.Parse("2006-01-02", d); err == nil && !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	if tc.HolidayListID != nil {
		var list HolidayList
		if db.Where("id = ? AND tenant_id = ? AND enabled = ?", *tc.HolidayListID, tc.TenantID, true).
			First(&list).Error == nil {
			var dates []HolidayDate
			if json.Unmarshal(list.Dates, &dates) == nil {
				for _, d := range dates {
					add(d.Date)
				}
			}
		}
	}
	for _, d := range tc.Holidays {
		add(d)
	}
	sort.Strings(out)
	return out
}

var hhmmClock = regexp.MustCompile(`^([01]?\d|2[0-3]):[0-5]\d$`)

func clockOf(hm string) int {
	var h, m int
	fmt.Sscanf(hm, "%d:%d", &h, &m)
	return h*60 + m
}

// ruleMatches reports whether a time window contains t (already in the
// condition's timezone). Windows that cross midnight wrap.
func ruleMatches(r TimeRule, t time.Time) bool {
	if len(r.Weekdays) > 0 && len(r.Weekdays) < 7 {
		day := int(t.Weekday())
		found := false
		for _, d := range r.Weekdays {
			if d == day {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	if !hhmmClock.MatchString(r.StartTime) || !hhmmClock.MatchString(r.EndTime) {
		return true // no valid time range: all day
	}
	start, end, now := clockOf(r.StartTime), clockOf(r.EndTime), t.Hour()*60+t.Minute()
	switch {
	case start == end:
		return true
	case start < end:
		return now >= start && now < end
	default:
		return now >= start || now < end
	}
}

// Time condition states, as the IVR time condition node's output ports.
const (
	TimeStateMatch   = "match"
	TimeStateNoMatch = "nomatch"
	TimeStateHoliday = "holiday"
)

// StateAt evaluates the condition at now the way its dialplan does:
// holidays first, then the time windows (none means always matched).
func (tc *TimeCondition) StateAt(holidays []string, now time.Time) string {
	loc := time.UTC
	if tc.Timezone != "" {
		if l, err := time.LoadLocation(tc.Timezone); err == nil {
			loc = l
		}
	}
	t := now.In(loc)
	today := t.Format("2006-01-02")
	for _, d := range holidays {
		if d == today {
			return TimeStateHoliday
		}
	}
	rules := tc.EffectiveRules()
	if len(rules) == 0 {
		return TimeStateMatch
	}
	for _, r := range rules {
		if ruleMatches(r, t) {
			return TimeStateMatch
		}
	}
	return TimeStateNoMatch
}

// =====================
// Save-time checks
// =====================

// Ringback values an IVR may use while it transfers: a FreeSWITCH tone
// variable, or music on hold.
var IVRRingbacks = map[string]string{
	"":        "",
	"default": "",
	"us-ring": "${us-ring}",
	"uk-ring": "${uk-ring}",
	"fr-ring": "${fr-ring}",
	"it-ring": "${it-ring}",
	"music":   "local_stream://moh",
}

var (
	ivrDigitsRe    = regexp.MustCompile(`^[0-9*#]{1,20}$`)
	ivrVarNameRe   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
	ivrVarRefRe    = regexp.MustCompile(`^\$\{[A-Za-z_][A-Za-z0-9_]{0,63}\}$`)
	ivrCIDPrefixRe = regexp.MustCompile(`^[^\r\n"'$\\{}]{0,32}$`)
)

// IVRConditionOperators are the condition node's operators.
var IVRConditionOperators = map[string]bool{
	"==": true, "!=": true, ">": true, "<": true, ">=": true, "<=": true,
	"contains": true, "starts_with": true, "ends_with": true, "regex": true,
	"is_empty": true, "is_not_empty": true,
}

// IVRFliteVoices are the voices of the local Flite engine.
var IVRFliteVoices = map[string]bool{"": true, "default": true, "kal": true, "kal16": true, "slt": true, "rms": true, "awb": true}

// IVRSayFormats are the say_digits formats the engine speaks.
var IVRSayFormats = map[string]bool{"": true, "digits": true, "number": true, "currency": true}

// ValidateIVRMenu checks a menu before it is saved: its sounds, ringback,
// caller ID prefix, and its flow graph.
func ValidateIVRMenu(db *gorm.DB, tenantID uint, m *IVRMenu) error {
	for _, s := range []struct{ name, ref string }{
		{"Long greeting", m.GreetLong}, {"Short greeting", m.GreetShort},
		{"Invalid sound", m.InvalidSound}, {"Exit sound", m.ExitSound}, {"Transfer sound", m.TransferSound},
	} {
		if err := ValidateIVRAudio(db, tenantID, s.ref); err != nil {
			return fmt.Errorf("%s: %w", s.name, err)
		}
	}
	if _, ok := IVRRingbacks[m.Ringback]; !ok {
		return fmt.Errorf("unknown ringback %q", m.Ringback)
	}
	if !ivrCIDPrefixRe.MatchString(m.CallerIDPrefix) {
		return errors.New("caller ID prefix: up to 32 characters, without quotes, $, braces or backslashes")
	}
	return ValidateIVRFlow(db, tenantID, &m.FlowData)
}

// ValidateIVRFlow checks a flow graph: known node types, connections
// between existing nodes on real ports, and each node's settings and
// destinations.
func ValidateIVRFlow(db *gorm.DB, tenantID uint, f *IVRFlowData) error {
	if len(f.Nodes) > 200 {
		return errors.New("a menu can have at most 200 nodes")
	}
	nodes := map[string]*IVRFlowNode{}
	starts := 0
	for i := range f.Nodes {
		n := &f.Nodes[i]
		if n.ID == "" {
			return errors.New("a node has no id")
		}
		if nodes[n.ID] != nil {
			return fmt.Errorf("two nodes have the id %q", n.ID)
		}
		nodes[n.ID] = n
		if !IVRNodeTypeKnown(n.Type) {
			return fmt.Errorf("%s: unknown node type %q", ivrNodeName(n), n.Type)
		}
		if n.Type == IVRNodeStart {
			starts++
		}
		if n.Config == nil {
			n.Config = map[string]interface{}{}
		}
		if err := validateIVRNode(db, tenantID, n); err != nil {
			return fmt.Errorf("%s: %w", ivrNodeName(n), err)
		}
	}
	if starts > 1 {
		return errors.New("a menu can have only one start node")
	}
	used := map[string]bool{}
	for _, c := range f.Connections {
		src, dst := nodes[c.SourceID], nodes[c.TargetID]
		if src == nil || dst == nil {
			return errors.New("a connection points at a node that doesn't exist")
		}
		if c.SourceID == c.TargetID {
			return fmt.Errorf("%s is connected to itself", ivrNodeName(src))
		}
		valid := false
		for _, o := range IVRNodeOutputs(src) {
			if o == c.SourceOutput {
				valid = true
				break
			}
		}
		if !valid {
			return fmt.Errorf("%s has no %q output", ivrNodeName(src), c.SourceOutput)
		}
		key := c.SourceID + ":" + c.SourceOutput
		if used[key] {
			return fmt.Errorf("%s: the %q output is connected twice", ivrNodeName(src), c.SourceOutput)
		}
		used[key] = true
	}
	return nil
}

func intRange(config map[string]interface{}, key, label string, def, lo, hi int) (int, error) {
	v := IVRConfigInt(config, key, def)
	if v < lo || v > hi {
		return v, fmt.Errorf("%s must be %d–%d", label, lo, hi)
	}
	return v, nil
}

// validateIVRDest checks a node's or option's destination. Extension
// targets may be a ${variable} (dial-by-extension after a gather); the
// engine then only transfers to a real extension.
func validateIVRDest(db *gorm.DB, tenantID uint, destType, target string) error {
	if destType == "" {
		return errors.New("choose where to send the call")
	}
	if _, ok := LookupDestinationType(destType); !ok {
		return fmt.Errorf("unknown destination type %q", destType)
	}
	if destType == DestExtension && ivrVarRefRe.MatchString(target) {
		return nil
	}
	return ValidateDestination(db, tenantID, destType, target)
}

func validateIVRNode(db *gorm.DB, tenantID uint, n *IVRFlowNode) error {
	c := n.Config
	audio := func(key, label string) error {
		if err := ValidateIVRAudio(db, tenantID, IVRConfigString(c, key)); err != nil {
			return fmt.Errorf("%s: %w", label, err)
		}
		return nil
	}
	switch n.Type {
	case IVRNodeGather:
		if IVRConfigString(c, "promptType") == "audio" {
			if err := audio("audioFile", "prompt"); err != nil {
				return err
			}
		} else if err := checkStepVoice(db, tenantID, IVRConfigString(c, "ttsVoice")); err != nil {
			return err
		}
		for _, k := range [][2]string{{"retryAudioFile", "retry prompt"}, {"invalidSound", "invalid sound"}, {"timeoutSound", "timeout sound"}} {
			if err := audio(k[0], k[1]); err != nil {
				return err
			}
		}
		minD, err := intRange(c, "minDigits", "minimum digits", 1, 1, 20)
		if err != nil {
			return err
		}
		maxD, err := intRange(c, "maxDigits", "maximum digits", 1, 1, 20)
		if err != nil {
			return err
		}
		if maxD < minD {
			return errors.New("maximum digits is less than minimum digits")
		}
		if _, err := intRange(c, "timeout", "timeout", 10, 1, 60); err != nil {
			return err
		}
		if _, err := intRange(c, "interDigitTimeout", "inter-digit timeout", 2000, 500, 10000); err != nil {
			return err
		}
		if _, err := intRange(c, "maxRetries", "invalid attempts", 3, 1, 10); err != nil {
			return err
		}
		if _, err := intRange(c, "maxTimeouts", "timeout attempts", 3, 1, 10); err != nil {
			return err
		}
		switch IVRConfigString(c, "terminator") {
		case "", "#", "*", "none":
		default:
			return fmt.Errorf("terminator must be #, * or none")
		}
		if p := IVRConfigString(c, "validPattern"); p != "" {
			if _, err := regexp.Compile(p); err != nil {
				return fmt.Errorf("valid pattern: %v", err)
			}
		}
		seen := map[string]bool{}
		for _, o := range IVRGatherOptions(c) {
			if !ivrDigitsRe.MatchString(o.Digits) {
				return fmt.Errorf("option %q: keys must be 0-9, * or #", o.Digits)
			}
			if len(o.Digits) > maxD {
				return fmt.Errorf("option %s is longer than maximum digits (%d)", o.Digits, maxD)
			}
			if seen[o.Digits] {
				return fmt.Errorf("key %s is used twice", o.Digits)
			}
			seen[o.Digits] = true
			if o.DestType != "" {
				if err := validateIVRDest(db, tenantID, o.DestType, o.DestTarget); err != nil {
					return fmt.Errorf("key %s: %w", o.Digits, err)
				}
			}
			if w := o.Wants(); w.Check(db, tenantID) != nil {
				return fmt.Errorf("key %s: %w", o.Digits, w.Check(db, tenantID))
			}
		}
	case IVRNodeSpeech:
		if IVRConfigString(c, "promptType") == "audio" {
			if err := audio("audioFile", "prompt"); err != nil {
				return err
			}
		} else if err := checkStepVoice(db, tenantID, IVRConfigString(c, "ttsVoice")); err != nil {
			return err
		}
		if _, err := intRange(c, "timeout", "timeout", 10, 1, 60); err != nil {
			return err
		}
		if v := IVRConfigString(c, "variable"); v != "" && !ivrVarNameRe.MatchString(v) {
			return fmt.Errorf("%q is not a variable name", v)
		}
	case IVRNodePlayAudio:
		if IVRConfigString(c, "audioFile") == "" {
			return errors.New("choose a sound to play")
		}
		return audio("audioFile", "sound")
	case IVRNodePlayTTS:
		if strings.TrimSpace(IVRConfigString(c, "text")) == "" {
			return errors.New("enter the text to speak")
		}
		if e := IVRConfigString(c, "engine"); e != "" && e != "flite" {
			return fmt.Errorf("text-to-speech engine %q isn't available: set voice instead", e)
		}
		return checkStepVoice(db, tenantID, IVRConfigString(c, "voice"))
	case IVRNodeSayDigits:
		if strings.TrimSpace(IVRConfigString(c, "value")) == "" {
			return errors.New("enter a value to say")
		}
		if !IVRSayFormats[IVRConfigString(c, "format")] {
			return fmt.Errorf("unknown format %q", IVRConfigString(c, "format"))
		}
		return checkStepVoice(db, tenantID, IVRConfigString(c, "voice"))
	case IVRNodeWebRequest:
		switch IVRConfigString(c, "method") {
		case "", "GET", "POST", "PUT", "PATCH", "DELETE":
		default:
			return fmt.Errorf("unknown method %q", IVRConfigString(c, "method"))
		}
		if err := checkIVRURL(IVRConfigString(c, "url")); err != nil {
			return err
		}
		if h := strings.TrimSpace(IVRConfigString(c, "headers")); h != "" {
			var m map[string]string
			if json.Unmarshal([]byte(h), &m) != nil {
				return errors.New(`headers must be a JSON object of strings, e.g. {"Authorization": "Bearer …"}`)
			}
		}
		if _, err := intRange(c, "timeout", "timeout", 5, 1, 30); err != nil {
			return err
		}
		for _, k := range []string{"responseVar", "extractedVar"} {
			if v := IVRConfigString(c, k); v != "" && !ivrVarNameRe.MatchString(v) {
				return fmt.Errorf("%q is not a variable name", v)
			}
		}
	case IVRNodeSendSMS:
		if strings.TrimSpace(IVRConfigString(c, "to")) == "" || strings.TrimSpace(IVRConfigString(c, "body")) == "" {
			return errors.New("enter who to text and the message")
		}
		if from := strings.TrimSpace(IVRConfigString(c, "from")); from != "" {
			if !IVRSMSNumberAllowed(db, tenantID, from) {
				return fmt.Errorf("%s isn't one of this tenant's SMS numbers", from)
			}
		}
	case IVRNodeCondition:
		if !IVRConditionOperators[IVRConfigString(c, "operator")] {
			return fmt.Errorf("unknown operator %q", IVRConfigString(c, "operator"))
		}
		if strings.TrimSpace(IVRConfigString(c, "variable")) == "" {
			return errors.New("choose the variable to test")
		}
		if IVRConfigString(c, "operator") == "regex" {
			if _, err := regexp.Compile(IVRConfigString(c, "value")); err != nil {
				return fmt.Errorf("pattern: %v", err)
			}
		}
	case IVRNodeSetVariable:
		if !ivrVarNameRe.MatchString(IVRConfigString(c, "name")) {
			return errors.New("variable names are letters, digits and _")
		}
	case IVRNodeTimeCondition:
		id := IVRConfigInt(c, "timeConditionId", 0)
		var n int64
		if id > 0 {
			db.Model(&TimeCondition{}).Where("id = ? AND tenant_id = ?", id, tenantID).Count(&n)
		}
		if n == 0 {
			return errors.New("choose a time condition")
		}
	case IVRNodeTransfer, IVRNodeExtension, IVRNodeQueue, IVRNodeRingGroup, IVRNodeIVRMenu, IVRNodeExternal, IVRNodeVoicemail:
		if w := IVRQueueWants(c); w.Check(db, tenantID) != nil {
			return w.Check(db, tenantID)
		}
		t, target, _ := IVRNodeDestination(n)
		return validateIVRDest(db, tenantID, t, target)
	}
	return nil
}

// checkIVRURL checks a web request URL against the outbound address rules.
// A URL with ${variables} is checked when the request is made.
func checkIVRURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return errors.New("enter a URL")
	}
	if strings.Contains(raw, "${") {
		lower := strings.ToLower(raw)
		if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
			return errors.New("only http and https URLs are allowed")
		}
		return nil
	}
	return egress.CheckURL(raw)
}

// IVRSMSNumberAllowed reports whether from is one of the tenant's
// SMS-enabled numbers. A ${variable} is checked when the message is sent.
func IVRSMSNumberAllowed(db *gorm.DB, tenantID uint, from string) bool {
	from = strings.TrimSpace(from)
	if strings.Contains(from, "${") {
		return true
	}
	var n int64
	db.Model(&Destination{}).Where("tenant_id = ? AND destination_number = ? AND sms_enabled = ?", tenantID, from, true).Count(&n)
	return n > 0
}
