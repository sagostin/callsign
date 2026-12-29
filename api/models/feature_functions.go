package models

import (
	"callsign/utils/egress"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// A feature function is what a feature code does, with typed options. The
// digits only pick the function; they never change its behaviour. Two codes
// can run the same function with different options: *97 and *98 are both
// "voicemail.check", with the mailbox set to "own" and "ask".
//
// Functions are being introduced module by module. A code with an empty
// Function still runs through its legacy Action/ActionData handling.

// FeatureParams holds a feature code's typed options. Values are strings;
// the function's schema says what each one may be.
type FeatureParams map[string]string

// Value implements driver.Valuer.
func (p FeatureParams) Value() (driver.Value, error) {
	if p == nil {
		return "{}", nil
	}
	b, err := json.Marshal(p)
	return string(b), err
}

// Scan implements sql.Scanner.
func (p *FeatureParams) Scan(value interface{}) error {
	var b []byte
	switch v := value.(type) {
	case nil:
		*p = FeatureParams{}
		return nil
	case []byte:
		b = v
	case string:
		b = []byte(v)
	default:
		return fmt.Errorf("FeatureParams: unsupported type %T", value)
	}
	m := FeatureParams{}
	if len(b) > 0 {
		if err := json.Unmarshal(b, &m); err != nil {
			return err
		}
	}
	*p = m
	return nil
}

// Feature function keys.
const (
	FnVoicemailCheck   = "voicemail.check"
	FnVoicemailDeposit = "voicemail.deposit"
	FnCallForwardSet   = "call_forward.set"
	FnDNDSet           = "dnd.set"
	FnFollowMeSet      = "follow_me.set"
	FnCallFlowToggle   = "call_flow.toggle"
	FnParkAuto         = "park.auto"
	FnParkSlot         = "park.slot"
	FnParkRetrieve     = "park.retrieve"
	FnPickupGroup      = "pickup.group"
	FnPickupDirected   = "pickup.directed"
	FnIntercom         = "intercom.call"
	FnPageGroup        = "page.group"
	FnRecordingSet     = "recording.set"
	FnQueueLogin       = "queue.login"
	FnQueueLogout      = "queue.logout"
	FnQueueToggle      = "queue.toggle"
	FnDirectory        = "directory.dial"
	FnSpeedDial        = "speed_dial.dial"
	FnCallerIDBlock    = "caller_id.block"
	FnCallerIDShow     = "caller_id.show"
	FnCallReturn       = "call_return.dial"
	FnMonitorListen    = "monitor.listen"
	FnMonitorWhisper   = "monitor.whisper"
	FnMonitorBarge     = "monitor.barge"
	FnScheduleWakeup   = "schedule.wakeup"
	FnHotDeskLogin     = "hot_desk.login"
	FnHotDeskLogout    = "hot_desk.logout"
	FnConferenceJoin   = "conference.join"
	FnAudioTest        = "audio.test"
	FnGoTo             = "goto.destination"
	FnRecordingCall    = "recording.call"
	FnTransferBlind    = "transfer.blind"
	FnTransferAttended = "transfer.attended"
	FnCustomDialplan   = "custom.dialplan"
	FnWebhook          = "webhook.call"
	// FnIntegrationRequest sends a request through one of the tenant's
	// connectors (INTEGRATIONS_DESIGN.md section 5). It replaces
	// webhook.call, which old codes keep.
	FnIntegrationRequest = "integration.request"
)

// ParamType is the kind of value a param holds.
type ParamType string

const (
	ParamEnum   ParamType = "enum"
	ParamDigits ParamType = "digits"
	// ParamDialable is a number the tenant's dialplan can route: digits,
	// *, # and a leading +.
	ParamDialable ParamType = "dialable"
	// ParamText is free text (a lot name, a URL, dialplan rows); each
	// function's handler validates what it means.
	ParamText ParamType = "text"
	// ParamConnector is one of the tenant's connectors, by ID. The handler
	// checks it belongs to the tenant.
	ParamConnector ParamType = "connector"
	// ParamOwnNumber is one of the tenant's phone numbers. The handler
	// checks it belongs to the tenant.
	ParamOwnNumber ParamType = "own_number"
	// ParamCollect is a JSON list of digits to ask for (CollectField).
	ParamCollect ParamType = "collect"
)

// ParamOption is one choice of an enum param.
type ParamOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
	Help  string `json:"help,omitempty"`
}

// FunctionParam describes one option of a function.
type FunctionParam struct {
	Key     string        `json:"key"`
	Label   string        `json:"label"`
	Help    string        `json:"help,omitempty"`
	Type    ParamType     `json:"type"`
	Options []ParamOption `json:"options,omitempty"`
	Default string        `json:"default,omitempty"`
	// ShowWhen limits the param to when another param has one of the given
	// values; hidden params are dropped on save.
	ShowWhen map[string][]string `json:"show_when,omitempty"`
	// Check, when set, validates a text value on save.
	Check func(string) error `json:"-"`
	// Optional lets a text param be empty.
	Optional bool `json:"optional,omitempty"`
}

