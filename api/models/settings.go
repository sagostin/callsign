package models

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Settings inheritance (FusionPBX's Default / Domain / User settings, typed).
//
// Every setting is declared once in settingRegistry with its type, limits and
// default. A value can be set at four scopes, and the most specific one wins:
//
//	extension → tenant → plan (TenantProfile) → system → registry default
//
// A value set at the system or plan scope can be locked. A locked value
// can't be overridden below it: lower values are ignored and can't be saved.
//
// System, plan and tenant values live in setting_values. Extension values
// live in the extension's and mailbox's own columns (call_timeout,
// max_messages, ...), where NULL means "inherit"; callers pass them to
// ResolveSettings as overrides.

// SettingScope is where a value is set.
type SettingScope string

const (
	SettingScopeSystem    SettingScope = "system"
	SettingScopeProfile   SettingScope = "profile"
	SettingScopeTenant    SettingScope = "tenant"
	SettingScopeExtension SettingScope = "extension"
)

// scopeOrder runs from the broadest scope to the most specific.
var scopeOrder = []SettingScope{SettingScopeSystem, SettingScopeProfile, SettingScopeTenant, SettingScopeExtension}

func scopeRank(s SettingScope) int {
	for i, x := range scopeOrder {
		if x == s {
			return i
		}
	}
	return -1
}

// SettingType is a setting's value type.
type SettingType string

const (
	SettingInt  SettingType = "int"
	SettingBool SettingType = "bool"
	// SettingChoice is one of Options' values (a string).
	SettingChoice SettingType = "choice"
	// SettingMusic is hold music: HoldMusicAuto, silence or a stream. What
	// can be picked depends on who is asking (HoldMusicOptions).
	SettingMusic SettingType = "music"
	// SettingLanguage is a sound pack: LanguageAuto or one of those
	// installed (LanguageOptions).
	SettingLanguage SettingType = "language"
	// SettingVoice is a voice that reads text aloud (SplitVoice). What can
	// be picked depends on the speech providers there are.
	SettingVoice SettingType = "voice"
	// SettingNumber is a number to dial, inside or outside; "" is off.
	SettingNumber SettingType = "phone_number"
)

// SettingOption is one value of a choice setting.
type SettingOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// SettingDef declares one setting.
type SettingDef struct {
	Module ModuleKey   `json:"module"`
	Key    string      `json:"key"`
	Label  string      `json:"label"`
	Help   string      `json:"help"`
	Group  string      `json:"group"`
	Type   SettingType `json:"type"`
	// Default is the value when no scope sets one.
	Default interface{} `json:"default"`
	Min     *int        `json:"min,omitempty"`
	Max     *int        `json:"max,omitempty"`
	Unit    string      `json:"unit,omitempty"`
	// Options are a choice setting's values.
	Options []SettingOption `json:"options,omitempty"`
	// Highest is the broadest scope the setting can be set at ("" = system).
	Highest SettingScope `json:"highest_scope,omitempty"`
	// Lowest is the most specific scope the setting can be set at.
	Lowest SettingScope `json:"lowest_scope"`
}

// ID is the setting's "module.key" name.
func (d SettingDef) ID() string { return string(d.Module) + "." + d.Key }

// AllowsScope reports whether the setting can be set at scope.
func (d SettingDef) AllowsScope(s SettingScope) bool {
	r := scopeRank(s)
	return r >= 0 && r >= scopeRank(d.Highest) && r <= scopeRank(d.Lowest)
}

func intp(v int) *int { return &v }

// Module for settings that aren't tied to a capability module.
const SettingsCallHandling ModuleKey = "call_handling"

// SettingsSignIn holds sign-in and session settings.
const SettingsSignIn ModuleKey = "sign_in"

// Sign-in setting keys.
const (
	SetSISessionIdleHours = "session_idle_hours"
	SetSISessionMaxDays   = "session_max_days"
	// SetSIRingClosed keeps extensions' sign-ins whose app rings while closed.
	SetSIRingClosed = "keep_for_closed_calls"
	// Requiring two-step sign-in (step S3): off, admins or everyone in a
	// tenant; and on or off for system admins.
	SetSIRequireTwoStep             = "require_two_step"
	SetSIRequireTwoStepSystemAdmins = "require_two_step_system_admins"
)

// Values of require_two_step.
const (
	TwoStepOff      = "off"
	TwoStepAdmins   = "admins"
	TwoStepEveryone = "everyone"
)

// SessionLifetimes are how long a sign-in lasts: unused, and at most.
func SessionLifetimes(db *gorm.DB) (idle, max time.Duration) {
	l := tenantLayers(db, 0)
	return time.Duration(settingInt(l, SettingsSignIn, SetSISessionIdleHours)) * time.Hour,
		time.Duration(settingInt(l, SettingsSignIn, SetSISessionMaxDays)) * 24 * time.Hour
}

// IdleLimit is when a sign-in used at now ends if it isn't used again.
func (s *AuthSession) IdleLimit(db *gorm.DB, now time.Time) time.Time {
	idle, _ := SessionLifetimes(db)
	until := now.Add(idle)
	if until.After(s.ExpiresAt) || s.RingsClosed && s.ExtensionID != nil &&
		settingBool(tenantLayers(db, 0), SettingsSignIn, SetSIRingClosed) {
		return s.ExpiresAt
	}
	return until
}

// Setting keys used in code.
const (
	SetVMMaxMessageSecs  = "max_message_secs"
	SetVMMaxMessages     = "max_messages"
	SetVMMinMessageSecs  = "min_message_secs"
	SetVMPinMinLength    = "pin_min_length"
	SetVMEmailNotify     = "email_notify"
	SetVMEmailAttach     = "email_attach_audio"
	SetVMDeleteAfterMail = "email_delete_after"
	SetVMSkipInstruction = "skip_instructions"
	SetVMPinFromOwn      = "pin_from_own_endpoint"
	SetCHRingTimeout     = "ring_timeout"
	SetCHHoldMusic       = "hold_music"
	SetCHLanguage        = "language"
	SetCHSpokenVoice     = "spoken_voice"
	SetCHSpokenPerMonth  = "spoken_chars_per_month"
	SetCHForwardBusy     = "forward_busy"
	SetCHForwardNoAnswer = "forward_no_answer"
	SetCHForwardOffline  = "forward_not_registered"
	SetCHParkReturn      = "park_return_secs"
	SetCHParkSlots       = "park_slots"
	SetRCAnnounce        = "announce_on_demand"
	SetRCAutomatic       = "automatic"
	SetRCRetention       = "retention_days"
	SetFXRetention       = "retention_days"
	SetSCSnooze          = "snooze_min"
	SetSCRetries         = "retries"
	SetSCRetryMin        = "retry_min"

	SetTRVoicemailMode   = "voicemail_mode"
	SetTREmailWaitSecs   = "email_wait_secs"
	SetTRMinutesPerMonth = "minutes_per_month"
	SetTRLiveMaxStreams  = "live_max_streams"
	SetTRLiveMode        = "live_mode"
	SetTRLiveAuto        = "live_auto"
	SetTRRecordingMode   = "recording_mode"
	SetTRRecordingAuto   = "recording_auto"
	SetSMVoicemailMode   = "summary_voicemail_mode"
	SetSMRecordingMode   = "summary_recording_mode"
	SetSMPerMonth        = "summaries_per_month"
	SetTRThirdParty      = "allow_third_party"
	SetTRBYOK            = "allow_byok"
)

// Transcription modes (SPEECH_PROVIDERS_DESIGN.md section 10.1).
// Values of voicemail.pin_from_own_endpoint.
const (
	PinFromOwnRequired = "required"
	PinFromOwnSkip     = "skip"
)

const (
	TranscribeOff       = "off"
	TranscribeOnDemand  = "on_demand"
	TranscribeAutomatic = "automatic"
)

// Values of recording.automatic: which of an extension's calls are recorded.
const (
	RecordOff      = "off"
	RecordInbound  = "inbound"
	RecordOutbound = "outbound"
	RecordAll      = "all"
)

var transcribeModes = []SettingOption{
	{TranscribeOff, "Off"},
	{TranscribeOnDemand, "When someone asks"},
	{TranscribeAutomatic, "Every message"},
}

var summaryModes = []SettingOption{
	{TranscribeOff, "Off"},
	{TranscribeOnDemand, "When someone asks"},
	{TranscribeAutomatic, "Every transcript"},
}

var transcribeRecordingModes = []SettingOption{
	{TranscribeOff, "Off"},
	{TranscribeOnDemand, "When someone asks"},
	{TranscribeAutomatic, "Every recording"},
}

var liveModes = []SettingOption{
	{TranscribeOff, "Off"},
	{TranscribeOnDemand, "When someone starts it"},
	{TranscribeAutomatic, "Every connected call"},
}

var settingRegistry = []SettingDef{
	{Module: ModuleVoicemail, Key: SetVMMaxMessageSecs, Group: "Messages", Label: "Longest message",
		Help: "Recording stops after this many seconds.", Type: SettingInt, Default: 300,
		Min: intp(10), Max: intp(3600), Unit: "seconds", Lowest: SettingScopeExtension},
	{Module: ModuleVoicemail, Key: SetVMMaxMessages, Group: "Messages", Label: "Messages per mailbox",
		Help: "A full mailbox tells callers it is full and takes no more messages.", Type: SettingInt, Default: 50,
		Min: intp(1), Max: intp(10000), Lowest: SettingScopeExtension},
	{Module: ModuleVoicemail, Key: SetVMMinMessageSecs, Group: "Messages", Label: "Shortest message kept",
		Help: "Shorter recordings are thrown away, so hang-ups don't leave empty messages.", Type: SettingInt, Default: 3,
		Min: intp(0), Max: intp(60), Unit: "seconds", Lowest: SettingScopeTenant},
	{Module: ModuleVoicemail, Key: SetVMSkipInstruction, Group: "Messages", Label: "Skip \"record your message\" prompt",
		Help: "Callers hear the greeting, then the beep.", Type: SettingBool, Default: false, Lowest: SettingScopeExtension},
	{Module: ModuleVoicemail, Key: SetVMPinMinLength, Group: "Security", Label: "Shortest PIN",
		Help: "Checked when a mailbox PIN is set or changed. 0 allows any length.", Type: SettingInt, Default: 4,
		Min: intp(0), Max: intp(12), Unit: "digits", Lowest: SettingScopeTenant},
	{Module: ModuleVoicemail, Key: SetVMPinFromOwn, Group: "Security", Label: "PIN from the mailbox's own phone",
		Help: "Skip lets the mailbox's own phone or app (signed in as its extension) open it without the PIN, where the voicemail feature code also allows that. Any other phone, an outside line or an IVR still needs the PIN.",
		Type: SettingChoice, Default: PinFromOwnRequired, Lowest: SettingScopeExtension,
		Options: []SettingOption{{PinFromOwnRequired, "Always ask"}, {PinFromOwnSkip, "Skip"}}},
	{Module: ModuleVoicemail, Key: SetVMEmailNotify, Group: "Email", Label: "Email new messages",
		Help: "Send an email for each new message to the mailbox's address, or its user's.", Type: SettingBool, Default: true, Lowest: SettingScopeExtension},
	{Module: ModuleVoicemail, Key: SetVMEmailAttach, Group: "Email", Label: "Attach the recording",
		Help: "Attach the audio file to the email.", Type: SettingBool, Default: true, Lowest: SettingScopeExtension},
	{Module: ModuleVoicemail, Key: SetVMDeleteAfterMail, Group: "Email", Label: "Delete after emailing",
		Help: "Remove the message from the mailbox once the email with the recording is sent.", Type: SettingBool, Default: false, Lowest: SettingScopeExtension},
	{Module: ModuleRecording, Key: SetRCAutomatic, Group: "Automatic recording", Label: "Record calls automatically",
		Help: "Whose calls: the ones an extension receives, the ones it makes, or both. Ring group and queue calls follow the tenant's value. An extension can set its own, and an extension profile that turns recording on or off decides for its extensions. Many places require telling callers they're recorded.",
		Type: SettingChoice, Default: RecordOff, Lowest: SettingScopeExtension,
		Options: []SettingOption{{RecordOff, "Off"}, {RecordInbound, "Calls received"}, {RecordOutbound, "Calls made"}, {RecordAll, "All calls"}}},
	{Module: ModuleRecording, Key: SetRCRetention, Group: "Storage", Label: "Keep call recordings for",
		Help: "Older recordings are deleted, with their transcripts and summaries. A change applies to calls recorded from then on; live transcripts follow it straight away.",
		Type: SettingInt, Default: DefaultRecordingRetentionDays, Min: intp(1), Max: intp(3650), Unit: "days", Lowest: SettingScopeTenant},
	{Module: ModuleRecording, Key: SetRCAnnounce, Group: "During a call", Label: "Tell the other person",
		Help: "When someone starts or stops recording during a call, the other person hears \"recording started\" or \"recording stopped\" too. With this off they still get a second of hold music when the code is pressed. Many places require everyone on a call to know it's recorded.",
		Type: SettingBool, Default: true, Lowest: SettingScopeTenant},
	{Module: ModuleFax, Key: SetFXRetention, Group: "Storage", Label: "Keep faxes for",
		Help: "Older faxes are deleted, with their documents; a lower number deletes the ones already past it. 0 keeps them for good. A fax box can set its own.",
		Type: SettingInt, Default: 90, Min: intp(0), Max: intp(3650), Unit: "days", Lowest: SettingScopeExtension},
	{Module: ModuleScheduledCalls, Key: SetSCSnooze, Group: "New calls", Label: "Snooze for",
		Help: "How long pressing 2 puts a wake-up or reminder call off. 0 turns snoozing off. Applies to calls scheduled from then on that don't say otherwise, like the two below.",
		Type: SettingInt, Default: 9, Min: intp(0), Max: intp(60), Unit: "minutes", Lowest: SettingScopeTenant},
	{Module: ModuleScheduledCalls, Key: SetSCRetries, Group: "New calls", Label: "Extra tries when nobody answers",
		Help: "How many more times a scheduled call rings.",
		Type: SettingInt, Default: 2, Min: intp(0), Max: intp(MaxWakeupRetries), Unit: "tries", Lowest: SettingScopeTenant},
	{Module: ModuleScheduledCalls, Key: SetSCRetryMin, Group: "New calls", Label: "Time between tries",
		Help: "How long after an unanswered call the next try is.",
		Type: SettingInt, Default: 5, Min: intp(1), Max: intp(60), Unit: "minutes", Lowest: SettingScopeTenant},
	{Module: ModuleTranscription, Key: SetTRVoicemailMode, Group: "Voicemail", Label: "Transcribe voicemail",
		Help: "Every message as it arrives, only when someone presses Transcribe (or asks through the API), or never.",
		Type: SettingChoice, Default: TranscribeAutomatic, Options: transcribeModes, Lowest: SettingScopeExtension},
	{Module: ModuleTranscription, Key: SetTREmailWaitSecs, Group: "Voicemail", Label: "Hold the email for the transcript",
		Help: "How long a new-voicemail email waits for its transcript. After that it goes without one. 0 sends it straight away.",
		Type: SettingInt, Default: 30, Min: intp(0), Max: intp(120), Unit: "seconds", Lowest: SettingScopeTenant},
	{Module: ModuleTranscription, Key: SetTRRecordingMode, Group: "Call recordings", Label: "Transcribe call recordings",
		Help: "Every recording once the call ends, only when someone presses Transcribe (or asks through the API), or never. Confidential recordings are only transcribed when a tenant admin asks.",
		Type: SettingChoice, Default: TranscribeOnDemand, Options: transcribeRecordingModes, Lowest: SettingScopeTenant},
	{Module: ModuleTranscription, Key: SetTRRecordingAuto, Group: "Call recordings", Label: "Include in automatic transcription",
		Help: "With \"Every recording\", whose calls are transcribed. Turn it off here and on for chosen extensions to transcribe only theirs.",
		Type: SettingBool, Default: true, Lowest: SettingScopeExtension},
	{Module: ModuleTranscription, Key: SetTRMinutesPerMonth, Group: "Limits", Label: "Transcription minutes a month",
		Help: "Audio the system's speech provider transcribes for a tenant each calendar month (UTC). 0 means no limit.",
		Type: SettingInt, Default: 0, Min: intp(0), Max: intp(1000000), Unit: "minutes", Lowest: SettingScopeProfile},
	{Module: ModuleTranscription, Key: SetTRLiveMaxStreams, Group: "Limits", Label: "Live transcription: calls at once",
		Help: "How many of a tenant's calls can stream to live transcription at the same time. 0 turns live transcription off.",
		Type: SettingInt, Default: 0, Min: intp(0), Max: intp(1000), Unit: "calls", Lowest: SettingScopeProfile},
	{Module: ModuleTranscription, Key: SetTRLiveMode, Group: "Live calls", Label: "Transcribe calls as they happen",
		Help: "Captions in the operator panel, and on the softphone of whoever is on the call: off, only when someone starts them on a call, or on every call once it connects. The speech provider hears the call as it's spoken. Needs live transcription in the plan.",
		Type: SettingChoice, Default: TranscribeOff, Options: liveModes, Lowest: SettingScopeTenant},
	{Module: ModuleTranscription, Key: SetTRLiveAuto, Group: "Live calls", Label: "Include in live transcription",
		Help: "With \"Every connected call\", whose calls are transcribed. Turn it off here and on for chosen extensions to transcribe only theirs.",
		Type: SettingBool, Default: true, Lowest: SettingScopeExtension},
	{Module: ModuleTranscription, Key: SetSMVoicemailMode, Group: "AI summaries", Label: "Summarize voicemail",
		Help: "An AI summary of each message once it's transcribed (who called, why, how urgent), only when someone presses Summarize, or never. Needs a language model under AI Providers.",
		Type: SettingChoice, Default: TranscribeOnDemand, Options: summaryModes, Lowest: SettingScopeTenant},
	{Module: ModuleTranscription, Key: SetSMRecordingMode, Group: "AI summaries", Label: "Summarize call recordings",
		Help: "An AI summary of each recording once it's transcribed (what was said and agreed, action items), only when someone presses Summarize, or never. Automatic summaries follow the recordings that are transcribed automatically.",
		Type: SettingChoice, Default: TranscribeOnDemand, Options: summaryModes, Lowest: SettingScopeTenant},
	{Module: ModuleTranscription, Key: SetTRThirdParty, Group: "Privacy", Label: "Send calls to outside AI providers",
		Help: "Off keeps voicemail audio, call audio and transcripts on providers marked as running on our own servers. A plan or the system can lock it off for data-residency customers.",
		Type: SettingBool, Default: true, Lowest: SettingScopeTenant},
	{Module: ModuleTranscription, Key: SetTRBYOK, Group: "Limits", Label: "Tenants can use their own AI providers",
		Help: "Lets a tenant add its own speech and language model accounts under Tenant Settings → AI providers. Their use doesn't count against the plan's minutes or summaries.",
		Type: SettingBool, Default: true, Lowest: SettingScopeProfile},
	{Module: ModuleTranscription, Key: SetSMPerMonth, Group: "Limits", Label: "AI summaries a month",
		Help: "Summaries the system's language model writes for a tenant each calendar month (UTC). 0 means no limit.",
		Type: SettingInt, Default: 0, Min: intp(0), Max: intp(1000000), Lowest: SettingScopeProfile},
	{Module: SettingsCallHandling, Key: SetCHRingTimeout, Group: "Ringing", Label: "Ring time",
		Help: "How long an extension rings before no-answer handling (forward or voicemail).", Type: SettingInt, Default: 30,
		Min: intp(5), Max: intp(300), Unit: "seconds", Lowest: SettingScopeExtension},
	{Module: SettingsCallHandling, Key: SetCHForwardBusy, Group: "Forwarding", Label: "Forward when busy",
		Help: "Where calls go when an extension is on another call. If nobody answers there, the call goes to the extension's voicemail.",
		Type: SettingNumber, Default: "", Highest: SettingScopeTenant, Lowest: SettingScopeExtension},
	{Module: SettingsCallHandling, Key: SetCHForwardNoAnswer, Group: "Forwarding", Label: "Forward when nobody answers",
		Help: "Where calls go when an extension rings out. If nobody answers there, the call goes to the extension's voicemail.",
		Type: SettingNumber, Default: "", Highest: SettingScopeTenant, Lowest: SettingScopeExtension},
	{Module: SettingsCallHandling, Key: SetCHForwardOffline, Group: "Forwarding", Label: "Forward when no phone is signed in",
		Help: "Where calls go when none of an extension's phones or apps is online. If nobody answers there, the call goes to the extension's voicemail.",
		Type: SettingNumber, Default: "", Highest: SettingScopeTenant, Lowest: SettingScopeExtension},
	{Module: SettingsCallHandling, Key: SetCHHoldMusic, Group: "Hold music", Label: "Hold music",
		Help: "What callers hear on hold, while parked, and in queues and conferences that don't have music of their own. If the chosen music is deleted, calls go back to automatic.",
		Type: SettingMusic, Default: HoldMusicAuto, Lowest: SettingScopeExtension},
	{Module: SettingsCallHandling, Key: SetCHLanguage, Group: "Language", Label: "Language of prompts",
		Help: "The voice for built-in prompts: voicemail, menus' built-in messages, phone codes, queue positions and numbers read aloud. An extension hears its own; callers from outside hear the tenant's. Your own greetings and recordings aren't changed. Prompts a voice doesn't have play in English.",
		Type: SettingLanguage, Default: LanguageAuto, Lowest: SettingScopeExtension},
	{Module: SettingsCallHandling, Key: SetCHSpokenVoice, Group: "Language", Label: "Voice for spoken text",
		Help: "Reads the text in menus, broadcasts, reminder calls and phone codes. A menu step can use another voice. With a speech provider's voice, the text goes to that provider, including names or details it's filled in with. If the provider doesn't answer, the built-in voice speaks.",
		Type: SettingVoice, Default: BuiltinVoice, Lowest: SettingScopeTenant},
	{Module: SettingsCallHandling, Key: SetCHSpokenPerMonth, Group: "Language", Label: "Spoken characters a month",
		Help: "How much new text the system's speech providers speak for a tenant each calendar month (UTC), in calls and recordings. Past it the built-in voice speaks; audio already made still plays. A tenant can have its own number under its limits. 0 means no limit.",
		Type: SettingInt, Default: 0, Min: intp(0), Max: intp(1000000000), Unit: "characters", Lowest: SettingScopeProfile},
	{Module: SettingsCallHandling, Key: SetCHParkReturn, Group: "Parking", Label: "Send a parked call back after",
		Help: "A call nobody has picked up by then rings the extension that parked it, then goes to that extension's voicemail or other no-answer handling. 0 leaves it parked until someone picks it up or the caller hangs up. A park code can have its own time.",
		Type: SettingInt, Default: 0, Min: intp(0), Max: intp(3600), Unit: "seconds", Lowest: SettingScopeTenant},
	{Module: SettingsCallHandling, Key: SetCHParkSlots, Group: "Parking", Label: "Parking slots",
		Help: "How many slots the \"next free slot\" code uses, from 1. Parking in a slot by its number isn't limited.",
		Type: SettingInt, Default: 10, Min: intp(1), Max: intp(99), Unit: "slots", Lowest: SettingScopeTenant},
	{Module: SettingsSignIn, Key: SetSISessionIdleHours, Group: "Sessions", Label: "Sign out after not being used for",
		Help: "A signed-in browser that makes no request for this long has to sign in again. An open page keeps its sign-in alive.",
		Type: SettingInt, Default: 12, Min: intp(1), Max: intp(168), Unit: "hours", Lowest: SettingScopeSystem},
	{Module: SettingsSignIn, Key: SetSISessionMaxDays, Group: "Sessions", Label: "Sign out after at most",
		Help: "However much it's used, a sign-in ends this long after it started.",
		Type: SettingInt, Default: 7, Min: intp(1), Max: intp(90), Unit: "days", Lowest: SettingScopeSystem},
	{Module: SettingsSignIn, Key: SetSIRingClosed, Group: "Sessions", Label: "Keep people signed in on devices that ring while the app is closed",
		Help: "A closed app makes no requests, so the unused limit would sign it out and calls would stop showing there. With this on, only the limit in days applies to those devices. It covers extensions' own sign-ins, not administrators'.",
		Type: SettingBool, Default: true, Lowest: SettingScopeSystem},
	{Module: SettingsSignIn, Key: SetSIRequireTwoStep, Group: "Two-step sign-in", Label: "Require two-step sign-in for",
		Help: "Who must sign in with a code from an authenticator app as well as their password. Anyone who hasn't set one up can only set it up after signing in.",
		Type: SettingChoice, Default: TwoStepOff, Options: []SettingOption{
			{Value: TwoStepOff, Label: "No one"},
			{Value: TwoStepAdmins, Label: "Tenant admins"},
			{Value: TwoStepEveryone, Label: "Everyone, including the phone portal"},
		}, Lowest: SettingScopeTenant},
	{Module: SettingsSignIn, Key: SetSIRequireTwoStepSystemAdmins, Group: "Two-step sign-in", Label: "Require two-step sign-in for system admins",
		Help: "System admins can change every tenant, so a stolen password is worth the most here.",
		Type: SettingBool, Default: false, Lowest: SettingScopeSystem},
}

// Settings returns the registry.
func Settings() []SettingDef { return settingRegistry }

// LookupSetting returns a setting definition.
func LookupSetting(module ModuleKey, key string) (SettingDef, bool) {
	for _, d := range settingRegistry {
		if d.Module == module && d.Key == key {
			return d, true
		}
	}
	return SettingDef{}, false
}

// SettingValue is one explicit value at one scope. ScopeID is 0 for system.
type SettingValue struct {
	ID        uint         `json:"id" gorm:"primaryKey"`
	UpdatedAt time.Time    `json:"updated_at"`
	Scope     SettingScope `json:"scope" gorm:"size:16;not null;uniqueIndex:idx_setting_value"`
	ScopeID   uint         `json:"scope_id" gorm:"not null;uniqueIndex:idx_setting_value"`
	Module    ModuleKey    `json:"module" gorm:"size:64;not null;uniqueIndex:idx_setting_value"`
	Key       string       `json:"key" gorm:"size:64;not null;uniqueIndex:idx_setting_value"`
	// Value is the JSON encoding of the value.
	Value  string `json:"value" gorm:"type:text;not null"`
	Locked bool   `json:"locked" gorm:"not null"`
}

// TableName for SettingValue.
func (SettingValue) TableName() string { return "setting_values" }

// Errors from setting a value.
var (
	ErrUnknownSetting   = errors.New("unknown setting")
	ErrSettingScope     = errors.New("this setting can't be set here")
	ErrSettingLocked    = errors.New("this setting is locked")
	ErrSettingLockScope = errors.New("only system and plan values can be locked")
)

// SettingInvalidError explains why a value was refused.
type SettingInvalidError struct{ Msg string }

func (e *SettingInvalidError) Error() string { return e.Msg }

// Normalize checks raw (JSON) against the definition and returns the value
// as its Go type (int or bool).
func (d SettingDef) Normalize(raw json.RawMessage) (interface{}, error) {
	switch d.Type {
	case SettingInt:
		var f float64
		if err := json.Unmarshal(raw, &f); err != nil || f != float64(int(f)) {
			return nil, &SettingInvalidError{d.Label + " must be a whole number"}
		}
		v := int(f)
		if d.Min != nil && v < *d.Min {
			return nil, &SettingInvalidError{fmt.Sprintf("%s must be at least %d", d.Label, *d.Min)}
		}
		if d.Max != nil && v > *d.Max {
			return nil, &SettingInvalidError{fmt.Sprintf("%s must be at most %d", d.Label, *d.Max)}
		}
		return v, nil
	case SettingNumber:
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, &SettingInvalidError{d.Label + " must be a phone number"}
		}
		if s = numberPunctuation.ReplaceAllString(strings.TrimSpace(s), ""); s != "" && !diallable.MatchString(s) {
			return nil, &SettingInvalidError{d.Label + " must be an extension or a phone number"}
		}
		return s, nil
	case SettingBool:
		var b bool
		if err := json.Unmarshal(raw, &b); err != nil {
			return nil, &SettingInvalidError{d.Label + " must be true or false"}
		}
		return b, nil
	case SettingMusic:
		var v string
		if err := json.Unmarshal(raw, &v); err == nil && holdMusicValue.MatchString(v) {
			return v, nil
		}
		return nil, &SettingInvalidError{d.Label + " must be automatic, silence or one of the listed music folders"}
	case SettingLanguage:
		var v string
		if err := json.Unmarshal(raw, &v); err == nil && languageValue.MatchString(v) {
			return v, nil
		}
		return nil, &SettingInvalidError{d.Label + " must be one of the listed languages"}
	case SettingVoice:
		var v string
		if err := json.Unmarshal(raw, &v); err == nil && spokenVoiceValue.MatchString(v) {
			return v, nil
		}
		return nil, &SettingInvalidError{d.Label + " must be one of the listed voices"}
	case SettingChoice:
		var v string
		if err := json.Unmarshal(raw, &v); err == nil {
			for _, o := range d.Options {
				if o.Value == v {
					return v, nil
				}
			}
		}
		labels := make([]string, len(d.Options))
		for i, o := range d.Options {
			labels[i] = o.Label
		}
		return nil, &SettingInvalidError{d.Label + " must be one of: " + strings.Join(labels, ", ")}
	}
	return nil, &SettingInvalidError{"unsupported setting type"}
}

