package models

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"text/template"
	"time"
)

// ProvisioningVariables holds variables for template rendering.
//
// Device templates are Go text/templates executed with this struct as data.
// The templates imported from FusionPBX reference it as $.Field so they
// also work inside range blocks; see devicetemplates/NOTICE.md for how the
// FusionPBX Smarty variables map onto these fields.
type ProvisioningVariables struct {
	// Device info
	MAC          string
	DeviceName   string
	Model        string
	Manufacturer string
	Template     string // template name

	// Server info
	Server     string
	Domain     string
	ServerIP   string
	ServerPort int
	Transport  string

	// Lines (indexed by line number)
	Lines map[int]LineVariables

	// Programmable keys by FusionPBX category: "line", "memory",
	// "programmable", "expansion", "expansion-1", ...
	Keys map[string][]KeyVariables

	// Phone book entries
	Contacts []ContactVariables

	// Settings that point the phone at the shared contacts (SetPhonebook).
	phonebook []ConfigAddition

	// Per-device custom settings (FusionPBX $settings)
	CustomSettings []SettingVariable

	// Vendor settings (FusionPBX default settings such as
	// yealink_codec_pcmu_enable), overlaid with the device profile's
	// config_overrides. Missing keys render as "".
	Settings map[string]string

	// Firmware
	FirmwareURL     string
	FirmwareVersion string

	// Tenant info
	TenantName   string
	TenantDomain string

	// Misc
	ProvisionURL string
	Timestamp    time.Time
}

// LineVariables holds variables for a single line
type LineVariables struct {
	LineNumber             int
	Extension              string
	DisplayName            string
	Label                  string
	UserID                 string
	AuthUser               string
	Password               string
	Server                 string
	SecondaryServer        string
	Servers                map[int]string // 1 = primary, 2 = secondary
	OutboundProxy          string
	OutboundProxySecondary string
	Port                   int
	Transport              string // udp, tcp, tls, dns srv
	RegisterExpires        int    // seconds (minutes for Grandstream, as FusionPBX does)
	SharedLine             string
	LineKeys               string
	Enabled                bool
}

// KeyVariables is one programmable key (BLF, speed dial, ...).
type KeyVariables struct {
	ID        int
	Category  string
	Type      string // FusionPBX key type: "blf", "speed dial", "line", ...
	Line      string
	Value     string
	Extension string
	Label     string
	Icon      string
	Protected string
}

// ContactVariables is one phone book entry.
type ContactVariables struct {
	ID             string
	Category       string
	GivenName      string
	FamilyName     string
	Organization   string
	PhoneNumber    string
	PhoneExtension string
	Numbers        []ContactNumber
}

// ContactNumber is one number of a contact.
type ContactNumber struct {
	PhoneNumber    string
	PhoneExtension string
	Label          string
}

// SettingVariable is a name/value pair.
type SettingVariable struct {
	Name  string
	Value string
}

// LineList returns the lines ordered by line number.
func (p ProvisioningVariables) LineList() []LineVariables {
	nums := make([]int, 0, len(p.Lines))
	for n := range p.Lines {
		nums = append(nums, n)
	}
	sort.Ints(nums)
	out := make([]LineVariables, 0, len(nums))
	for _, n := range nums {
		out = append(out, p.Lines[n])
	}
	return out
}

// Key returns the key with the given id in a category ("" = any category),
// or an empty key.
func (p ProvisioningVariables) Key(category string, id interface{}) KeyVariables {
	want := toInt(id)
	for cat, keys := range p.Keys {
		if category != "" && cat != category {
			continue
		}
		for _, k := range keys {
			if k.ID == want {
				return k
			}
		}
	}
	return KeyVariables{}
}

// ProvisioningFuncs are the helper functions available to device templates.
// They give Smarty-like semantics to the converted FusionPBX templates.
func ProvisioningFuncs() template.FuncMap {
	return template.FuncMap{
		"truthy": truthy,
		"isset":  isSet,
		"eqs":    func(a, b interface{}) bool { return toString(a) == toString(b) },
		"numlt":  func(a, b interface{}) bool { return toFloat(a) < toFloat(b) },
		"numle":  func(a, b interface{}) bool { return toFloat(a) <= toFloat(b) },
		"numgt":  func(a, b interface{}) bool { return toFloat(a) > toFloat(b) },
		"numge":  func(a, b interface{}) bool { return toFloat(a) >= toFloat(b) },
		"add":    func(a, b interface{}) int { return toInt(a) + toInt(b) },
		"sub":    func(a, b interface{}) int { return toInt(a) - toInt(b) },
		"mul":    func(a, b interface{}) int { return toInt(a) * toInt(b) },
		"div": func(a, b interface{}) int {
			d := toInt(b)
			if d == 0 {
				return 0
			}
			return toInt(a) / d
		},
		"mod": func(a, b interface{}) int {
			d := toInt(b)
			if d == 0 {
				return 0
			}
			return toInt(a) % d
		},
		"upper": func(a interface{}) string { return strings.ToUpper(toString(a)) },
		"lower": func(a interface{}) string { return strings.ToLower(toString(a)) },
		"replace": func(a, old, repl interface{}) string {
			return strings.ReplaceAll(toString(a), toString(old), toString(repl))
		},
		"substr": substr,
		"seq":    seq,
		"split":  split,
		"dict":   dict,
		"list":   func(items ...interface{}) []interface{} { return items },
		"ternary": func(c bool, a, b interface{}) interface{} {
			if c {
				return a
			}
			return b
		},
	}
}

