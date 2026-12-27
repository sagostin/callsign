package models

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gorm.io/gorm"
)

// PromptsRoot is where sound packs are: <language>/<region>/<voice>, each
// with FreeSWITCH's folders of prompts (digits, ivr, voicemail…), themselves
// split by sample rate. A tenant's own sounds are laid out the same way
// under tenants/<id>. A var so tests can point it elsewhere.
var PromptsRoot = SoundsRoot

const (
	// EnglishPack is the pack FreeSWITCH plays when a call has no language
	// (sound_prefix in vars.xml), and the one missing prompts come from.
	EnglishPack = "en/us/callie"
	// LanguageAuto is the server's own language: nothing is set on calls.
	LanguageAuto = "auto"
)

var (
	packPath      = regexp.MustCompile(`^[a-z]{2,3}/[A-Za-z]{2,4}/[A-Za-z0-9_-]+$`)
	languageValue = regexp.MustCompile(`^(auto|[a-z]{2,3}/[A-Za-z]{2,4}/[A-Za-z0-9_-]+)$`)

	languageNames = map[string]string{
		"da": "Danish", "de": "German", "el": "Greek", "en": "English", "es": "Spanish", "fa": "Persian",
		"fr": "French", "he": "Hebrew", "hr": "Croatian", "hu": "Hungarian", "it": "Italian", "ja": "Japanese",
		"nl": "Dutch", "pl": "Polish", "pt": "Portuguese", "ru": "Russian", "sv": "Swedish", "th": "Thai", "zh": "Chinese",
	}
	regionNames = map[string]string{
		"ar": "Argentina", "au": "Australia", "br": "Brazil", "ca": "Canada", "ch": "Switzerland", "cn": "China",
		"de": "Germany", "es": "Spain", "fr": "France", "gb": "United Kingdom", "hk": "Hong Kong", "it": "Italy",
		"mx": "Mexico", "nl": "Netherlands", "pl": "Poland", "pt": "Portugal", "ru": "Russia", "se": "Sweden", "us": "United States",
	}
)

// SoundPack is one installed voice.
type SoundPack struct {
	Path string // fr/ca/june
	Own  bool   // a tenant's own, not the server's
}

