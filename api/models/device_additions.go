package models

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"regexp"
	"slices"
	"sort"
	"strings"
	"text/template"
	"unicode"
)

// Config additions put settings of the admin's own into a phone's or a
// gateway's settings file, on top of its template. They are lines of
// "name = value", and may use what the file is about: {{.Port}},
// {{.UserID}}, {{.Password}}. A setting the file has already gets the new
// value; any other is added.
//
// They come from four places, each winning over the ones before it: the
// device profile, the device, the extension on a line (for that type of
// device, wherever it's put), and that one line.

const (
	// MaxDevicePorts is more ports than any gateway has.
	MaxDevicePorts = 500
	maxAdditions   = 64 << 10
)

// DeviceConfig is what an extension adds to the settings of devices of a
// type it has a line on. No model is every model of the maker, and no maker
// every device.
type DeviceConfig struct {
	Manufacturer string `json:"manufacturer"`
	Model        string `json:"model"`
	Additions    string `json:"additions"`
}

// matches reports whether the device is of this type.
func (c DeviceConfig) matches(maker, model string) bool {
	return (c.Manufacturer == "" || strings.EqualFold(c.Manufacturer, maker)) &&
		(c.Model == "" || strings.EqualFold(c.Model, model))
}

// DeviceAdditionData is what additions for a whole device can use.
type DeviceAdditionData struct {
	MAC, DeviceName, Model   string
	Domain, Server           string
	ServerPort               int
	Transport, OutboundProxy string
	Ports                    int
}

// PortAdditionData is what additions for a port (on a phone, a line) can
// use. A port with no extension has the number and nothing of an extension.
type PortAdditionData struct {
	DeviceAdditionData
	Port  int // from 1
	Index int // from 0
	// Used says whether an extension is on it.
	Used                         bool
	Extension, UserID, AuthUser  string
	Password, DisplayName, Label string
	RegisterExpires              int
}

// ConfigAddition is a setting put into a file.
type ConfigAddition struct {
	Name     string `json:"name"`
	Value    string `json:"value"`
	From     string `json:"from"` // contacts, profile, device, extension, line
	Port     int    `json:"port,omitempty"`
	Replaced bool   `json:"replaced"` // the template had it
}

var (
	// Setting names of every maker: P4060, account.1.label, user_name[1].
	additionName  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.:\-]*(\[[0-9]+\])?$`)
	templateWhere = regexp.MustCompile(`^template: config:(\d+)(?::\d+)?: (?:executing "config" at <.*?>: )?`)
	noSuchField   = regexp.MustCompile(`can't evaluate field (\w+)`)
)

// renderAdditions gives the settings text comes to for data.
func renderAdditions(text string, data interface{}) ([]ConfigAddition, error) {
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	t, err := template.New("config").Funcs(ProvisioningFuncs()).Parse(text)
	var buf bytes.Buffer
	if err == nil {
		err = t.Execute(&buf, data)
	}
	if err != nil {
		return nil, additionError(err)
	}
	var out []ConfigAddition
	for _, line := range strings.Split(buf.String(), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		if !ok {
			return nil, fmt.Errorf("%q isn't a setting: write it as name = value", short(line))
		}
		if !additionName.MatchString(name) {
			return nil, fmt.Errorf("%q can't be the name of a setting", short(name))
		}
		out = append(out, ConfigAddition{Name: name, Value: value})
	}
	return out, nil
}

func short(s string) string {
	if r := []rune(s); len(r) > 60 {
		return string(r[:60]) + "…"
	}
	return s
}

// additionError says in plain words where a template goes wrong.
func additionError(err error) error {
	msg, where := err.Error(), ""
	if m := templateWhere.FindStringSubmatch(msg); m != nil {
		msg, where = msg[len(m[0]):], "Line "+m[1]+": "
	}
	if m := noSuchField.FindStringSubmatch(msg); m != nil {
		return fmt.Errorf("%sthere is no {{.%s}} here", where, m[1])
	}
	return fmt.Errorf("%s%s", where, msg)
}

