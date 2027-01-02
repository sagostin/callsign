// Package planwalk reads dialplan XML and works out what FreeSWITCH would do
// with a call in it, without placing one. It follows mod_dialplan_xml: every
// extension is tried in order until one takes the call, the actions of those
// that matched are collected, and only then are they run. So a variable an
// action sets isn't seen by later conditions, unless the action is inline.
package planwalk

import (
	"encoding/xml"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Action struct {
	App    string
	Data   string
	Anti   bool // runs when the condition doesn't match
	Inline bool
}

type Condition struct {
	Field      string
	Expression string
	Break      string            // on-false (or empty), on-true, always, never
	Time       map[string]string // wday, time-of-day, date-time…
	Actions    []Action
	// Unsupported is something this package can't work out.
	Unsupported string
}

type Extension struct {
	Name       string
	Continue   bool
	Conditions []Condition
	XML        string
}

var timeAttrs = map[string]bool{"year": true, "yday": true, "mon": true, "mday": true, "week": true, "mweek": true, "wday": true,
	"hour": true, "minute": true, "minute-of-day": true, "time-of-day": true, "date-time": true, "tz-offset": true, "dst": true}

func isTrue(s string) bool {
	switch strings.ToLower(s) {
	case "true", "yes", "on", "enable", "enabled", "active", "allow", "t", "y", "1":
		return true
	}
	return false
}

// Parse returns the extensions in a piece of dialplan XML: a whole document,
// or any number of <extension> elements. With an error, it returns those
// before the broken place.
func Parse(src string) ([]Extension, error) {
	const open = "<x>"
	if i := strings.Index(src, "?>"); strings.HasPrefix(strings.TrimSpace(src), "<?xml") && i > 0 {
		src = src[i+2:]
	}
	all := open + src + "</x>"
	dec := xml.NewDecoder(strings.NewReader(all))
	var out []Extension
	for {
		at := dec.InputOffset()
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return out, err
		}
		start, ok := tok.(xml.StartElement)
		if !ok || start.Name.Local != "extension" {
			continue
		}
		e := Extension{Name: attr(start, "name"), Continue: isTrue(attr(start, "continue"))}
		if err := e.read(dec); err != nil {
			return out, err
		}
		e.XML = strings.TrimSpace(all[at:dec.InputOffset()])
		out = append(out, e)
	}
}

func attr(s xml.StartElement, name string) string {
	for _, a := range s.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

func (e *Extension) read(dec *xml.Decoder) error {
	for {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.EndElement:
			return nil
		case xml.StartElement:
			if t.Name.Local != "condition" {
				if err := dec.Skip(); err != nil {
					return err
				}
				continue
			}
			c := Condition{Field: attr(t, "field"), Expression: attr(t, "expression"), Break: attr(t, "break")}
			for _, a := range t.Attr {
				switch name := a.Name.Local; {
				case timeAttrs[name]:
					if c.Time == nil {
						c.Time = map[string]string{}
					}
					c.Time[name] = a.Value
				case name == "regex":
					c.Unsupported = "a condition with several patterns"
				}
			}
			if err := c.read(dec); err != nil {
				return err
			}
			e.Conditions = append(e.Conditions, c)
		}
	}
}

func (c *Condition) read(dec *xml.Decoder) error {
	for {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.EndElement:
			return nil
		case xml.StartElement:
			switch t.Name.Local {
			case "action", "anti-action":
				c.Actions = append(c.Actions, Action{App: attr(t, "application"), Data: attr(t, "data"),
					Anti: t.Name.Local == "anti-action", Inline: isTrue(attr(t, "inline"))})
			case "expression":
				text, err := innerText(dec)
				if err != nil {
					return err
				}
				if c.Expression == "" {
					c.Expression = text
				}
				continue
			case "condition":
				c.Unsupported = "a condition inside another"
			}
			if err := dec.Skip(); err != nil {
				return err
			}
		}
	}
}

func innerText(dec *xml.Decoder) (string, error) {
	var b strings.Builder
	for {
		tok, err := dec.Token()
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.CharData:
			b.Write(t)
		case xml.EndElement:
			return strings.TrimSpace(b.String()), nil
		}
	}
}

// Call is a call going through the dialplan.
type Call struct {
	Fields map[string]string // destination_number, caller_id_number…
	Vars   map[string]string // channel variables
	At     time.Time
	// Func answers a ${command arguments} in a condition; ok is false for
	// one it doesn't know.
	Func func(name, args string) (value string, ok bool)
	// Patterns stands in for expressions Go's regexp can't run
	// and lookahead can't read.
	Patterns map[string]func(string) bool
}