// ParseDeviceTemplate parses a device template with the provisioning helpers.
func ParseDeviceTemplate(text string) (*template.Template, error) {
	return template.New("config").Funcs(ProvisioningFuncs()).Option("missingkey=zero").Parse(text)
}

// RenderDeviceTemplate renders a device template. Output is buffered so a
// failing template never produces a half-written config.
func RenderDeviceTemplate(text string, vars ProvisioningVariables) (string, error) {
	t, err := ParseDeviceTemplate(text)
	if err != nil {
		return "", fmt.Errorf("template parse error: %w", err)
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, vars); err != nil {
		return "", fmt.Errorf("template execution error: %w", err)
	}
	return buf.String(), nil
}

// ConnectingVia is the device as its settings file should describe it. Over
// TLS everyone gets the PBX's own certificate, so the phone connects to the
// PBX's name, and still signs in to its tenant's domain.
func (d Device) ConnectingVia(pbx string) *Device {
	if strings.EqualFold(d.SIPTransport, "tls") && d.SIPProxy == "" && d.SIPServer == "" {
		d.SIPProxy = pbx
	}
	return &d
}

// BuildProvisioningVariables assembles the template data for a device. The
// device must have Lines (with Extension) and Profile preloaded.
func BuildProvisioningVariables(device *Device, tmpl *DeviceTemplate, tenant *Tenant, now time.Time) ProvisioningVariables {
	server := tenant.Domain
	if device.SIPServer != "" {
		server = device.SIPServer
	}
	port := device.SIPPort
	if port == 0 {
		port = 5060
	}
	transport := strings.ToLower(device.SIPTransport)
	if transport == "" {
		transport = "udp"
	}
	if transport == "tls" && port == 5060 {
		port = 5061 // 5060 is what every device starts with
	}
	manufacturer := device.Manufacturer
	if manufacturer == "" && tmpl != nil {
		manufacturer = tmpl.Manufacturer
	}

	vars := ProvisioningVariables{
		MAC:          device.MAC,
		DeviceName:   device.Name,
		Model:        device.Model,
		Manufacturer: device.Manufacturer,
		Server:       server,
		Domain:       tenant.Domain,
		ServerPort:   port,
		Transport:    transport,
		TenantName:   tenant.Name,
		TenantDomain: tenant.Domain,
		ProvisionURL: device.ProvisionURL,
		Timestamp:    now,
		Lines:        make(map[int]LineVariables),
		Keys:         make(map[string][]KeyVariables),
		Settings:     FusionPBXDefaultSettings(),
	}
	if tmpl != nil {
		vars.Template = tmpl.Name
	}

	// Register expiry: FusionPBX defaults to 120 s, and Grandstream takes minutes.
	expires := 120
	if strings.EqualFold(manufacturer, "grandstream") {
		expires = int(math.Round(float64(expires) / 60))
	}

	// The template decides how things are named, whoever made the phone.
	maker := manufacturer
	if tmpl != nil && tmpl.Manufacturer != "" {
		maker = tmpl.Manufacturer
	}
	// A name such as "Tom & Jerry" must not break a phone's XML file.
	text := func(s string) string { return s }
	if tmpl != nil && tmpl.ConfigType == "xml" {
		text = html.EscapeString
	}
	keysOf := map[string]int{}
	for _, line := range linesWithProfileKeys(device) {
		switch line.LineType {
		case "blf", "speed_dial":
			keysOf[line.LineType]++
			key := phoneKey(maker, tenant.Domain, line, keysOf[line.LineType])
			key.Label, key.Value = text(key.Label), text(key.Value)
			vars.Keys["line"] = append(vars.Keys["line"], key)
			continue
		}

		userID, authUser, password := line.GetEffectiveCredentials()
		displayName := line.Label
		if displayName == "" && line.Extension != nil {
			displayName = line.Extension.EffectiveCallerIDName
			if displayName == "" {
				displayName = line.Extension.Extension
			}
		}
		label := line.Label
		if label == "" {
			label = userID
		}
		shared := ""
		if line.LineType == "shared" {
			shared = "shared"
		}
		vars.Lines[line.LineNumber] = LineVariables{
			LineNumber:      line.LineNumber,
			Extension:       userID,
			DisplayName:     text(displayName),
			Label:           text(label),
			UserID:          userID,
			AuthUser:        authUser,
			Password:        password,
			Server:          server,
			Servers:         map[int]string{1: server},
			OutboundProxy:   device.SIPProxy,
			Port:            port,
			Transport:       transport,
			RegisterExpires: expires,
			SharedLine:      shared,
			Enabled:         line.Enabled,
		}
	}
	for cat := range vars.Keys {
		keys := vars.Keys[cat]
		sort.Slice(keys, func(i, j int) bool { return keys[i].ID < keys[j].ID })
	}

	if p := device.Profile; p != nil {
		if p.NTPServer != "" {
			vars.Settings["ntp_server_primary"] = p.NTPServer
			vars.Settings["snom_ntp_server"] = p.NTPServer
		}
		if tmpl != nil {
			addProfileSettings(vars.Settings, p, maker, tmpl.ConfigTemplate, now)
		}
		if p.ConfigOverrides != "" {
			var overrides map[string]interface{}
			if err := json.Unmarshal([]byte(p.ConfigOverrides), &overrides); err == nil {
				for k, v := range overrides {
					vars.Settings[k] = toString(v)
				}
			}
		}
	}
	return vars
}