// decode reads a stored value, falling back to the default if it no longer
// fits the definition (a limit tightened after it was saved).
func (d SettingDef) decode(stored string) (interface{}, bool) {
	v, err := d.Normalize(json.RawMessage(stored))
	if err != nil {
		return d.Default, false
	}
	return v, true
}

// EffectiveSetting is a setting's resolved value at one scope.
type EffectiveSetting struct {
	SettingDef
	Value interface{} `json:"value"`
	// Source is the scope the value came from, or "default".
	Source string `json:"source"`
	// SourceName names the plan when Source is "profile".
	SourceName string `json:"source_name,omitempty"`
	// LockedBy is the scope whose locked value applies here ("" = not
	// locked); this scope can't change the setting.
	LockedBy string `json:"locked_by,omitempty"`
	// Own is the value set at the scope being viewed, nil when it inherits.
	Own interface{} `json:"own"`
	// OwnLocked is whether the viewed scope locked its own value.
	OwnLocked bool `json:"own_locked"`
	// Inherited is what the scope gets if it clears its own value.
	Inherited       interface{} `json:"inherited"`
	InheritedSource string      `json:"inherited_source"`
}

// SettingLayers holds the explicit values that apply to one viewpoint.
type SettingLayers struct {
	system, profile, tenant map[string]SettingValue
	profileName             string
	// extension values come from columns.
	extension map[string]interface{}
	// extProfile are the values of the extension's profile, under its own.
	extProfile     map[string]interface{}
	extProfileName string
	// site are the values of the extension's site, under its profile's.
	site     map[string]interface{}
	siteName string
}