// Check is one condition compared with the call.
type Check struct {
	What   string `json:"what"`
	Value  string `json:"value"`
	Wanted string `json:"wanted"`
	Result Result `json:"result"`
}

type Result string

const (
	Yes     Result = "yes"
	No      Result = "no"
	Unknown Result = "unknown" // Check.Wanted says why
)

// Step is what became of one extension.
type Step struct {
	Result Result
	Checks []Check
	// Actions run if the call gets to them, with $1… filled in.
	Actions []Action
}

// Partly reports whether some conditions matched and left something to do
// before a later one failed. The switch goes on to the next extension, but
// still runs those actions.
func (s Step) Partly() bool {
	if s.Result != No {
		return false
	}
	for _, a := range s.Actions {
		if !a.Inline {
			return true
		}
	}
	return false
}

// Hunt tries the extensions in order and returns a step for each one the
// switch would look at.
func (c *Call) Hunt(exts []Extension) []Step {
	var steps []Step
	for i := range exts {
		s := c.try(&exts[i])
		steps = append(steps, s)
		if s.Result == Yes && !exts[i].Continue {
			break
		}
	}
	return steps
}

func (c *Call) try(e *Extension) Step {
	s := Step{Result: No}
	for i := range e.Conditions {
		cond := &e.Conditions[i]
		check, groups := c.check(cond)
		s.Checks = append(s.Checks, check)
		if check.Result == Unknown {
			return Step{Result: Unknown, Checks: s.Checks}
		}
		ok := check.Result == Yes
		s.Result = check.Result
		for _, a := range cond.Actions {
			if a.Anti == ok {
				continue
			}
			s.Result = Yes // an anti-action takes the call too
			a.Data = fillGroups(a.Data, groups)
			if a.Inline {
				c.set(a)
			}
			s.Actions = append(s.Actions, a)
		}
		if cond.Break == "always" || (cond.Break == "on-true" && ok) || ((cond.Break == "" || cond.Break == "on-false") && !ok) {
			break
		}
	}
	return s
}

func (c *Call) check(cond *Condition) (Check, []string) {
	if cond.Unsupported != "" {
		return Check{Wanted: cond.Unsupported, Result: Unknown}, nil
	}
	if len(cond.Time) > 0 {
		ch := c.checkTime(cond.Time)
		if ch.Result != Yes || cond.Field == "" {
			return ch, nil
		}
	}
	if cond.Field == "" {
		return Check{Result: Yes}, nil
	}
	ch := Check{What: cond.Field, Wanted: cond.Expression}
	value, known := c.Fields[cond.Field], true
	if strings.Contains(cond.Field, "$") {
		value, known = c.Expand(cond.Field)
	}
	if ch.Value = value; !known {
		ch.Result, ch.Wanted = Unknown, "the value of "+cond.Field
		return ch, nil
	}
	if f := c.Patterns[cond.Expression]; f != nil {
		ch.Result = result(f(value))
		return ch, []string{value}
	}
	re, err := compile(cond.Expression)
	if err != nil {
		if f := lookahead(cond.Expression); f != nil {
			ch.Result = result(f(value))
			return ch, []string{value}
		}
		ch.Result, ch.Wanted = Unknown, "the pattern "+cond.Expression
		return ch, nil
	}
	groups := re.FindStringSubmatch(value)
	ch.Result = result(groups != nil)
	return ch, groups
}

func result(ok bool) Result {
	if ok {
		return Yes
	}
	return No
}

// compile reads an expression as FreeSWITCH does: plain, or /…/ with options.
func compile(expr string) (*regexp.Regexp, error) {
	if strings.HasPrefix(expr, "/") {
		if end := strings.LastIndex(expr, "/"); end > 0 {
			flags := ""
			for _, f := range expr[end+1:] {
				if strings.ContainsRune("ims", f) {
					flags += string(f)
				}
			}
			if expr = expr[1:end]; flags != "" {
				expr = "(?" + flags + ")" + expr
			}
		}
	}
	return regexp.Compile(expr)
}

var groupRE = regexp.MustCompile(`\$(\d)|\$\{(\d)\}`)

func fillGroups(data string, groups []string) string {
	if groups == nil {
		return data
	}
	return groupRE.ReplaceAllStringFunc(data, func(m string) string {
		n, _ := strconv.Atoi(strings.Trim(m, "${}"))
		if n < len(groups) {
			return groups[n]
		}
		return ""
	})
}

