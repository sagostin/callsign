// Package route is the single source of truth for how the FreeSWITCH dialplan
// hands calls to CallSign's outbound ESL modules.
//
// Every module shares ONE outbound socket listener. The dialplan sets the
// channel variable callsign_app=<module> and then runs
// <action application="socket" data="<addr> async full"/>; the ESL dispatcher
// reads the variable from the connect reply and hands the connection to the
// matching module.
//
// This package has no dependencies beyond the standard library so that both
// models (stored dialplan templates) and handlers (generated dialplan XML) can
// import it without creating import cycles.
package route

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
)

// VarName is the channel variable that selects the module.
const VarName = "callsign_app"

// Module names. These must match each module's Service.Name().
const (
	CallControl  = "callcontrol"
	Voicemail    = "voicemail"
	Queue        = "queue"
	Conference   = "conference"
	FeatureCodes = "featurecodes"
	IVR          = "ivr"
	Fax          = "fax"
	AccountCode  = "accountcode"
	Wake         = "wake"
)

// CodeTagsVar tells the account code module which codes to take: lists of
// tags, of each of which a code needs one.
const CodeTagsVar = "callsign_code_tags"

// CodeAnyVar tells it instead to take whatever is entered, with this many
// digits ("4-8").
const CodeAnyVar = "callsign_code_any"

// JoinCodeTags and SplitCodeTags are CodeTagsVar's form.
func JoinCodeTags(need [][]string) string {
	var lists []string
	for _, tags := range need {
		if len(tags) > 0 {
			lists = append(lists, strings.Join(tags, ","))
		}
	}
	return strings.Join(lists, ";")
}

func SplitCodeTags(s string) (need [][]string) {
	for _, list := range strings.FieldsFunc(s, func(r rune) bool { return r == ';' }) {
		need = append(need, strings.Split(list, ","))
	}
	return need
}

// DefaultAddress is the listen address used when none is configured.
const DefaultAddress = "127.0.0.1:9001"

var (
	mu      sync.RWMutex
	address = DefaultAddress
)

// SetAddress sets the outbound socket address used in generated dialplan XML.
// Call once at startup, before any dialplan is generated.
func SetAddress(addr string) {
	if strings.TrimSpace(addr) == "" {
		addr = DefaultAddress
	}
	mu.Lock()
	address = addr
	mu.Unlock()
}

// Address returns the outbound socket address.
func Address() string {
	mu.RLock()
	defer mu.RUnlock()
	return address
}

// SocketActions returns the dialplan actions that hand the call to the given
// module: a set of callsign_app followed by the socket application. Each line
// is prefixed with indent and terminated with a newline.
func SocketActions(app, indent string) string {
	return fmt.Sprintf("%s<action application=\"set\" data=\"%s=%s\"/>\n%s<action application=\"socket\" data=\"%s async full\"/>\n",
		indent, VarName, app, indent, Address())
}

// InCallSocketActions is SocketActions for something pressed during a call.
// The key press runs inside the call's bridge, where FreeSWITCH holds back
// the commands of an "async" socket until the bridge ends; without it they
// run one by one as they arrive.
func InCallSocketActions(app, indent string) string {
	return strings.Replace(SocketActions(app, indent), " async full\"", " full\"", 1)
}

// Infer picks a module for a connection that arrived without callsign_app set
// (for example from dialplan XML stored before callsign_app existed). get
// returns a header from the connect reply. go-eventsocket re-cases header
// keys, so channel variables are looked up as "Variable_<name>".
func Infer(get func(string) string) string {
	switch {
	case get("Variable_ring_group_uuid") != "":
		return CallControl
	case get("Variable_feature_code_uuid") != "":
		return FeatureCodes
	case get("Variable_conference_uuid") != "":
		return Conference
	case get("Variable_queue_name") != "":
		return Queue
	case get("Variable_voicemail_action") != "", get("Caller-Destination-Number") == "vmain":
		return Voicemail
	}
	return CallControl
}

// legacySocket matches socket actions from the old one-listener-per-module
// layout, where the module was selected by loopback IP (127.0.0.N:9001).
var legacySocket = regexp.MustCompile(`([ \t]*)<action application="socket" data="127\.0\.0\.([1-7]):9001 async full"\s*/>`)

// legacyApps maps the old loopback octet to the module that should handle it.
// .3 was never bound by any module; the dialplan used it for queues.
var legacyApps = map[string]string{
	"1": CallControl,
	"2": Voicemail,
	"3": Queue,
	"4": Conference,
	"5": Queue,
	"6": FeatureCodes,
	"7": IVR,
}

// RewriteLegacy converts old per-module socket actions in stored dialplan XML
// to the single-listener form. It returns the new XML and whether it changed.
// XML that already sets callsign_app is left alone, so it is safe to run on
// every startup.
func RewriteLegacy(xml string) (string, bool) {
	if strings.Contains(xml, VarName+"=") || !legacySocket.MatchString(xml) {
		return xml, false
	}
	out := legacySocket.ReplaceAllStringFunc(xml, func(m string) string {
		sub := legacySocket.FindStringSubmatch(m)
		return strings.TrimSuffix(SocketActions(legacyApps[sub[2]], sub[1]), "\n")
	})
	return out, out != xml
}

// QueueSurvey is the internal extension a queue's caller goes to when their
// agent hangs up, if the queue has a survey.
const QueueSurvey = "queuesurvey"

// VoicemailDepositPrefix starts the internal extension that leaves a message
// in a mailbox: "vmdeposit-<mailbox>". Inbound routes, IVRs, time conditions
// and the IVR flow engine transfer there. It is not a feature code, so a
// tenant can renumber or remove its dialable deposit code (*99 by default)
// without breaking those destinations.
const VoicemailDepositPrefix = "vmdeposit-"

// VoicemailDepositExtension is the internal extension for mailbox.
func VoicemailDepositExtension(mailbox string) string {
	return VoicemailDepositPrefix + mailbox
}

// VoicemailDepositMailbox returns the mailbox in a dialled deposit
// extension. It also accepts the old *99<mailbox> form.
func VoicemailDepositMailbox(dest string) string {
	if m, ok := strings.CutPrefix(dest, VoicemailDepositPrefix); ok {
		return m
	}
	return strings.TrimPrefix(dest, "*99")
}

// FaxReceivePrefix starts the internal extension that receives a fax into
// a fax box: "faxbox-<box id>". Inbound numbers, IVR options and other
// destinations of type fax_box transfer there.
const FaxReceivePrefix = "faxbox-"

// FaxReceiveExtension is the internal extension for a fax box.
func FaxReceiveExtension(boxID uint) string {
	return fmt.Sprintf("%s%d", FaxReceivePrefix, boxID)
}

// FaxLineVar is set by the directory on the calls of a fax line (its
// extension number). Outbound routes hand those calls to the fax module
// with FaxModeVar=FaxModeBridgeOut, which bridges them to the carrier.
const (
	FaxLineVar       = "callsign_fax_line"
	FaxModeVar       = "fax_mode"
	FaxModeBridgeOut = "bridge_out"
)

// FaxDetectSeconds is how long a number with fax detection listens for
// fax tones (CNG, a beep every 3.5 s) after answering.
const FaxDetectSeconds = 5