func loadScopeValues(db *gorm.DB, scope SettingScope, id uint) (map[string]SettingValue, error) {
	out := map[string]SettingValue{}
	var rows []SettingValue
	if err := db.Where("scope = ? AND scope_id = ?", scope, id).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[string(r.Module)+"."+r.Key] = r
	}
	return out, nil
}

// LoadSettingLayers loads the values that apply to a tenant (tenantID 0) or
// a plan (profileID set, tenantID 0) or the system (both 0).
func LoadSettingLayers(db *gorm.DB, tenantID uint, profileID *uint) (*SettingLayers, error) {
	l := &SettingLayers{tenant: map[string]SettingValue{}, profile: map[string]SettingValue{}}
	var err error
	if l.system, err = loadScopeValues(db, SettingScopeSystem, 0); err != nil {
		return nil, err
	}
	if tenantID != 0 {
		var t Tenant
		if err := db.Select("id", "profile_id").First(&t, tenantID).Error; err != nil {
			return nil, err
		}
		profileID = t.ProfileID
		if l.tenant, err = loadScopeValues(db, SettingScopeTenant, tenantID); err != nil {
			return nil, err
		}
	}
	if profileID != nil {
		if l.profile, err = loadScopeValues(db, SettingScopeProfile, *profileID); err != nil {
			return nil, err
		}
		var p TenantProfile
		if db.Select("id", "name").First(&p, *profileID).Error == nil {
			l.profileName = p.Name
		}
	}
	return l, nil
}

