package models

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"regexp"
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
)

// ParamType is the kind of value a param holds.
type ParamType string

const (
	ParamEnum   ParamType = "enum"
	ParamDigits ParamType = "digits"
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

var mailboxDigits = regexp.MustCompile(`^\d{1,15}$`)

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
					{Value: "skip_own", Label: "Not from the mailbox's own extension"},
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
}

// FeatureFunctions returns the function registry.
func FeatureFunctions() []FeatureFunction { return featureFunctions }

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
		switch p.Type {
		case ParamDigits:
			if !mailboxDigits.MatchString(v) {
				return nil, fmt.Errorf("%s must be digits", p.Label)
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
