package models

import (
	"encoding/json"
	"regexp"
	"strings"

	"gorm.io/gorm"
)

// Which firmware a phone gets. A phone takes a version from, in order: its
// own setting (a trial on that phone), its profile, its template, or the
// version in use for its model (IsDefault). A version that doesn't fit the
// phone's make and model is passed over, so a profile that mixes phones is
// safe.

// Ready reports whether the file has arrived whole.
func (f *Firmware) Ready() bool { return f.Checksum != "" && f.FilePath != "" }

var notModelChar = regexp.MustCompile(`[^a-z0-9]+`)

func firmwareMake(s string) string {
	s = notModelChar.ReplaceAllString(strings.ToLower(s), "")
	if s == "polycom" {
		return "poly"
	}
	return s
}

// firmwareModel is a model without its make or "SIP-": "Yealink SIP-T46U"
// and "t46u" are the same phone.
func firmwareModel(maker, s string) string {
	s = notModelChar.ReplaceAllString(strings.ToLower(s), "")
	s = strings.TrimPrefix(s, firmwareMake(maker))
	return strings.TrimPrefix(s, "sip")
}

// Models are the models a version is for: a comma-separated list, where
// "x" at the end stands for a digit (GXP21xx).
func (f *Firmware) Models() []string {
	var out []string
	for _, m := range strings.Split(f.Model, ",") {
		if m = strings.TrimSpace(m); m != "" {
			out = append(out, m)
		}
	}
	return out
}

var modelFamily = regexp.MustCompile(`^(.*[0-9])(x+)$`)

func modelFits(pattern, model string) bool {
	if pattern == "" || model == "" {
		return false
	}
	if pattern == model {
		return true
	}
	m := modelFamily.FindStringSubmatch(pattern)
	if m == nil || len(model) < len(pattern) || !strings.HasPrefix(model, m[1]) {
		return false
	}
	for _, c := range model[len(m[1]):len(pattern)] {
		if c < '0' || c > '9' {
			return false
		}
	}
	// What follows may be a letter (GXP2130W), not another digit.
	rest := model[len(pattern):]
	return rest == "" || rest[0] < '0' || rest[0] > '9'
}

// Fits reports whether the version is for this phone.
func (f *Firmware) Fits(maker, model string) bool {
	if firmwareMake(maker) == "" || firmwareMake(maker) != firmwareMake(f.Manufacturer) {
		return false
	}
	for _, m := range f.Models() {
		if modelFits(firmwareModel(maker, m), firmwareModel(maker, model)) {
			return true
		}
	}
	return false
}

// Overlaps reports whether two versions are for some of the same phones.
func (f *Firmware) Overlaps(o *Firmware) bool {
	for _, m := range o.Models() {
		if f.Fits(o.Manufacturer, m) {
			return true
		}
	}
	for _, m := range f.Models() {
		if o.Fits(f.Manufacturer, m) {
			return true
		}
	}
	return false
}

// PhoneModel is a phone's make and model, from its template where the
// phone's own are blank.
func PhoneModel(d *Device, t *DeviceTemplate) (maker, model string) {
	maker, model = d.Manufacturer, d.Model
	if t != nil {
		if maker == "" {
			maker = t.Manufacturer
		}
		if model == "" {
			model = t.Model
		}
	}
	return maker, model
}

// ChooseFirmware picks a phone's version, nil for none. The device needs
// its Profile loaded.
func ChooseFirmware(db *gorm.DB, d *Device, t *DeviceTemplate) *Firmware {
	maker, model := PhoneModel(d, t)
	ids := []*uint{d.FirmwareID}
	if d.Profile != nil {
		ids = append(ids, d.Profile.FirmwareID)
	}
	if t != nil {
		ids = append(ids, t.FirmwareID)
	}
	usable := func(f *Firmware) bool { return f.Enabled && f.Ready() && f.Fits(maker, model) }
	for _, id := range ids {
		var f Firmware
		if id != nil && db.Limit(1).Find(&f, *id).RowsAffected == 1 && usable(&f) {
			return &f
		}
	}
	var inUse []Firmware
	db.Where("is_default = ? AND enabled = ?", true, true).Order("id DESC").Find(&inUse)
	for i := range inUse {
		if usable(&inUse[i]) {
			return &inUse[i]
		}
	}
	return nil
}