// FeatureFunction is one thing a feature code can do.
type FeatureFunction struct {
	Key         string            `json:"key"`
	Module      ModuleKey         `json:"module"`
	Action      FeatureCodeAction `json:"action"`
	Label       string            `json:"label"`
	Description string            `json:"description"`
	Params      []FunctionParam   `json:"params"`
	// Capture explains what the code's first regex group means, when a
	// function can read it ("" = the function ignores captures).
	Capture string `json:"capture,omitempty"`
}

var (
	mailboxDigits  = regexp.MustCompile(`^\d{1,15}$`)
	dialableDigits = regexp.MustCompile(`^\+?[0-9*#]{1,32}$`)
)

// CustomDialplanValidator checks one custom.dialplan application against the
// tenant dialplan allowlist. The handlers package (dialplan_guard) sets it
// at startup; while nil, custom codes are refused.
var CustomDialplanValidator func(app, data, domain string, tenantID uint) error

func modeParam(label string) FunctionParam {
	return FunctionParam{
		Key: "mode", Label: label, Type: ParamEnum, Default: "toggle",
		Options: []ParamOption{
			{Value: "enable", Label: "Turn on"},
			{Value: "disable", Label: "Turn off"},
			{Value: "toggle", Label: "Toggle", Help: "Turns it on if it's off, off if it's on."},
		},
	}
}

// targetParams is a "which number" choice: dialled after the code, asked
// for, or fixed. Captures need a pattern with a group, e.g. ^\*80(\d+)$.
func targetParams(key, label string, withFixed bool, def string) []FunctionParam {
	opts := []ParamOption{
		{Value: "from_digits", Label: "Dialled after the code", Help: "The code needs a pattern with a capture group."},
		{Value: "ask", Label: "Ask the caller"},
	}
	params := []FunctionParam{{Key: key, Label: label, Type: ParamEnum, Default: def}}
	if withFixed {
		opts = append(opts, ParamOption{Value: "fixed", Label: "A specific number"})
		params = append(params, FunctionParam{
			Key: "fixed_" + key, Label: label + " number", Type: ParamDialable,
			ShowWhen: map[string][]string{key: {"fixed"}},
		})
	}
	params[0].Options = opts
	return params
}

func lotParam() FunctionParam {
	return FunctionParam{Key: "lot", Label: "Parking lot", Type: ParamText, Default: "default",
		Help: "Lots keep separate slot numbers. Most tenants need only \"default\"."}
}