// Label names a pack for people: "French (Canada), June".
func (p SoundPack) Label() string {
	parts := strings.Split(p.Path, "/")
	lang, region := languageNames[parts[0]], regionNames[strings.ToLower(parts[1])]
	if lang == "" {
		lang = parts[0]
	}
	if region == "" {
		region = strings.ToUpper(parts[1])
	}
	l := fmt.Sprintf("%s (%s), %s", lang, region, strings.ToUpper(parts[2][:1])+parts[2][1:])
	if p.Own {
		l += ": your sounds"
	}
	return l
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// scanPacks finds the packs under root. A folder counts once it has digits
// and either menu or voicemail prompts, so a tenant replacing a few prompts
// of a language doesn't add one.
func scanPacks(root string, own bool) []SoundPack {
	dirs, _ := filepath.Glob(filepath.Join(root, "*", "*", "*"))
	var out []SoundPack
	for _, d := range dirs {
		rel, err := filepath.Rel(root, d)
		if err != nil || !packPath.MatchString(filepath.ToSlash(rel)) {
			continue
		}
		if isDir(filepath.Join(d, "digits")) && (isDir(filepath.Join(d, "ivr")) || isDir(filepath.Join(d, "voicemail"))) {
			out = append(out, SoundPack{Path: filepath.ToSlash(rel), Own: own})
		}
	}
	return out
}

func tenantSounds(tenantID uint) string {
	return filepath.Join(PromptsRoot, "tenants", fmt.Sprint(tenantID))
}

// SoundPacks are the packs a tenant can use: the server's and, for a
// tenant (tenantID not 0), those it uploaded itself.
func SoundPacks(tenantID uint) []SoundPack {
	out := scanPacks(PromptsRoot, false)
	have := map[string]bool{}
	for _, p := range out {
		have[p.Path] = true
	}
	if tenantID != 0 {
		for _, p := range scanPacks(tenantSounds(tenantID), true) {
			if !have[p.Path] {
				out = append(out, p)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Label() < out[j].Label() })
	return out
}

// LanguageOptions are what can be picked as a language.
func LanguageOptions(tenantID uint) []SettingOption {
	out := []SettingOption{{LanguageAuto, "The server's own"}}
	for _, p := range SoundPacks(tenantID) {
		out = append(out, SettingOption{p.Path, p.Label()})
	}
	return out
}

func languageAvailable(v string, tenantID uint) bool {
	for _, o := range LanguageOptions(tenantID) {
		if o.Value == v {
			return true
		}
	}
	return false
}

// Language is the sound pack an extension hears, or with ext nil the
// tenant's callers: "" for the server's own. An extension whose pack was
// removed gets the tenant's.
func Language(db *gorm.DB, tenantID uint, ext *Extension) string {
	l := tenantLayers(db, tenantID)
	if ext != nil {
		l = l.WithExtension(ExtensionOverrides(ext))
	}
	v := settingString(l, SettingsCallHandling, SetCHLanguage)
	if v == LanguageAuto || v == "" {
		return ""
	}
	if !languageAvailable(v, tenantID) {
		if ext != nil {
			return Language(db, tenantID, nil)
		}
		return ""
	}
	return v
}

// ExtensionLanguage is Language for an extension by its number; one that
// doesn't exist gets the tenant's.
func ExtensionLanguage(db *gorm.DB, tenantID uint, number string) string {
	if number != "" {
		var e Extension
		if db.Where("tenant_id = ? AND extension = ?", tenantID, number).First(&e).Error == nil {
			return Language(db, tenantID, &e)
		}
	}
	return Language(db, tenantID, nil)
}

// PackDir is the folder a pack's sounds are in: the server's, else the
// tenant's own.
func PackDir(tenantID uint, pack string) string {
	if d := filepath.Join(PromptsRoot, pack); isDir(d) {
		return d
	}
	return filepath.Join(tenantSounds(tenantID), pack)
}

// LanguageVars are the channel variables that make FreeSWITCH play a pack.
// Without sound_prefix_enforced, spoken numbers and dates still come from
// the English pack.
func LanguageVars(tenantID uint, pack string) [][2]string {
	if pack == "" {
		return nil
	}
	return [][2]string{{"sound_prefix", PackDir(tenantID, pack)}, {"sound_prefix_enforced", "true"}}
}

// hasPrompt reports whether base has the prompt, directly or for any sample
// rate (ivr/8000/x.wav for ivr/x.wav): FreeSWITCH finds the rate itself.
func hasPrompt(base, prompt string) bool {
	if st, err := os.Stat(filepath.Join(base, prompt)); err == nil && !st.IsDir() {
		return true
	}
	dir, file := filepath.Split(prompt)
	for _, rate := range []string{"8000", "16000", "32000", "48000"} {
		if st, err := os.Stat(filepath.Join(base, dir, rate, file)); err == nil && !st.IsDir() {
			return true
		}
	}
	return false
}

// PackHasPrompt reports whether the pack itself, or the tenant's own
// version of it, has a prompt.
func PackHasPrompt(tenantID uint, pack, prompt string) bool {
	return hasPrompt(filepath.Join(PromptsRoot, pack), prompt) ||
		tenantID != 0 && hasPrompt(filepath.Join(tenantSounds(tenantID), pack), prompt)
}

// PromptFile is what to play for a stock prompt (ivr/ivr-welcome.wav): the
// tenant's own version, else the pack's, else the English one. It returns
// prompt itself when the call's own sound folder is right.
func PromptFile(tenantID uint, pack, prompt string) string {
	lang := pack
	if lang == "" {
		lang = EnglishPack
	}
	if tenantID != 0 {
		if own := filepath.Join(tenantSounds(tenantID), lang); hasPrompt(own, prompt) {
			return filepath.Join(own, prompt)
		}
	}
	if pack == "" || hasPrompt(filepath.Join(PromptsRoot, pack), prompt) {
		return prompt
	}
	if english := filepath.Join(PromptsRoot, EnglishPack); hasPrompt(english, prompt) {
		return filepath.Join(english, prompt)
	}
	return prompt
}