// WithExtension returns a copy of the layers with extension values (from
// the extension's and mailbox's columns, keyed "module.key"; nil = inherit).
func (l *SettingLayers) WithExtension(vals map[string]interface{}) *SettingLayers {
	c := *l
	c.extension = map[string]interface{}{}
	for k, v := range vals {
		if v != nil {
			c.extension[k] = v
		}
	}
	return &c
}

// Resolve returns one setting as seen from scope view.
func (l *SettingLayers) Resolve(d SettingDef, view SettingScope) EffectiveSetting {
	e := EffectiveSetting{SettingDef: d, Value: d.Default, Source: "default", Inherited: d.Default, InheritedSource: "default"}
	viewRank := scopeRank(view)
	id := d.ID()
	for _, s := range scopeOrder {
		if scopeRank(s) > viewRank {
			break
		}
		if !d.AllowsScope(s) {
			continue
		}
		var (
			val    interface{}
			ok     bool
			locked bool
		)
		switch s {
		case SettingScopeSystem, SettingScopeProfile, SettingScopeTenant:
			m := map[SettingScope]map[string]SettingValue{
				SettingScopeSystem: l.system, SettingScopeProfile: l.profile, SettingScopeTenant: l.tenant,
			}[s]
			if row, has := m[id]; has {
				val, ok = d.decode(row.Value)
				locked = row.Locked && s != SettingScopeTenant
			}
		case SettingScopeExtension:
			for _, under := range []struct {
				vals   map[string]interface{}
				source string
			}{{l.site, SourceSite}, {l.extProfile, SourceExtensionProfile}} {
				if raw, has := under.vals[id]; has {
					b, _ := json.Marshal(raw)
					if v, fits := d.decode(string(b)); fits {
						e.Value, e.Source = v, under.source
						e.Inherited, e.InheritedSource = v, under.source
					}
				}
			}
			if raw, has := l.extension[id]; has {
				b, _ := json.Marshal(raw)
				val, ok = d.decode(string(b))
			}
		}
		if !ok {
			continue
		}
		if s == view {
			e.Own, e.OwnLocked = val, locked
		} else {
			e.Inherited, e.InheritedSource = val, string(s)
		}
		e.Value, e.Source = val, string(s)
		if s == SettingScopeProfile {
			e.SourceName = l.profileName
		}
		if locked {
			if s != view {
				e.LockedBy = string(s)
				// What this scope set (if anything) no longer applies.
				e.Own = nil
			}
			break
		}
	}
	switch e.Source {
	case string(SettingScopeProfile):
	case SourceExtensionProfile:
		e.SourceName = l.extProfileName
	case SourceSite:
		e.SourceName = l.siteName
	default:
		e.SourceName = ""
	}
	return e
}