var featureFunctions = []FeatureFunction{
	{
		Key:         FnVoicemailCheck,
		Module:      ModuleVoicemail,
		Action:      FCActionVoicemail,
		Label:       "Check voicemail",
		Description: "Listen to messages and manage greetings.",
		Params: []FunctionParam{
			{
				Key: "mailbox", Label: "Mailbox", Type: ParamEnum, Default: "own",
				Options: []ParamOption{
					{Value: "own", Label: "Caller's own mailbox"},
					{Value: "ask", Label: "Ask which mailbox", Help: "The caller enters a mailbox number, then its PIN."},
					{Value: "fixed", Label: "A specific mailbox"},
				},
			},
			{
				Key: "fixed_mailbox", Label: "Mailbox number", Type: ParamDigits,
				ShowWhen: map[string][]string{"mailbox": {"fixed"}},
			},
			{
				Key: "pin", Label: "Ask for the PIN", Type: ParamEnum, Default: "always",
				Help: "Another extension's mailbox always needs its PIN.",
				Options: []ParamOption{
					{Value: "always", Label: "Always"},
					{Value: "skip_own", Label: "Not from the mailbox's own phone, if the mailbox allows it"},
				},
			},
		},
	},
	{
		Key:         FnVoicemailDeposit,
		Module:      ModuleVoicemail,
		Action:      FCActionVoicemail,
		Label:       "Leave a voicemail",
		Description: "Send the caller straight to a mailbox to leave a message, without ringing.",
		Capture:     "mailbox number",
		Params: []FunctionParam{
			{
				Key: "mailbox", Label: "Mailbox", Type: ParamEnum, Default: "from_digits",
				Options: []ParamOption{
					{Value: "from_digits", Label: "Dialled after the code", Help: "e.g. *99101 leaves a message for 101. The code needs a pattern with a capture group, like ^\\*99(\\d+)$."},
					{Value: "fixed", Label: "A specific mailbox"},
				},
			},
			{
				Key: "fixed_mailbox", Label: "Mailbox number", Type: ParamDigits,
				ShowWhen: map[string][]string{"mailbox": {"fixed"}},
			},
			{
				Key: "greeting", Label: "Greeting", Type: ParamEnum, Default: "play",
				Options: []ParamOption{
					{Value: "play", Label: "Play the mailbox greeting"},
					{Value: "skip", Label: "Skip the greeting", Help: "Go straight to the beep."},
				},
			},
			{
				Key: "instructions", Label: "Instructions", Type: ParamEnum, Default: "mailbox",
				Options: []ParamOption{
					{Value: "mailbox", Label: "Use the mailbox's setting"},
					{Value: "skip", Label: "Skip \"record your message\""},
				},
			},
		},
	},
	{
		Key: FnCallForwardSet, Action: FCActionCallForward,
		Label: "Call forward", Description: "Forward the caller's extension, or stop forwarding.",
		Params: []FunctionParam{
			modeParam("Forwarding"),
			{
				Key: "type", Label: "Which calls", Type: ParamEnum, Default: "all",
				Options: []ParamOption{
					{Value: "all", Label: "All calls"},
					{Value: "busy", Label: "When busy"},
					{Value: "no_answer", Label: "When not answered"},
					{Value: "not_registered", Label: "When the phone is offline"},
				},
			},
			{
				Key: "destination", Label: "Forward to", Type: ParamEnum, Default: "ask",
				Help: "Used when forwarding is turned on.",
				Options: []ParamOption{
					{Value: "ask", Label: "Ask the caller", Help: "Toggle asks only when the extension has no saved number."},
					{Value: "from_digits", Label: "Dialled after the code", Help: "e.g. *721005. The code needs a capture group."},
					{Value: "fixed", Label: "A specific number"},
				},
			},
			{Key: "fixed_destination", Label: "Forward-to number", Type: ParamDialable,
				ShowWhen: map[string][]string{"destination": {"fixed"}}},
		},
	},
	{
		Key: FnDNDSet, Action: FCActionDND,
		Label: "Do not disturb", Description: "Stop the caller's extension ringing; callers follow its busy handling.",
		Params: []FunctionParam{modeParam("Do not disturb")},
	},
	{
		Key: FnFollowMeSet, Action: FCActionFollowMe,
		Label: "Follow me", Description: "Turn the caller's follow me on or off. Its numbers are set on the extension; turning it on with none set is refused.",
		Params: []FunctionParam{modeParam("Follow me")},
	},
	{
		Key: FnCallFlowToggle, Action: FCActionCallFlowToggle,
		Label: "Switch a call flow", Description: "Move a call flow (day/night switch) to its next mode.",
		Params: []FunctionParam{
			{Key: "call_flow", Label: "Call flow", Type: ParamEnum, Default: "ask",
				Options: []ParamOption{
					{Value: "from_digits", Label: "Dialled after the code", Help: "The call flow's extension, e.g. *67300 switches the flow on 300."},
					{Value: "ask", Label: "Ask the caller", Help: "Skipped when the tenant has only one call flow."},
					{Value: "fixed", Label: "A specific call flow"},
					{Value: "all", Label: "Every call flow of the tenant"},
				}},
			{Key: "fixed_call_flow", Label: "Call flow extension", Type: ParamDialable,
				ShowWhen: map[string][]string{"call_flow": {"fixed"}}},
		},
		Capture: "call flow extension",
	},
	{
		Key: FnParkAuto, Action: FCActionPark,
		Label: "Park (next free slot)", Description: "Park the call in the first free slot and announce it.",
		Params: []FunctionParam{lotParam(),
			{Key: "announce", Label: "Announce the slot", Type: ParamEnum, Default: "yes",
				Options: []ParamOption{{Value: "yes", Label: "Yes"}, {Value: "no", Label: "No"}}}},
	},
	{
		Key: FnParkSlot, Action: FCActionParkSlot,
		Label: "Park in a slot", Description: "Park the call in a chosen slot.",
		Params:  append(targetParams("slot", "Slot", true, "from_digits"), lotParam()),
		Capture: "slot number",
	},
	{
		Key: FnParkRetrieve, Action: FCActionParkRetrieve,
		Label: "Pick up a parked call", Description: "Connect to the call parked in a slot.",
		Params:  append(targetParams("slot", "Slot", true, "from_digits"), lotParam()),
		Capture: "slot number",
	},
	{
		Key: FnPickupGroup, Action: FCActionPickup,
		Label: "Group pickup", Description: "Answer a call ringing in the caller's pickup group.",
	},
	{
		Key: FnPickupDirected, Action: FCActionPickup,
		Label: "Directed pickup", Description: "Answer a call ringing at a given extension.",
		Params:  targetParams("extension", "Extension", false, "from_digits"),
		Capture: "extension",
	},
	{
		Key: FnIntercom, Action: FCActionIntercom,
		Label: "Intercom", Description: "Call an extension that answers automatically on speaker.",
		Params:  targetParams("extension", "Extension", true, "from_digits"),
		Capture: "extension",
	},
	{
		Key: FnPageGroup, Action: FCActionPageGroup,
		Label: "Page a group", Description: "One-way announcement to every phone in a paging group.",
		Params:  targetParams("group", "Paging group", true, "ask"),
		Capture: "paging group extension",
	},
	{
		Key: FnRecordingSet, Module: ModuleRecording, Action: FCActionRecord,
		Label: "Automatic call recording", Description: "Turn automatic recording of the caller's calls on or off.",
		Params: []FunctionParam{modeParam("Recording")},
	},
	{
		Key: FnQueueLogin, Module: ModuleCallCenter, Action: FCActionQueueLogin,
		Label: "Agent log in", Description: "Make the caller available in every queue they're an agent of.",
	},
	{
		Key: FnQueueLogout, Module: ModuleCallCenter, Action: FCActionQueueLogout,
		Label: "Agent log out", Description: "Stop queue calls to the caller.",
	},
	{
		Key: FnDirectory, Action: FCActionDirectory,
		Label: "Dial by name", Description: "The caller spells part of a name on the keypad, hears the matches and presses 1 to be put through. Lists enabled extensions with a name that are shown in the directory.",
		Params: []FunctionParam{
			{Key: "search_by", Label: "Search by", Type: ParamEnum, Default: "either",
				Options: []ParamOption{
					{Value: "either", Label: "First or last name"},
					{Value: "last", Label: "Last name"},
					{Value: "first", Label: "First name"},
				}},
		},
	},
	{
		Key: FnScheduleWakeup, Module: ModuleScheduledCalls, Action: FCActionWakeup,
		Label: "Wake-up call", Description: "The caller enters a time as four digits (24-hour clock), hears it read back and presses 1 to set it. Dialled again, it says the call already set and offers to keep, change or cancel it. Rings the extension the phone is signed in as.",
		Params: []FunctionParam{
			{Key: "confirm", Label: "When it rings", Type: ParamEnum, Default: "yes",
				Options: []ParamOption{
					{Value: "yes", Label: "Press 1 to confirm, 2 to snooze", Help: "Tries twice more, 5 minutes apart, until someone presses 1."},
					{Value: "no", Label: "Just play the message"},
				}},
		},
	},
	{
		Key: FnAudioTest, Action: FCActionAudioTest,
		Label: "Audio test", Description: "Plays the caller something to check their phone and connection with, until they hang up or 10 minutes pass.",
		Params: []FunctionParam{
			{Key: "test", Label: "What they hear", Type: ParamEnum, Default: "echo",
				Options: []ParamOption{
					{Value: "echo", Label: "Their own voice", Help: "Sound has to work both ways: hearing nothing back means it's lost on the way in or out."},
					{Value: "music", Label: "Hold music", Help: "What people hear when the caller's extension puts them on hold."},
					{Value: "tone", Label: "Steady test tone", Help: "A 1004 Hz tone. Gaps or crackle in it point to the network."},
				}},
		},
	},
	{
		Key: FnQueueToggle, Module: ModuleCallCenter, Action: FCActionQueueToggle,
		Label: "Agent log in / out", Description: "Log the caller in to their queues, or out if they're already in (on a break counts as in).",
		Params: []FunctionParam{modeParam("Agent status")},
	},
	{
		Key: FnCallerIDBlock, Action: FCActionCallerIDBlock,
		Label: "Hide caller ID", Description: "Call a number without showing the caller's number (*67 then the number).",
		Params: []FunctionParam{
			{Key: "number", Label: "Number to call", Type: ParamEnum, Default: "from_digits",
				Options: []ParamOption{
					{Value: "from_digits", Label: "Dialled after the code", Help: "*674155550100 calls 4155550100 without caller ID; the code alone asks for the number."},
					{Value: "ask", Label: "Ask the caller"},
				}},
		},
		Capture: "number",
	},
	{
		Key: FnCallerIDShow, Action: FCActionCallerIDShow,
		Label: "Show another number", Description: "Call a number showing one of the tenant's phone numbers instead of the caller's usual one, for that call only. Emergency calls always show the usual emergency number.",
		Params: []FunctionParam{
			{Key: "show", Label: "Number to show", Type: ParamOwnNumber},
			{Key: "show_name", Label: "Name to show", Type: ParamText, Optional: true, Check: checkCallerName,
				Help: "Empty shows the caller's usual name. Many carriers replace the name with their own."},
			{Key: "number", Label: "Number to call", Type: ParamEnum, Default: "from_digits",
				Options: []ParamOption{
					{Value: "from_digits", Label: "Dialled after the code", Help: "With the code *41, *414155550100 calls 4155550100; the code alone asks for the number."},
					{Value: "ask", Label: "Ask the caller"},
				}},
		},
		Capture: "number",
	},
	{
		Key: FnMonitorListen, Action: FCActionMonitor,
		Label: "Listen to a call", Description: "Listen silently to an extension's call. While listening: 1 talks to the other party, 2 to the extension, 3 to both, 0 back to listening. Needs the Monitor calls permission.",
		Params:  targetParams("extension", "Extension", false, "from_digits"),
		Capture: "extension",
	},
	{
		Key: FnMonitorWhisper, Action: FCActionMonitor,
		Label: "Whisper on a call", Description: "Talk to an extension during its call without the other party hearing (coaching). Needs the Monitor calls permission.",
		Params:  targetParams("extension", "Extension", false, "from_digits"),
		Capture: "extension",
	},
	{
		Key: FnMonitorBarge, Action: FCActionMonitor,
		Label: "Barge into a call", Description: "Join an extension's call so all three can talk. Needs the Monitor calls permission.",
		Params:  targetParams("extension", "Extension", false, "from_digits"),
		Capture: "extension",
	},
	{
		Key: FnHotDeskLogin, Action: FCActionHotDesk,
		Label: "Hot desk log in", Description: "Log in on a shared phone as an extension, with its voicemail PIN (*501001, or *50 alone to be asked). The phone then rings for that extension and calls out as it. Works only on phones with hot desking on.",
		Params:  targetParams("extension", "Extension", false, "from_digits"),
		Capture: "extension",
	},
	{
		Key: FnHotDeskLogout, Action: FCActionHotDesk,
		Label: "Hot desk log out", Description: "Log out of the shared phone dialled from.",
	},
	{
		Key: FnCallReturn, Action: FCActionCallReturn,
		Label: "Call back the last caller", Description: "Call whoever last called the caller's extension, unless they withheld their number.",
	},
	{
		Key: FnSpeedDial, Action: FCActionSpeedDial,
		Label: "Speed dial", Description: "Dial a saved number by its slot.",
		Params: []FunctionParam{
			{Key: "target", Label: "Number", Type: ParamEnum, Default: "slot",
				Options: []ParamOption{
					{Value: "slot", Label: "From the speed dial list", Help: "The digits after the code pick the slot in the tenant's speed dial list with this code as its prefix."},
					{Value: "fixed", Label: "A specific number"},
				}},
			{Key: "fixed_target", Label: "Number to dial", Type: ParamDialable,
				ShowWhen: map[string][]string{"target": {"fixed"}}},
		},
		Capture: "slot",
	},
	{
		Key: FnConferenceJoin, Module: ModuleConference, Action: FCActionConference,
		Label: "Join a conference", Description: "Go to a conference room.",
		Params: []FunctionParam{
			{Key: "room", Label: "Room", Type: ParamEnum, Default: "own",
				Options: []ParamOption{
					{Value: "own", Label: "The room numbered like the caller's extension"},
					{Value: "from_digits", Label: "Dialled after the code"},
					{Value: "ask", Label: "Ask the caller"},
					{Value: "fixed", Label: "A specific room"},
				}},
			{Key: "fixed_room", Label: "Room extension", Type: ParamDialable,
				ShowWhen: map[string][]string{"room": {"fixed"}}},
		},
		Capture: "room",
	},
	{
		Key: FnGoTo, Action: FCActionTransfer,
		Label: "Go to a number", Description: "Send the caller to any number the tenant can dial: an extension, a queue, an IVR, an outside number.",
		Params: []FunctionParam{{Key: "destination", Label: "Destination", Type: ParamDialable}},
	},
	{
		Key: FnRecordingCall, Module: ModuleRecording, Action: FCActionRecord,
		Label:       "Record during a call",
		Description: "Pressed during a call to start recording it, and again to stop. Works on the tenant's own extensions, never for outside callers.",
	},
	{
		Key: FnTransferBlind, Action: FCActionTransfer,
		Label:       "Transfer during a call",
		Description: "Pressed during a call, then the number and #: the other person is sent there and your call ends. Works on the tenant's own extensions, never for outside callers.",
	},
	{
		Key: FnTransferAttended, Action: FCActionTransfer,
		Label:       "Ask first, then transfer during a call",
		Description: "Pressed during a call, then the number and #: the other person hears hold music while you speak to whoever answers. Hang up to join them, or press # to go back to the caller.",
	},
	{
		Key: FnCustomDialplan, Action: FCActionCustom,
		Label: "Custom dialplan", Description: "Run FreeSWITCH applications, one \"application data\" per line. Only allowed applications run.",
		Params: []FunctionParam{{Key: "commands", Label: "Applications", Type: ParamText,
			Help: "One per line, e.g. \"playback ivr/ivr-welcome.wav\". ${caller_id}, ${extension} (the extension the phone signed in as), ${domain} and captures like ${1} are filled in."}},
	},
	{
		Key: FnIntegrationRequest, Action: FCActionWebhook,
		Label: "Send a request to a connector",
		Description: "Tell another system something happened (a room's status, a minibar charge), signed and retried, " +
			"or ask it what to do next and act on its answer.",
		Params: []FunctionParam{
			{Key: "connector", Label: "Connector", Type: ParamConnector,
				Help: "Where the request goes: one of this tenant's connectors (Integrations), with its address, sign-in and signing secret."},
			{Key: "request_key", Label: "Request name", Type: ParamText, Check: checkRequestKey,
				Help: "A label the receiver switches on, such as room_status or minibar."},
			{Key: "path", Label: "Path", Type: ParamText, Optional: true, Check: checkRequestPath,
				Help: "Added to the connector's address. ${extension}, ${code} and captures like ${1} are filled in."},
			{Key: "collect", Label: "Ask for digits first", Type: ParamCollect, Optional: true, Check: checkCollect,
				Help: "Up to 3 entries, each spoken as a prompt, such as an item code and then a quantity."},
			{Key: "mode", Label: "When the caller hangs up", Type: ParamEnum, Default: "fire_and_forget",
				Options: []ParamOption{
					{Value: "fire_and_forget", Label: "Queue it, retry until it gets through",
						Help: "The caller hears the confirmation at once; a receiver that's down gets it later."},
					{Value: "wait", Label: "Wait for the answer",
						Help: "Up to the timeout. The answer can play or say something, transfer the caller, or hang up."},
				}},
			{Key: "timeout_ms", Label: "Wait up to (ms)", Type: ParamDigits, Default: "4000",
				ShowWhen: map[string][]string{"mode": {"wait"}}},
			{Key: "on_success", Label: "Say when it worked", Type: ParamText, Optional: true, Check: checkSpoken,
				Help: "Empty plays a confirmation tone."},
			{Key: "on_failure", Label: "Say when it didn't", Type: ParamText, Optional: true, Check: checkSpoken,
				Help: "Empty plays an error tone."},
		},
		Capture: "sent to the receiver as captures.1",
	},
	{
		Key: FnWebhook, Action: FCActionWebhook,
		Label: "Call a webhook (old)", Description: "Request a URL, then play a confirmation tone. New codes send a request to a connector instead.",
		Params: []FunctionParam{
			{Key: "url", Label: "URL", Type: ParamText, Check: checkWebhookURL,
				Help: "http(s) only, and not a private or local address. ${caller_id}, ${extension} (the extension the phone signed in as; trust this, not caller_id), ${domain}, ${code}, ${uuid} and captures are filled in."},
			{Key: "method", Label: "Method", Type: ParamEnum, Default: "GET",
				Options: []ParamOption{{Value: "GET", Label: "GET"}, {Value: "POST", Label: "POST"}}},
		},
	},
}