// --- helpers ----------------------------------------------------------------

// truthy follows PHP/Smarty truthiness, except that the string "false"
// is false (FusionPBX stores booleans as "true"/"false").
func truthy(v interface{}) bool {
	if v == nil {
		return false
	}
	switch x := v.(type) {
	case bool:
		return x
	case string:
		s := strings.TrimSpace(strings.ToLower(x))
		return s != "" && s != "0" && s != "false"
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int() != 0
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return rv.Uint() != 0
	case reflect.Float32, reflect.Float64:
		return rv.Float() != 0
	case reflect.Map, reflect.Slice, reflect.Array:
		return rv.Len() > 0
	case reflect.Ptr, reflect.Interface:
		return !rv.IsNil()
	}
	return true
}

// isSet reports whether a value is present. Empty strings and zero numbers
// count as unset: CallSign has no NULL/"" distinction in template data.
func isSet(v interface{}) bool {
	if v == nil {
		return false
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.String, reflect.Map, reflect.Slice, reflect.Array:
		return rv.Len() > 0
	case reflect.Ptr, reflect.Interface:
		return !rv.IsNil()
	case reflect.Struct:
		return !rv.IsZero()
	case reflect.Bool:
		return true
	}
	return !rv.IsZero()
}

func toString(v interface{}) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		if x == math.Trunc(x) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

func toFloat(v interface{}) float64 {
	switch x := v.(type) {
	case int:
		return float64(x)
	case float64:
		return x
	}
	f, _ := strconv.ParseFloat(strings.TrimSpace(toString(v)), 64)
	return f
}

func toInt(v interface{}) int {
	return int(toFloat(v))
}

// substr mirrors PHP substr(s, start[, length]) including negative offsets.
func substr(s interface{}, args ...interface{}) string {
	str := toString(s)
	n := len(str)
	if len(args) == 0 {
		return str
	}
	start := toInt(args[0])
	if start < 0 {
		start += n
		if start < 0 {
			start = 0
		}
	}
	if start > n {
		return ""
	}
	end := n
	if len(args) > 1 {
		l := toInt(args[1])
		if l < 0 {
			end = n + l
		} else {
			end = start + l
		}
		if end > n {
			end = n
		}
		if end < start {
			return ""
		}
	}
	return str[start:end]
}

// seq returns the integers from a to b inclusive (Smarty {for $i=a to b}).
func seq(a, b interface{}) []int {
	from, to := toInt(a), toInt(b)
	if to < from || to-from > 10000 {
		return nil
	}
	out := make([]int, 0, to-from+1)
	for i := from; i <= to; i++ {
		out = append(out, i)
	}
	return out
}

// split turns a comma separated setting into a list; lists pass through.
func split(v interface{}) []string {
	switch x := v.(type) {
	case []string:
		return x
	case nil:
		return nil
	}
	s := strings.TrimSpace(toString(v))
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

// dict builds a map from key/value pairs (Smarty array literals).
func dict(kv ...interface{}) map[string]string {
	m := make(map[string]string, len(kv)/2)
	for i := 0; i+1 < len(kv); i += 2 {
		m[toString(kv[i])] = toString(kv[i+1])
	}
	return m
}