// All resolves every setting from scope view.
func (l *SettingLayers) All(view SettingScope) []EffectiveSetting {
	out := make([]EffectiveSetting, 0, len(settingRegistry))
	for _, d := range settingRegistry {
		if d.AllowsScope(view) {
			out = append(out, l.Resolve(d, view))
		}
	}
	return out
}

// lockedAbove reports the scope above s whose locked value applies.
func (l *SettingLayers) lockedAbove(d SettingDef, s SettingScope) string {
	for _, sc := range []SettingScope{SettingScopeSystem, SettingScopeProfile} {
		if scopeRank(sc) >= scopeRank(s) {
			break
		}
		m := l.system
		if sc == SettingScopeProfile {
			m = l.profile
		}
		if row, ok := m[d.ID()]; ok && row.Locked {
			return string(sc)
		}
	}
	return ""
}

// SettingSet is a request to set (Value non-nil) or clear one value.
type SettingSet struct {
	Value  json.RawMessage `json:"value"`
	Locked bool            `json:"locked"`
}

// CheckSettingWrite validates a write at scope against the definition and
// any lock above it. It returns the normalized value (nil for a clear).
func CheckSettingWrite(db *gorm.DB, module ModuleKey, key string, scope SettingScope, tenantID uint, profileID *uint, req SettingSet) (SettingDef, interface{}, error) {
	d, ok := LookupSetting(module, key)
	if !ok {
		return d, nil, ErrUnknownSetting
	}
	if !d.AllowsScope(scope) {
		return d, nil, ErrSettingScope
	}
	if req.Locked && scope != SettingScopeSystem && scope != SettingScopeProfile {
		return d, nil, ErrSettingLockScope
	}
	clearing := len(req.Value) == 0 || string(req.Value) == "null"
	if scope != SettingScopeSystem && !clearing {
		layers, err := LoadSettingLayers(db, tenantID, profileID)
		if err != nil {
			return d, nil, err
		}
		if layers.lockedAbove(d, scope) != "" {
			return d, nil, ErrSettingLocked
		}
	}
	if clearing {
		return d, nil, nil
	}
	v, err := d.Normalize(req.Value)
	if err == nil && d.Type == SettingMusic && !holdMusicAvailable(v.(string), tenantID) {
		return d, nil, &SettingInvalidError{"That music isn't available here"}
	}
	if err == nil && d.Type == SettingLanguage && !languageAvailable(v.(string), tenantID) {
		return d, nil, &SettingInvalidError{"That language isn't installed here"}
	}
	if err == nil && d.Type == SettingNumber && ReachesEmergency(db, tenantID, v.(string)) {
		return d, nil, &SettingInvalidError{d.Label + " can't be an emergency number"}
	}
	return d, v, err
}