// CheckConfigAdditions says what is wrong with additions before they're
// saved. perPort are those for each port or line.
func CheckConfigAdditions(text string, perPort bool) error {
	if len(text) > maxAdditions {
		return fmt.Errorf("That's too long")
	}
	dev := DeviceAdditionData{MAC: "001122334455", Domain: "example.com", Server: "example.com", ServerPort: 5060, Transport: "udp", Ports: 2}
	if !perPort {
		_, err := renderAdditions(text, dev)
		return err
	}
	for _, d := range []PortAdditionData{
		{DeviceAdditionData: dev, Port: 1, Used: true, Extension: "101", UserID: "101", AuthUser: "101", Password: "secret", DisplayName: "Room 101", Label: "101", RegisterExpires: 120},
		{DeviceAdditionData: dev, Port: 2, Index: 1},
	} {
		if _, err := renderAdditions(text, d); err != nil {
			return err
		}
	}
	return nil
}

// CleanDeviceConfigs tidies an extension's settings by device type, or says
// what is wrong with one.
func CleanDeviceConfigs(in []DeviceConfig) ([]DeviceConfig, error) {
	out := []DeviceConfig{}
	seen := map[string]bool{}
	for _, c := range in {
		c.Manufacturer, c.Model = strings.TrimSpace(c.Manufacturer), strings.TrimSpace(c.Model)
		if strings.TrimSpace(c.Additions) == "" {
			continue
		}
		name := strings.TrimSpace(c.Manufacturer + " " + c.Model)
		if name == "" {
			name = "any device"
		}
		if key := strings.ToLower(c.Manufacturer + "|" + c.Model); seen[key] {
			return nil, fmt.Errorf("There are settings for %s twice", name)
		} else {
			seen[key] = true
		}
		if err := CheckConfigAdditions(c.Additions, true); err != nil {
			return nil, fmt.Errorf("Settings for %s: %w", name, err)
		}
		out = append(out, c)
	}
	return out, nil
}