// AgentHasVersion reports whether a phone's user agent names the version.
func AgentHasVersion(agent, version string) bool {
	agent, version = strings.ToLower(agent), strings.ToLower(strings.TrimSpace(version))
	if version == "" {
		return false
	}
	part := func(c byte) bool { return c == '.' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' }
	for from := 0; ; {
		i := strings.Index(agent[from:], version)
		if i < 0 {
			return false
		}
		i += from
		end := i + len(version)
		if (i == 0 || !part(agent[i-1]) || agent[i-1] == 'v') && (end == len(agent) || !part(agent[end])) {
			return true
		}
		from = i + 1
	}
}

var firmwareInTemplate = regexp.MustCompile(`\.FirmwareURL\b|\byealink_firmware_url\b|\bgrandstream_firmware_path\b|\bcisco_spa50x_firmware_rule\b|\bsnom_firmware_d\w+`)

// TakesFirmware reports whether phones on this template can be sent a
// version: its text has a place for the file's address.
func (t *DeviceTemplate) TakesFirmware() bool {
	return firmwareInTemplate.MatchString(t.ConfigTemplate)
}

var (
	yealinkFileSetting = regexp.MustCompile(`\byealink_firmware_[a-z]+\d\w*`)
	snomFileSetting    = regexp.MustCompile(`\bsnom_firmware_d\w+`)
)

// SetPhoneURLs tells the phone where to fetch its settings next time and,
// with a version chosen, where its firmware is. base is this server's
// address (https://pbx.example.com); settingsDir is the path its settings
// come from, ending in "/". The makes each want this in their own form. A
// profile that sets one of these itself (config_overrides) keeps it.
func (p *ProvisioningVariables) SetPhoneURLs(d *Device, t *DeviceTemplate, base, settingsDir string, fw *Firmware) {
	own := map[string]interface{}{}
	if d.Profile != nil && d.Profile.ConfigOverrides != "" {
		_ = json.Unmarshal([]byte(d.Profile.ConfigOverrides), &own)
	}
	set := func(key, value string) {
		if _, mine := own[key]; !mine {
			p.Settings[key] = value
		}
	}
	noScheme := base
	if _, rest, ok := strings.Cut(base, "://"); ok {
		noScheme = rest
	}
	secure := !strings.HasPrefix(base, "http://")

	// Settings
	mac := strings.ToLower(NormalizeMAC(d.MAC))
	dir := base + settingsDir
	p.ProvisionURL = dir + mac + "." + map[bool]string{true: "xml", false: "cfg"}[t.ConfigType == "xml"]
	set("yealink_provision_url", p.ProvisionURL)
	set("snom_provision_url", p.ProvisionURL)
	set("cisco_provision_url", p.ProvisionURL)
	set("grandstream_config_server_path", strings.TrimSuffix(noScheme+settingsDir, "/"))
	set("polycom_provision_url", noScheme+settingsDir)
	set("fanvil_provision_url", strings.TrimSuffix(dir, "/"))
	if secure {
		set("grandstream_firmware_upgrade_protocol", "2")
		set("polycom_server_type", "3")
	} else {
		set("grandstream_firmware_upgrade_protocol", "1")
		set("polycom_server_type", "2")
	}

	// Firmware. The defaults name a server that doesn't exist.
	p.FirmwareURL, p.FirmwareVersion = "", ""
	folder, folderNoScheme, file := "", "", ""
	if fw != nil {
		path := "/api/firmware/" + fw.UUID.String()
		folder, folderNoScheme, file = base+path, noScheme+path, fw.FileName
		p.FirmwareURL = folder + "/" + file
		p.FirmwareVersion = strings.Trim(regexp.MustCompile(`[^A-Za-z0-9._-]+`).ReplaceAllString(fw.Version, "_"), "_")
		set("spa_upgrade_enable", "Yes")
	}
	if _, mine := own["yealink_firmware_url"]; !mine {
		set("yealink_firmware_url", folder)
		for _, key := range yealinkFileSetting.FindAllString(t.ConfigTemplate, -1) {
			set(key, file)
		}
	}
	set("grandstream_firmware_path", folderNoScheme)
	set("cisco_spa50x_firmware_rule", p.FirmwareURL)
	if _, mine := own["snom_firmware_url"]; !mine {
		for _, key := range snomFileSetting.FindAllString(t.ConfigTemplate, -1) {
			set(key, p.FirmwareURL)
		}
	}
}