// SetSettingValue writes or clears (req.Value null) a value at the system
// (id 0), plan or tenant scope.
func SetSettingValue(db *gorm.DB, scope SettingScope, id uint, module ModuleKey, key string, req SettingSet) error {
	if scope == SettingScopeExtension {
		return ErrSettingScope
	}
	var tenantID uint
	var profileID *uint
	switch scope {
	case SettingScopeTenant:
		tenantID = id
	case SettingScopeProfile:
		profileID = &id
	}
	_, v, err := CheckSettingWrite(db, module, key, scope, tenantID, profileID, req)
	if err != nil {
		return err
	}
	if v == nil {
		return db.Where("scope = ? AND scope_id = ? AND module = ? AND key = ?", scope, id, module, key).
			Delete(&SettingValue{}).Error
	}
	b, _ := json.Marshal(v)
	row := SettingValue{Scope: scope, ScopeID: id, Module: module, Key: key, Value: string(b), Locked: req.Locked}
	return db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "scope"}, {Name: "scope_id"}, {Name: "module"}, {Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value", "locked", "updated_at"}),
	}).Create(&row).Error
}

// ---- Typed access for the code that uses the settings ----

func settingInt(l *SettingLayers, m ModuleKey, key string) int {
	d, _ := LookupSetting(m, key)
	v, _ := l.Resolve(d, d.Lowest).Value.(int)
	return v
}

func settingString(l *SettingLayers, m ModuleKey, key string) string {
	d, _ := LookupSetting(m, key)
	v, _ := l.Resolve(d, d.Lowest).Value.(string)
	return v
}

// TranscriptionSettings are a tenant's effective transcription settings.
type TranscriptionSettings struct {
	VoicemailMode   string
	EmailWaitSecs   int
	MinutesPerMonth int // 0 = no limit
	RecordingMode   string
	LiveMaxStreams  int // calls streaming at once; 0 = live transcription off
	LiveMode        string
	// Summary modes, and the plan's monthly summaries (0 = no limit).
	SummaryVoicemailMode string
	SummaryRecordingMode string
	SummariesPerMonth    int
	AllowThirdParty      bool
	AllowBYOK            bool
}

// TranscriptionSettingsFor resolves a tenant's transcription settings.
func TranscriptionSettingsFor(db *gorm.DB, tenantID uint) TranscriptionSettings {
	l := tenantLayers(db, tenantID)
	tr := ModuleTranscription
	return TranscriptionSettings{
		VoicemailMode:   settingString(l, tr, SetTRVoicemailMode),
		EmailWaitSecs:   settingInt(l, tr, SetTREmailWaitSecs),
		MinutesPerMonth: settingInt(l, tr, SetTRMinutesPerMonth),
		RecordingMode:   settingString(l, tr, SetTRRecordingMode),
		LiveMaxStreams:  settingInt(l, tr, SetTRLiveMaxStreams),
		LiveMode:        settingString(l, tr, SetTRLiveMode),

		SummaryVoicemailMode: settingString(l, tr, SetSMVoicemailMode),
		SummaryRecordingMode: settingString(l, tr, SetSMRecordingMode),
		SummariesPerMonth:    settingInt(l, tr, SetSMPerMonth),
		AllowThirdParty:      settingBool(l, tr, SetTRThirdParty),
		AllowBYOK:            settingBool(l, tr, SetTRBYOK),
	}
}

// RecordingAutoTranscribe reports whether a recording of the extension's
// calls is part of automatic transcription: the extension's own switch,
// else the tenant's. ext may be nil (a call with no extension of ours).
func RecordingAutoTranscribe(db *gorm.DB, tenantID uint, ext *Extension) bool {
	l := extensionLayers(db, tenantID, ext)
	d, _ := LookupSetting(ModuleTranscription, SetTRRecordingAuto)
	v, _ := l.Resolve(d, SettingScopeExtension).Value.(bool)
	return v
}

// LiveAutoTranscribe reports whether automatic live transcription takes
// the extension's calls: the extension's own switch, else the tenant's.
// ext may be nil (a party with no extension of ours).
func LiveAutoTranscribe(db *gorm.DB, tenantID uint, ext *Extension) bool {
	l := extensionLayers(db, tenantID, ext)
	d, _ := LookupSetting(ModuleTranscription, SetTRLiveAuto)
	v, _ := l.Resolve(d, SettingScopeExtension).Value.(bool)
	return v
}

func settingBool(l *SettingLayers, m ModuleKey, key string) bool {
	d, _ := LookupSetting(m, key)
	v, _ := l.Resolve(d, d.Lowest).Value.(bool)
	return v
}

// AnnounceRecordings reports whether the other side of a call is told when
// someone starts or stops recording it.
func AnnounceRecordings(db *gorm.DB, tenantID uint) bool {
	return settingBool(tenantLayers(db, tenantID), ModuleRecording, SetRCAnnounce)
}

// TenantRecordsReceived reports whether the tenant records the calls it
// receives. It decides for calls that ring no one extension (ring groups and
// queues).
func TenantRecordsReceived(db *gorm.DB, tenantID uint) bool {
	in, _ := recordFlags(settingString(tenantLayers(db, tenantID), ModuleRecording, SetRCAutomatic))
	return in
}

func recordFlags(v string) (received, made bool) {
	return v == RecordInbound || v == RecordAll, v == RecordOutbound || v == RecordAll
}

// RecordingChoice is the recording.automatic value for a pair of flags.
func RecordingChoice(received, made bool) string {
	switch {
	case received && made:
		return RecordAll
	case received:
		return RecordInbound
	case made:
		return RecordOutbound
	}
	return RecordOff
}

// RecordingRetentionDays returns how long a tenant keeps recordings.
func RecordingRetentionDays(db *gorm.DB, tenantID uint) int {
	return settingInt(tenantLayers(db, tenantID), ModuleRecording, SetRCRetention)
}

// FaxRetentionDays returns how long a tenant's faxes are kept (0 = for
// good) in a box with its own value, or without one (nil).
func (l *SettingLayers) FaxRetentionDays(box *int) int {
	vals := map[string]interface{}{}
	if box != nil {
		vals[string(ModuleFax)+"."+SetFXRetention] = *box
	}
	return settingInt(l.WithExtension(vals), ModuleFax, SetFXRetention)
}