// innermostRE is a ${…} with none inside it.
var innermostRE = regexp.MustCompile(`\$\{([^${}]*)\}`)

// Expand fills in ${variables}. known is false if part of it can't be known
// here; that part is left as it was.
func (c *Call) Expand(s string) (out string, known bool) {
	known = true
	var kept []string
	for n := 0; n < 100; n++ {
		m := innermostRE.FindStringSubmatchIndex(s)
		if m == nil {
			break
		}
		inside := s[m[2]:m[3]]
		value, ok := "", true
		if i := strings.IndexAny(inside, " ("); i > 0 {
			args := inside[i+1:]
			if inside[i] == '(' {
				args = strings.TrimSuffix(args, ")")
			}
			if ok = c.Func != nil; ok {
				value, ok = c.Func(inside[:i], args)
			}
		} else if v, set := c.Vars[inside]; set {
			value = v
		} else {
			value = c.Fields[inside]
		}
		if !ok { // put aside, so it isn't found again
			known = false
			kept = append(kept, s[m[0]:m[1]])
			value = "\x00" + strconv.Itoa(len(kept)-1) + "\x01"
		}
		s = s[:m[0]] + value + s[m[1]:]
	}
	for i := len(kept) - 1; i >= 0; i-- {
		s = strings.Replace(s, "\x00"+strconv.Itoa(i)+"\x01", kept[i], 1)
	}
	return s, known
}

func (c *Call) set(a Action) {
	data, _ := c.Expand(a.Data)
	switch a.App {
	case "set", "export":
		if name, value, ok := strings.Cut(strings.TrimPrefix(data, "nolocal:"), "="); ok {
			c.Vars[strings.TrimSpace(name)] = strings.TrimSpace(value)
		}
	case "unset":
		delete(c.Vars, strings.TrimSpace(data))
	}
}

// PassesVar is set ahead of a module that hands the call back to the
// dialplan (models.ReturningVar).
const PassesVar = "callsign_returning"

// End is where a run of actions stops.
type End struct {
	Kind EndKind
	App  string // the action it stops at, "" if they ran out
	Data string
	// Number and Context are where a transfer goes.
	Number, Context string
	// Step and Action are the index of the action's step and its place there.
	Step, Action int
}

type EndKind string

const (
	Transferred EndKind = "transfer"
	Refused     EndKind = "refused" // hangup, or an error to the phone
	HandledBy   EndKind = "socket"  // one of CallSign's modules
	Bridged     EndKind = "bridge"
	Runs        EndKind = "app" // an application that keeps the call
	RanOut      EndKind = "end" // nothing left to do: the call ends
)

// lasting are applications a call stays in until it ends.
var lasting = map[string]bool{"conference": true, "ivr": true, "park": true, "valet_park": true, "fifo": true, "callcenter": true,
	"echo": true, "delay_echo": true, "voicemail": true, "rxfax": true, "txfax": true, "endless_playback": true, "eavesdrop": true,
	"intercept": true, "pickup": true, "lua": true, "javascript": true, "python": true, "deflect": true, "redirect": true}

// Run runs the actions the steps collected, and stops where the call would.
func (c *Call) Run(steps []Step) End {
	for i, s := range steps {
		for j, a := range s.Actions {
			end := End{App: a.App, Step: i, Action: j}
			end.Data, _ = c.Expand(a.Data)
			switch a.App {
			case "transfer":
				f := strings.Fields(end.Data)
				if len(f) == 0 || strings.HasPrefix(f[0], "-") || (len(f) > 1 && !strings.EqualFold(f[1], "XML")) {
					end.Kind = Runs
					return end
				}
				end.Kind, end.Number, end.Context = Transferred, f[0], c.Fields["context"]
				if len(f) > 2 {
					end.Context = f[2]
				}
				return end
			case "hangup", "respond":
				end.Kind = Refused
				return end
			case "socket":
				if c.Vars[PassesVar] != "" { // comes back: the next action follows
					delete(c.Vars, PassesVar)
					continue
				}
				end.Kind = HandledBy
				return end
			case "bridge":
				end.Kind = Bridged
				return end
			}
			if lasting[a.App] {
				end.Kind = Runs
				return end
			}
			if !a.Inline { // done already
				c.set(a)
			}
		}
	}
	return End{Kind: RanOut, Step: -1}
}