// plainName keeps a name from starting a setting of its own.
func plainName(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

// deviceAdditions are a device's additions in the order they apply. vars are
// its provisioning variables.
func deviceAdditions(d *Device, tmpl *DeviceTemplate, vars ProvisioningVariables) ([]ConfigAddition, error) {
	dev := DeviceAdditionData{MAC: d.MAC, DeviceName: plainName(d.Name), Model: d.Model, Domain: vars.Domain,
		Server: vars.Server, ServerPort: vars.ServerPort, Transport: vars.Transport, OutboundProxy: d.SIPProxy, Ports: d.Ports}
	maker := d.Manufacturer
	if maker == "" && tmpl != nil {
		maker = tmpl.Manufacturer
	}

	lines := map[int]*DeviceLine{}
	var numbers []int
	for i := range d.Lines {
		l := &d.Lines[i]
		if _, ok := vars.Lines[l.LineNumber]; ok && l.Enabled && l.LineType != "blf" && l.LineType != "speed_dial" {
			lines[l.LineNumber] = l
			numbers = append(numbers, l.LineNumber)
		}
	}
	sort.Ints(numbers)
	if d.Ports > 0 {
		// Every port, so one whose extension was taken off is emptied too.
		numbers = numbers[:0]
		for n := 1; n <= d.Ports; n++ {
			numbers = append(numbers, n)
		}
	}
	port := func(n int) PortAdditionData {
		p := PortAdditionData{DeviceAdditionData: dev, Port: n, Index: n - 1}
		l := lines[n]
		if l == nil || l.Extension == nil && l.UserID == "" {
			return p
		}
		v := vars.Lines[n]
		p.Used, p.Extension, p.UserID, p.AuthUser, p.Password, p.RegisterExpires = true, v.Extension, v.UserID, v.AuthUser, v.Password, v.RegisterExpires
		// Escaped for the template; here the file's format decides.
		p.DisplayName, p.Label = plainName(html.UnescapeString(v.DisplayName)), plainName(html.UnescapeString(v.Label))
		return p
	}

	out := slices.Clone(vars.phonebook) // anything of the admin's wins over these
	add := func(text, from string, n int, data interface{}) error {
		got, err := renderAdditions(text, data)
		for i := range got {
			got[i].From, got[i].Port = from, n
		}
		out = append(out, got...)
		return err
	}
	level := func(from, whole, each string) error {
		if err := add(whole, from, 0, dev); err != nil {
			return err
		}
		for _, n := range numbers {
			if err := add(each, from, n, port(n)); err != nil {
				return err
			}
		}
		return nil
	}
	if d.Profile != nil {
		if err := level("profile", d.Profile.ConfigAdditions, d.Profile.PortAdditions); err != nil {
			return nil, err
		}
	}
	if err := level("device", d.ConfigAdditions, d.PortAdditions); err != nil {
		return nil, err
	}
	for _, n := range numbers {
		l := lines[n]
		if l == nil {
			continue
		}
		if l.Extension != nil {
			// The less exact type first.
			for _, exact := range []int{0, 1, 2} {
				for _, c := range l.Extension.DeviceConfigs {
					how := 0
					if c.Manufacturer != "" {
						how = 1
					}
					if c.Model != "" {
						how = 2
					}
					if how == exact && c.matches(maker, d.Model) {
						if err := add(c.Additions, "extension", n, port(n)); err != nil {
							return nil, err
						}
					}
				}
			}
		}
		if err := add(l.ConfigAdditions, "line", n, port(n)); err != nil {
			return nil, err
		}
	}

	// The last of a name wins.
	last := map[string]int{}
	for i, a := range out {
		last[a.Name] = i
	}
	kept := out[:0]
	for i, a := range out {
		if last[a.Name] == i {
			kept = append(kept, a)
		}
	}
	return kept, nil
}

// RenderDevice makes a device's settings file: its template, then the
// additions, which it also returns.
func RenderDevice(d *Device, tmpl *DeviceTemplate, vars ProvisioningVariables) (string, []ConfigAddition, error) {
	text, err := RenderDeviceTemplate(tmpl.ConfigTemplate, vars)
	if err != nil {
		return "", nil, err
	}
	adds, err := deviceAdditions(d, tmpl, vars)
	if err != nil || len(adds) == 0 {
		return text, adds, err
	}
	switch tmpl.ConfigType {
	case "xml":
		text = addToXML(text, adds)
	case "json":
		text, err = addToJSON(text, adds)
	default:
		text = addToText(text, adds)
	}
	return text, adds, err
}

// addToText sets "name = value" lines.
func addToText(text string, adds []ConfigAddition) string {
	var end strings.Builder
	for i, a := range adds {
		re := regexp.MustCompile(`(?m)^([ \t]*` + regexp.QuoteMeta(a.Name) + `[ \t]*=[ \t]*)[^\r\n]*`)
		if strings.Contains(text, a.Name) && re.MatchString(text) {
			adds[i].Replaced = true
			text = re.ReplaceAllStringFunc(text, func(s string) string { return re.FindStringSubmatch(s)[1] + a.Value })
			continue
		}
		end.WriteString(a.Name + " = " + a.Value + "\n")
	}
	if end.Len() > 0 && text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return text + end.String()
}

// addToJSON sets values at the top of a JSON object.
func addToJSON(text string, adds []ConfigAddition) (string, error) {
	var doc map[string]interface{}
	if err := json.Unmarshal([]byte(text), &doc); err != nil {
		return "", fmt.Errorf("the template's file isn't a JSON object, so nothing can be added to it: %w", err)
	}
	for i, a := range adds {
		old, had := doc[a.Name]
		adds[i].Replaced = had
		doc[a.Name] = a.Value
		switch old.(type) {
		case bool, float64: // stays what it was, if it can
			var v interface{}
			if json.Unmarshal([]byte(a.Value), &v) == nil {
				doc[a.Name] = v
			}
		}
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	return string(out) + "\n", err
}

var xmlComment = regexp.MustCompile(`(?s)<!--.*?-->`)

// addToXML sets values in an XML file the way its maker writes them: an
// element of the name, or for dotted names an attribute. name[2] is the
// element with idx="2".
func addToXML(text string, adds []ConfigAddition) string {
	// The same text with its comments blanked, to search.
	plain := xmlComment.ReplaceAllStringFunc(text, func(s string) string { return strings.Repeat(" ", len(s)) })
	type edit struct {
		from, to int
		with     string
	}
	var edits []edit
	has := func(s string) bool { return strings.Contains(plain, s) }
	// Where settings the file doesn't have go.
	at := strings.LastIndex(plain, "</")
	for _, end := range []string{"</phone-settings>", "</flat-profile>"} {
		if i := strings.LastIndex(plain, end); i >= 0 {
			at = i
		}
	}
	gs2 := false
	if i := strings.LastIndex(plain, "</config>"); i >= 0 && has("<gs_provision") {
		at, gs2 = i, has(`<config version="2"`)
	}
	if at < 0 {
		at = len(plain)
	}

	var more strings.Builder
	for i, a := range adds {
		value := html.EscapeString(a.Value)
		name, idx, _ := strings.Cut(strings.TrimSuffix(a.Name, "]"), "[")
		q := regexp.QuoteMeta(name)
		found := false
		if has(name) {
			open := `(?:\s[^<>]*)?`
			if idx != "" {
				open = `\s(?:[^<>]*\s)?idx="` + idx + `"[^<>]*`
			}
			for _, m := range regexp.MustCompile(`<`+q+`(`+open+`)>([^<]*)</`+q+`\s*>|<`+q+`(`+open+`)/>`).FindAllStringSubmatchIndex(plain, -1) {
				found = true
				if m[4] >= 0 {
					edits = append(edits, edit{m[4], m[5], value})
				} else {
					attrs := strings.TrimRight(text[m[6]:m[7]], " ")
					edits = append(edits, edit{m[0], m[1], "<" + name + attrs + ">" + value + "</" + name + ">"})
				}
			}
			if !found && strings.Contains(name, ".") {
				for _, m := range regexp.MustCompile(`\s`+q+`\s*=\s*"([^"]*)"|<item\s+name="`+q+`"\s*>([^<]*)</item>`).FindAllStringSubmatchIndex(plain, -1) {
					found = true
					if m[2] >= 0 {
						edits = append(edits, edit{m[2], m[3], value})
					} else {
						edits = append(edits, edit{m[4], m[5], value})
					}
				}
			}
		}
		if adds[i].Replaced = found; found {
			continue
		}
		switch {
		case gs2:
			fmt.Fprintf(&more, "<item name=\"%s\">%s</item>\n", name, value)
		case strings.Contains(name, "."):
			fmt.Fprintf(&more, "<CALLSIGN %s=\"%s\"/>\n", name, value)
		case idx != "":
			fmt.Fprintf(&more, "<%s idx=\"%s\" perm=\"\">%s</%s>\n", name, idx, value, name)
		default:
			fmt.Fprintf(&more, "<%s>%s</%s>\n", name, value, name)
		}
	}
	if more.Len() > 0 {
		edits = append(edits, edit{at, at, more.String()})
	}
	sort.SliceStable(edits, func(i, j int) bool { return edits[i].from < edits[j].from })
	var out strings.Builder
	pos := 0
	for _, e := range edits {
		if e.from < pos {
			continue // the same place under two names
		}
		out.WriteString(text[pos:e.from] + e.with)
		pos = e.to
	}
	return out.String() + text[pos:]
}