// ScheduledCallDefaults are what a new wake-up or reminder call gets when
// it doesn't say.
func ScheduledCallDefaults(db *gorm.DB, tenantID uint) (snoozeMin, retries, retryMin int) {
	l := tenantLayers(db, tenantID)
	return settingInt(l, ModuleScheduledCalls, SetSCSnooze), settingInt(l, ModuleScheduledCalls, SetSCRetries),
		settingInt(l, ModuleScheduledCalls, SetSCRetryMin)
}

func tenantLayers(db *gorm.DB, tenantID uint) *SettingLayers {
	l, err := LoadSettingLayers(db, tenantID, nil)
	if err != nil {
		// Unreadable settings fall back to the registry defaults.
		return &SettingLayers{system: map[string]SettingValue{}, profile: map[string]SettingValue{}, tenant: map[string]SettingValue{}}
	}
	return l
}

// VoicemailSettings are a mailbox's effective voicemail settings.
type VoicemailSettings struct {
	MaxMessageSecs   int
	MaxMessages      int
	MinMessageSecs   int
	SkipInstructions bool
	PinMinLength     int
	EmailNotify      bool
	EmailAttach      bool
	DeleteAfterEmail bool
	// SkipPINFromOwn: the mailbox's own phone may open it without the PIN
	// (if the feature code allows it too).
	SkipPINFromOwn bool
}

// BoxOverrides returns a mailbox's own (extension-scope) values.
func BoxOverrides(b *VoicemailBox) map[string]interface{} {
	m := map[string]interface{}{}
	v := string(ModuleVoicemail) + "."
	if b.MaxMessageSecs != nil {
		m[v+SetVMMaxMessageSecs] = *b.MaxMessageSecs
	}
	if b.MaxMessages != nil {
		m[v+SetVMMaxMessages] = *b.MaxMessages
	}
	if b.SkipInstructions != nil {
		m[v+SetVMSkipInstruction] = *b.SkipInstructions
	}
	if b.AttachFile != nil {
		m[v+SetVMEmailAttach] = *b.AttachFile
	}
	if b.EmailNotify != nil {
		m[v+SetVMEmailNotify] = *b.EmailNotify
	}
	if b.DeleteAfterEmail != nil {
		m[v+SetVMDeleteAfterMail] = *b.DeleteAfterEmail
	}
	if b.TranscribeMode != nil {
		m[string(ModuleTranscription)+"."+SetTRVoicemailMode] = *b.TranscribeMode
	}
	if b.PinFromOwnEndpoint != nil {
		m[v+SetVMPinFromOwn] = *b.PinFromOwnEndpoint
	}
	return m
}

// VoicemailSettingsFor resolves a mailbox's settings.
func VoicemailSettingsFor(db *gorm.DB, b *VoicemailBox) VoicemailSettings {
	p := MailboxProfiles(db, b.TenantID, b.Extension)[b.Extension]
	return TenantSettingLayers(db, b.TenantID).WithExtensionProfile(p).Voicemail(b)
}

// TenantSettingLayers loads a tenant's settings for resolving many
// extensions or mailboxes; unreadable settings give the defaults.
func TenantSettingLayers(db *gorm.DB, tenantID uint) *SettingLayers {
	return tenantLayers(db, tenantID)
}

// Voicemail resolves a mailbox's settings over these layers; a nil box gives
// the tenant-wide values a mailbox inherits.
func (tl *SettingLayers) Voicemail(b *VoicemailBox) VoicemailSettings {
	l := tl
	if b != nil {
		l = tl.WithExtension(BoxOverrides(b))
	}
	vm := ModuleVoicemail
	return VoicemailSettings{
		MaxMessageSecs:   settingInt(l, vm, SetVMMaxMessageSecs),
		MaxMessages:      settingInt(l, vm, SetVMMaxMessages),
		MinMessageSecs:   settingInt(l, vm, SetVMMinMessageSecs),
		SkipInstructions: settingBool(l, vm, SetVMSkipInstruction),
		PinMinLength:     settingInt(l, vm, SetVMPinMinLength),
		EmailNotify:      settingBool(l, vm, SetVMEmailNotify),
		EmailAttach:      settingBool(l, vm, SetVMEmailAttach),
		DeleteAfterEmail: settingBool(l, vm, SetVMDeleteAfterMail),
		SkipPINFromOwn:   settingString(l, vm, SetVMPinFromOwn) == PinFromOwnSkip,
	}
}

// CheckVoicemailPIN refuses a non-empty PIN shorter than the tenant's
// minimum. An empty PIN is allowed: such a mailbox opens only from its own
// extension.
func CheckVoicemailPIN(db *gorm.DB, tenantID uint, pin string) error {
	if pin == "" {
		return nil
	}
	min := settingInt(tenantLayers(db, tenantID), ModuleVoicemail, SetVMPinMinLength)
	if len(pin) < min {
		return &SettingInvalidError{fmt.Sprintf("PIN must be at least %d digits", min)}
	}
	return nil
}

// ExtensionOverrides returns an extension's own call-handling values.
func ExtensionOverrides(e *Extension) map[string]interface{} {
	m := map[string]interface{}{}
	if e.CallTimeout != nil {
		m[string(SettingsCallHandling)+"."+SetCHRingTimeout] = *e.CallTimeout
	}
	if e.HoldMusic != "" {
		m[string(SettingsCallHandling)+"."+SetCHHoldMusic] = e.HoldMusic
	}
	if e.Language != "" {
		m[string(SettingsCallHandling)+"."+SetCHLanguage] = e.Language
	}
	for ev, key := range forwardSettings {
		if to, set := e.OwnForward(ev); set {
			m[string(SettingsCallHandling)+"."+key] = to
		}
	}
	if e.TranscribeRecordings != nil {
		m[string(ModuleTranscription)+"."+SetTRRecordingAuto] = *e.TranscribeRecordings
	}
	if e.TranscribeLive != nil {
		m[string(ModuleTranscription)+"."+SetTRLiveAuto] = *e.TranscribeLive
	}
	if e.RecordInbound != nil || e.RecordOutbound != nil {
		m[string(ModuleRecording)+"."+SetRCAutomatic] = RecordingChoice(e.RecordsReceived(), e.RecordsMade())
	}
	return m
}

// RingTimeoutResolver returns the ring time for extensions of one tenant,
// loading the tenant's settings once.
func RingTimeoutResolver(db *gorm.DB, tenantID uint) func(*Extension) int {
	l := tenantLayers(db, tenantID)
	profiles := map[uint]CallHandlingOverride{}
	return func(e *Extension) int {
		if e.ProfileID != nil {
			// The extension's profile, before the tenant's setting.
			ch, ok := profiles[*e.ProfileID]
			if !ok {
				var p ExtensionProfile
				if db.Select("id", "call_handling").First(&p, *e.ProfileID).Error == nil {
					ch = p.CallHandling
				}
				profiles[*e.ProfileID] = ch
			}
			if ch.LockRingTime {
				bare := *e
				bare.CallTimeout = nil
				e = &bare
			}
			if rt := ch.RingTimeout; e.CallTimeout == nil && rt != nil && *rt >= 5 && *rt <= 300 {
				return *rt
			}
		}
		return settingInt(l.WithExtension(ExtensionOverrides(e)), SettingsCallHandling, SetCHRingTimeout)
	}
}

// RingTimeout is an extension's effective ring time in seconds.
func RingTimeout(db *gorm.DB, e *Extension) int {
	return RingTimeoutResolver(db, e.TenantID)(e)
}

// ---- One-time data migrations ----