// FeatureFunctions returns the function registry.
func FeatureFunctions() []FeatureFunction {
	out := make([]FeatureFunction, len(featureFunctions))
	for i, f := range featureFunctions {
		if f.Params == nil {
			f.Params = []FunctionParam{} // JSON [] rather than null
		}
		out[i] = f
	}
	return out
}

// LookupFeatureFunction returns a function by key.
func LookupFeatureFunction(key string) (FeatureFunction, bool) {
	for _, f := range featureFunctions {
		if f.Key == key {
			return f, true
		}
	}
	return FeatureFunction{}, false
}

func (p FunctionParam) visible(params FeatureParams) bool {
	for dep, values := range p.ShowWhen {
		ok := false
		for _, v := range values {
			if params[dep] == v {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

// NormalizeParams validates params against the function's schema and
// returns them with defaults filled in, hidden params dropped and unknown
// keys rejected.
func (f FeatureFunction) NormalizeParams(in FeatureParams) (FeatureParams, error) {
	known := map[string]bool{}
	for _, p := range f.Params {
		known[p.Key] = true
	}
	for k := range in {
		if !known[k] {
			return nil, fmt.Errorf("%s has no option %q", f.Label, k)
		}
	}
	out := FeatureParams{}
	// Enums first, so ShowWhen sees their final values.
	for _, p := range f.Params {
		if p.Type != ParamEnum {
			continue
		}
		v := in[p.Key]
		if v == "" {
			v = p.Default
		}
		valid := false
		for _, o := range p.Options {
			if o.Value == v {
				valid = true
				break
			}
		}
		if !valid {
			return nil, fmt.Errorf("%s: %q is not a valid choice", p.Label, v)
		}
		out[p.Key] = v
	}
	for _, p := range f.Params {
		if p.Type == ParamEnum || !p.visible(out) {
			continue
		}
		v := in[p.Key]
		if v == "" {
			v = p.Default
		}
		switch p.Type {
		case ParamDigits:
			if !mailboxDigits.MatchString(v) {
				return nil, fmt.Errorf("%s must be digits", p.Label)
			}
		case ParamDialable:
			if !dialableDigits.MatchString(v) {
				return nil, fmt.Errorf("%s must be a number (digits, * and #)", p.Label)
			}
		case ParamOwnNumber:
			if v == "" || !ValidCallerIDNumber(v) {
				return nil, fmt.Errorf("%s: choose a phone number", p.Label)
			}
		case ParamConnector:
			if !mailboxDigits.MatchString(v) || v == "0" {
				return nil, fmt.Errorf("Choose a connector")
			}
		case ParamText, ParamCollect:
			if strings.TrimSpace(v) == "" {
				if p.Optional {
					continue
				}
				return nil, fmt.Errorf("%s is required", p.Label)
			}
			if len(v) > 2000 {
				return nil, fmt.Errorf("%s is too long", p.Label)
			}
			if p.Check != nil {
				if err := p.Check(v); err != nil {
					return nil, fmt.Errorf("%s: %v", p.Label, err)
				}
			}
		}
		out[p.Key] = v
	}
	return out, nil
}

// legacyVoicemailParams maps the old voicemail ActionData strings to typed
// params: "check_own"/"" -> own, "check_any" -> ask, digits -> fixed.
func legacyVoicemailParams(actionData string) FeatureParams {
	switch actionData {
	case "", "check_own":
		return FeatureParams{"mailbox": "own", "pin": "always"}
	case "check_any":
		return FeatureParams{"mailbox": "ask", "pin": "always"}
	}
	if mailboxDigits.MatchString(actionData) {
		return FeatureParams{"mailbox": "fixed", "fixed_mailbox": actionData, "pin": "always"}
	}
	return FeatureParams{"mailbox": "own", "pin": "always"}
}

// hasCaptureGroup reports whether a regex has at least one capture group.
func hasCaptureGroup(expr string) bool {
	re, err := regexp.Compile(expr)
	return err == nil && re.NumSubexp() > 0
}

// capturingValues are param values that read the code's first capture group.
var capturingValues = map[string]bool{"from_digits": true, "slot": true}

// CustomCommand is one row of a custom.dialplan code.
type CustomCommand struct{ App, Data string }

// ParseCustomCommands splits custom.dialplan rows: one "application data"
// per line. The legacy "a|b|c" form is accepted too.
func ParseCustomCommands(rows string) []CustomCommand {
	var out []CustomCommand
	for _, line := range strings.FieldsFunc(rows, func(r rune) bool { return r == '\n' || r == '|' }) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, " ", 2)
		c := CustomCommand{App: strings.ToLower(parts[0])}
		if len(parts) > 1 {
			c.Data = strings.TrimSpace(parts[1])
		}
		out = append(out, c)
	}
	return out
}

var customPlaceholder = regexp.MustCompile(`\$\{(\d+|caller_id|extension|code|tenant_id)\}`)

// CheckCustomCommands validates custom.dialplan rows for a tenant domain
// ("" = not known yet: a transfer must then use ${domain_name}). With no
// validator registered nothing may run.
func CheckCustomCommands(rows, domain string, tenantID uint) error {
	cmds := ParseCustomCommands(rows)
	if len(cmds) == 0 {
		return errors.New("Applications: add at least one line")
	}
	if CustomDialplanValidator == nil {
		return errors.New("custom dialplan codes are not available")
	}
	for _, c := range cmds {
		// Placeholders are digits by the time the code runs, when this is
		// checked again.
		data := strings.ReplaceAll(c.Data, "${domain}", "${domain_name}")
		data = customPlaceholder.ReplaceAllString(data, "1")
		if err := CustomDialplanValidator(c.App, data, domain, tenantID); err != nil {
			return err
		}
	}
	return nil
}

// TypedFunction returns the code's function and params. Codes saved before
// typed functions existed are mapped from their action, ActionData, code
// and per-action columns; ("", nil) means the code has no typed form
// (Lua).
func (fc *FeatureCode) TypedFunction() (string, FeatureParams) {
	if fc.Function != "" {
		p := FeatureParams{}
		for k, v := range fc.Params {
			p[k] = v
		}
		return fc.Function, p
	}
	capture := hasCaptureGroup(fc.CodeRegex)
	mode := func(on, off string) string {
		switch {
		case fc.ActionData == "enable" || (on != "" && fc.Code == on):
			return "enable"
		case fc.ActionData == "disable" || (off != "" && fc.Code == off):
			return "disable"
		}
		return "toggle"
	}
	target := func(key string, fixedOK bool) FeatureParams {
		switch {
		case capture:
			return FeatureParams{key: "from_digits"}
		case fixedOK && fc.ActionData != "" && dialableDigits.MatchString(fc.ActionData):
			return FeatureParams{key: "fixed", "fixed_" + key: fc.ActionData}
		}
		return FeatureParams{key: "ask"}
	}
	lot := fc.ParkLotName
	if lot == "" {
		lot = "default"
	}
	switch fc.Action {
	case FCActionVoicemail:
		return FnVoicemailCheck, legacyVoicemailParams(fc.ActionData)
	case FCActionCallForward:
		return FnCallForwardSet, FeatureParams{"mode": mode("*72", "*73"), "type": "all", "destination": "ask"}
	case FCActionDND:
		return FnDNDSet, FeatureParams{"mode": mode("*78", "*79")}
	case FCActionCallFlowToggle:
		if capture {
			return FnCallFlowToggle, FeatureParams{"call_flow": "from_digits"}
		}
		return FnCallFlowToggle, FeatureParams{"call_flow": "ask"}
	case FCActionPark:
		announce := "yes"
		if !fc.ParkAnnounce {
			announce = "no"
		}
		return FnParkAuto, FeatureParams{"lot": lot, "announce": announce}
	case FCActionParkSlot, FCActionParkRetrieve:
		p := target("slot", true)
		p["lot"] = lot
		if fc.Action == FCActionParkSlot {
			return FnParkSlot, p
		}
		return FnParkRetrieve, p
	case FCActionPickup:
		if capture || fc.ActionData == "directed" {
			return FnPickupDirected, target("extension", false)
		}
		return FnPickupGroup, FeatureParams{}
	case FCActionIntercom:
		return FnIntercom, target("extension", true)
	case FCActionPageGroup:
		// A legacy code's GroupID is still honoured by the handler.
		return FnPageGroup, target("group", true)
	case FCActionRecord:
		return FnRecordingSet, FeatureParams{"mode": mode("", "")}
	case FCActionQueueLogin:
		return FnQueueLogin, FeatureParams{}
	case FCActionQueueLogout:
		return FnQueueLogout, FeatureParams{}
	case FCActionDirectory:
		return FnDirectory, FeatureParams{"search_by": "either"}
	case FCActionWakeup:
		return FnScheduleWakeup, FeatureParams{"confirm": "yes"}
	case FCActionAudioTest:
		return FnAudioTest, FeatureParams{"test": "echo"}
	case FCActionQueueToggle:
		return FnQueueToggle, FeatureParams{"mode": mode("", "")}
	case FCActionSpeedDial:
		if fc.ActionData != "" && dialableDigits.MatchString(fc.ActionData) {
			return FnSpeedDial, FeatureParams{"target": "fixed", "fixed_target": fc.ActionData}
		}
		return FnSpeedDial, FeatureParams{"target": "slot"}
	case FCActionConference:
		if capture {
			return FnConferenceJoin, FeatureParams{"room": "from_digits"}
		}
		return FnConferenceJoin, FeatureParams{"room": "own"}
	case FCActionTransfer:
		if fc.TransferDest != "" {
			return FnGoTo, FeatureParams{"destination": fc.TransferDest}
		}
		switch fc.ActionData {
		case "blind":
			return FnTransferBlind, FeatureParams{}
		case "attended":
			return FnTransferAttended, FeatureParams{}
		}
	case FCActionCustom:
		return FnCustomDialplan, FeatureParams{"commands": strings.Join(strings.Split(fc.ActionData, "|"), "\n")}
	case FCActionWebhook:
		method := fc.WebhookMethod
		if method == "" {
			method = "GET"
		}
		return FnWebhook, FeatureParams{"url": fc.WebhookURL, "method": method}
	}
	return "", nil
}

// templateVar matches a ${name} placeholder in a webhook URL.
var templateVar = regexp.MustCompile(`\$\{[^}]*\}`)

// checkWebhookURL refuses a webhook URL that could only reach the server's
// own network. Placeholders are filled with a harmless value first; the
// request itself is checked again after substitution and DNS resolution.
func checkWebhookURL(v string) error {
	return egress.CheckURL(templateVar.ReplaceAllString(v, "x"))
}

// CollectField is one entry a request code asks for before it sends.
type CollectField struct {
	Name       string `json:"name"`       // the key in "collected"
	Prompt     string `json:"prompt"`     // spoken before reading
	Min        int    `json:"min"`        // fewest digits
	Max        int    `json:"max"`        // most digits
	Terminator string `json:"terminator"` // "#" or "" (none)
}

// MaxCollectFields is how many entries a code may ask for.
const MaxCollectFields = 3

var (
	requestKeyRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,39}$`)
	collectNameRe  = regexp.MustCompile(`^[a-z][a-z0-9_]{0,23}$`)
	requestPathBad = regexp.MustCompile(`[\s#?]|\.\.`)
)

// ParseCollect reads a collect param; an empty one is no entries.
func ParseCollect(v string) ([]CollectField, error) {
	if strings.TrimSpace(v) == "" {
		return nil, nil
	}
	var out []CollectField
	if err := json.Unmarshal([]byte(v), &out); err != nil {
		return nil, errors.New("isn't a list of entries")
	}
	return out, nil
}

func checkCollect(v string) error {
	fields, err := ParseCollect(v)
	if err != nil {
		return err
	}
	if len(fields) > MaxCollectFields {
		return fmt.Errorf("at most %d entries", MaxCollectFields)
	}
	seen := map[string]bool{}
	for _, f := range fields {
		switch {
		case !collectNameRe.MatchString(f.Name):
			return fmt.Errorf("%q: names are lower-case letters, digits and _, such as item", f.Name)
		case seen[f.Name]:
			return fmt.Errorf("%q is used twice", f.Name)
		case f.Min < 1 || f.Max < f.Min || f.Max > 20:
			return fmt.Errorf("%s: 1 to 20 digits, the fewest no more than the most", f.Name)
		case f.Terminator != "" && f.Terminator != "#":
			return fmt.Errorf("%s: the end key is # or none", f.Name)
		case strings.TrimSpace(f.Prompt) == "" || len(f.Prompt) > 300:
			return fmt.Errorf("%s: a prompt of up to 300 characters is needed", f.Name)
		}
		seen[f.Name] = true
	}
	return nil
}

func checkRequestKey(v string) error {
	if !requestKeyRe.MatchString(v) {
		return errors.New("lower-case letters, digits, _, . and -, up to 40")
	}
	return nil
}

func checkRequestPath(v string) error {
	if len(v) > 200 || requestPathBad.MatchString(templateVar.ReplaceAllString(v, "x")) {
		return errors.New("a path such as /rooms/${extension}, without spaces, ? or ..")
	}
	return nil
}

func checkSpoken(v string) error {
	if len(v) > 300 {
		return errors.New("up to 300 characters")
	}
	return nil
}

// checkCallerName checks a name to show on outside calls.
func checkCallerName(v string) error {
	if len([]rune(v)) > 40 {
		return errors.New("use up to 40 characters")
	}
	if strings.ContainsAny(v, "<>\"'$|\\{}[];\n\r") {
		return errors.New("use letters, digits, spaces and simple punctuation")
	}
	return nil
}