// AppMigration records a one-time data migration that has run.
type AppMigration struct {
	Name      string    `gorm:"primaryKey;size:128"`
	AppliedAt time.Time `gorm:"not null"`
}

// TableName for AppMigration.
func (AppMigration) TableName() string { return "app_migrations" }

// RunOnce runs fn in a transaction unless a migration called name has
// already been recorded.
func RunOnce(db *gorm.DB, name string, fn func(tx *gorm.DB) error) error {
	var n int64
	if err := db.Model(&AppMigration{}).Where("name = ?", name).Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := fn(tx); err != nil {
			return err
		}
		return tx.Create(&AppMigration{Name: name, AppliedAt: time.Now()}).Error
	})
}

// MigrateInheritedSettings turns the per-extension and per-mailbox columns
// that held a hard-coded default into NULL ("inherit"), so tenant and
// system defaults apply to them. Values someone changed are kept as the
// extension's own setting. Mailboxes were created with 300 seconds by the
// API and 180 was the engine's fallback, so both count as defaults.
func MigrateInheritedSettings(db *gorm.DB) error {
	if err := migratePinFromOwn(db); err != nil {
		return err
	}
	if err := migrateLegacyRooms(db); err != nil {
		return err
	}
	if err := migrateOutboxDirect(db); err != nil {
		return err
	}
	if err := migrateConversations(db); err != nil {
		return err
	}
	if err := scrubAuditPassphrases(db); err != nil {
		return err
	}
	if err := fillProvisioningSecrets(db); err != nil {
		return err
	}
	if err := migrateRecordingDefaults(db); err != nil {
		return err
	}
	if err := migrateForwarding(db); err != nil {
		return err
	}
	return RunOnce(db, "settings_inherit_columns_v1", func(tx *gorm.DB) error {
		for _, q := range []string{
			"UPDATE voicemail_boxes SET max_messages = NULL WHERE max_messages IN (0, 50)",
			"UPDATE voicemail_boxes SET max_message_secs = NULL WHERE max_message_secs IN (0, 180, 300)",
			"UPDATE voicemail_boxes SET attach_file = NULL WHERE attach_file = true",
			"UPDATE voicemail_boxes SET skip_instructions = NULL WHERE skip_instructions = false",
			"UPDATE extensions SET call_timeout = NULL WHERE call_timeout IN (0, 30)",
		} {
			if err := tx.Exec(q).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// migrateRecordingDefaults moves recording and fax values to the inherited
// settings, once. What was off or at the old built-in default inherits, so
// nothing changes until someone sets a default. A plan's own recording
// retention stays in force: it's locked, as tenants couldn't change it.
func migrateRecordingDefaults(db *gorm.DB) error {
	return RunOnce(db, "settings_recording_fax_v1", func(tx *gorm.DB) error {
		has := func(m interface{}, col string) bool {
			return tx.Migrator().HasTable(m) && tx.Migrator().HasColumn(m, col)
		}
		var qs []string
		if has(&Extension{}, "record_inbound") {
			qs = append(qs, "UPDATE extensions SET record_inbound = NULL, record_outbound = NULL WHERE NOT COALESCE(record_inbound, false) AND NOT COALESCE(record_outbound, false)")
			if tx.Dialector.Name() == "postgres" {
				qs = append(qs, "ALTER TABLE extensions ALTER COLUMN record_inbound DROP DEFAULT, ALTER COLUMN record_outbound DROP DEFAULT")
			}
		}
		if has(&FaxBox{}, "retention_days") {
			qs = append(qs, "UPDATE fax_boxes SET retention_days = NULL WHERE retention_days = 90")
			if tx.Dialector.Name() == "postgres" {
				qs = append(qs, "ALTER TABLE fax_boxes ALTER COLUMN retention_days DROP DEFAULT")
			}
		}
		for _, q := range qs {
			if err := tx.Exec(q).Error; err != nil {
				return err
			}
		}
		if has(&TenantProfile{}, "recording_retention") {
			var plans []struct {
				ID                 uint
				RecordingRetention int
			}
			if err := tx.Table("tenant_profiles").Select("id", "recording_retention").
				Where("recording_retention > 0 AND recording_retention <> ?", DefaultRecordingRetentionDays).Scan(&plans).Error; err != nil {
				return err
			}
			for _, p := range plans {
				days := p.RecordingRetention
				if days > 3650 {
					days = 3650
				}
				b, _ := json.Marshal(days)
				row := SettingValue{Scope: SettingScopeProfile, ScopeID: p.ID, Module: ModuleRecording, Key: SetRCRetention, Value: string(b), Locked: true}
				if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
					return err
				}
			}
		}
		if has(&ExtensionProfile{}, "permissions") {
			var profiles []ExtensionProfile
			if err := tx.Select("id", "permissions").Find(&profiles).Error; err != nil {
				return err
			}
			for _, p := range profiles {
				if p.Permissions.Recording == nil || *p.Permissions.Recording {
					continue
				}
				p.Permissions.Recording = nil
				if err := tx.Model(&ExtensionProfile{}).Where("id = ?", p.ID).Update("permissions", p.Permissions).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// migratePinFromOwn keeps the PIN skip where it already worked: before
// voicemail.pin_from_own_endpoint, a feature code set to "skip_own" was
// enough. A tenant with such a code gets the setting at "skip", once; a
// system-wide code sets it for the system.
func migratePinFromOwn(db *gorm.DB) error {
	return RunOnce(db, "vm_pin_from_own_v1", func(tx *gorm.DB) error {
		if !tx.Migrator().HasTable(&FeatureCode{}) {
			return nil // nothing to carry over
		}
		var codes []FeatureCode
		if err := tx.Select("tenant_id", "params").Find(&codes).Error; err != nil {
			return err
		}
		b, _ := json.Marshal(PinFromOwnSkip)
		for _, fc := range codes {
			if fc.Params["pin"] != "skip_own" {
				continue
			}
			row := SettingValue{Scope: SettingScopeSystem, Module: ModuleVoicemail, Key: SetVMPinFromOwn, Value: string(b)}
			if fc.TenantID != nil && *fc.TenantID != 0 {
				row.Scope, row.ScopeID = SettingScopeTenant, *fc.TenantID
			}
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// scrubAuditPassphrases redacts tenant export passphrases the audit log
// recorded before its redaction knew the word.
func scrubAuditPassphrases(db *gorm.DB) error {
	return RunOnce(db, "audit_scrub_passphrases_v1", func(tx *gorm.DB) error {
		if !tx.Migrator().HasTable(&AuditLog{}) {
			return nil
		}
		like := "new_value LIKE ?"
		if tx.Dialector.Name() == "postgres" {
			like = "new_value::text LIKE ?"
		}
		var logs []AuditLog
		if err := tx.Where(like, "%passphrase%").Find(&logs).Error; err != nil {
			return err
		}
		for _, l := range logs {
			var v interface{}
			if json.Unmarshal(l.NewValue, &v) != nil {
				continue
			}
			clean, _ := json.Marshal(redactKey(v, "passphrase"))
			if err := tx.Model(&AuditLog{}).Where("id = ?", l.ID).Update("new_value", json.RawMessage(clean)).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// redactKey replaces the value of every field named key, at any depth.
func redactKey(v interface{}, key string) interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		for k, val := range t {
			if strings.EqualFold(k, key) {
				t[k] = "[redacted]"
			} else {
				t[k] = redactKey(val, key)
			}
		}
	case []interface{}:
		for i := range t {
			t[i] = redactKey(t[i], key)
		}
	}
	return v
}
