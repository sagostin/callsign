package esl

import (
	"regexp"
	"strings"

	"callsign/models"

	"github.com/fiorix/go-eventsocket/eventsocket"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// Prompts in the caller's language.
//
// Modules name FreeSWITCH's stock prompts ("ivr/ivr-welcome.wav") and say
// numbers with the English say module ("en number iterated 12"), and know
// nothing of languages. The call's language is worked out once, when the
// call arrives; Execute then picks the file for each prompt and the module
// for each number.

// callLanguage is the pack for a call a module is about to handle: that of
// the extension whose phone it is, of the mailbox someone outside is
// leaving a message in, or else the tenant's.
func callLanguage(db *gorm.DB, info *eventsocket.Event) (tenantID uint, pack string) {
	domain := info.Get("Variable_domain_name")
	var t models.Tenant
	if domain == "" || db.Select("id").Where("domain = ?", domain).First(&t).Error != nil {
		return 0, ""
	}
	ext := models.AuthenticatedExtensionForCall(db, domain, info.Get("Variable_sip_auth_username"), info.Get("Variable_sip_auth_realm"))
	if ext == "" && info.Get("Variable_dialed_domain") == domain {
		ext = info.Get("Variable_dialed_user") // a call we placed to a phone
	}
	if ext == "" && info.Get("Variable_voicemail_action") != "check" {
		ext = info.Get("Variable_voicemail_id")
	}
	return t.ID, models.ExtensionLanguage(db, t.ID, ext)
}

// useLanguage sets the call's language for the rest of the call.
func (c *Call) useLanguage(tenantID uint, pack, prefixNow string) {
	c.tenantID, c.pack = tenantID, pack
	for _, v := range models.LanguageVars(tenantID, pack) {
		if v[0] == "sound_prefix" && v[1] == prefixNow {
			return // the phone's directory entry or the dialplan did it
		}
		if _, err := c.execute("set", v[0]+"="+v[1], true); err != nil {
			return
		}
	}
}

// Language is the sound pack of this call, "" for the server's own.
func (c *Call) Language() string { return c.pack }

// stockPrompt finds stock prompts in an application's arguments: alone, in
// a file_string list, or as a variable's value.
var stockPrompt = regexp.MustCompile(`(^|[\s!=]|file_string://)((?:ascii|currency|conference|digits|directory|ivr|misc|phonetic-ascii|time|voicemail)/[A-Za-z0-9_#*-]+\.wav)`)

// playsPrompts are the applications whose arguments name prompts.
var playsPrompts = map[string]bool{
	"playback": true, "endless_playback": true, "play_and_get_digits": true, "read": true, "bridge": true,
}

func (c *Call) localPrompts(arg string) string {
	if c.tenantID == 0 && c.pack == "" {
		return arg
	}
	return stockPrompt.ReplaceAllStringFunc(arg, func(m string) string {
		p := stockPrompt.FindStringSubmatch(m)
		return p[1] + models.PromptFile(c.tenantID, c.pack, p[2])
	})
}

// sayModules are the say modules to try for a pack: the region's own
// (es_ar), then the language's.
func sayModules(pack string) []string {
	parts := strings.Split(strings.ToLower(pack), "/")
	if len(parts) != 3 {
		return nil
	}
	return []string{parts[0] + "_" + parts[1], parts[0]}
}

func (c *Call) api(cmd string) string {
	if c.ask != nil {
		return c.ask(cmd)
	}
	ev, err := c.Send("api " + cmd)
	if err != nil || ev == nil {
		return ""
	}
	return strings.TrimSpace(ev.Body)
}

// canSay reports whether the switch can speak a language: it needs the
// module and an entry in its languages section. With only the module, "say"
// logs "Can't find language" and plays nothing.
func (c *Call) canSay(lang string) bool {
	return c.api("module_exists mod_say_"+lang) == "true" &&
		strings.HasPrefix(c.api("xml_locate languages language name "+lang), "<language")
}

// sayModule is the say module for the call's language, "" when the switch
// has none it can use.
func (c *Call) sayModule() string {
	c.sayOnce.Do(func() {
		for _, m := range sayModules(c.pack) {
			if m == "en" || c.canSay(m) {
				c.sayAs = m
				return
			}
		}
		log.WithField("language", c.pack).Warn("ESL: FreeSWITCH can't say this language (no module, or no entry in its languages); numbers are read digit by digit and dates in English")
	})
	return c.sayAs
}

// voiceHas reports whether the call's voice has every file the module would
// play. FreeSWITCH skips missing ones, which turns 1245 into 1045 in a voice
// without "two hundred". Modules that can't list their files are trusted.
func (c *Call) voiceHas(module, rest string) bool {
	list, ok := strings.CutPrefix(c.api("say_string "+module+".wav "+module+" "+rest), "file_string://")
	if !ok {
		return true
	}
	for _, f := range strings.Split(list, "!") {
		if strings.HasSuffix(f, ".wav") && !models.PackHasPrompt(c.tenantID, c.pack, f) {
			log.WithFields(log.Fields{"language": c.pack, "file": f}).Info("ESL: voice lacks a sound for a number or date; not using it")
			return false
		}
	}
	return true
}

// say runs "en <type> <method> <text>" in the call's language.
func (c *Call) say(arg string) (*eventsocket.Event, error) {
	rest := strings.TrimPrefix(arg, "en ")
	if m := c.sayModule(); m != "" && c.voiceHas(m, rest) {
		return c.execute("say", m+" "+rest, true)
	}
	f := strings.Fields(rest)
	if len(f) == 3 && f[0] == "number" {
		if files := spelled(f[2]); files != "" {
			if p := "digits/" + f[2] + ".wav"; f[1] == "pronounced" && models.PackHasPrompt(c.tenantID, c.pack, p) {
				files = p
			}
			return c.execute("playback", c.localPrompts(files), true)
		}
	}
	// Dates and money need the language's grammar: say them in English,
	// from the English sounds, rather than half and half.
	c.execute("unset", "sound_prefix_enforced", true)
	ev, err := c.execute("say", arg, true)
	c.execute("set", "sound_prefix_enforced=true", true)
	return ev, err
}

// spelled is the prompt list reading a number digit by digit, "" when it
// has anything but digits.
func spelled(number string) string {
	var parts []string
	for _, r := range number {
		if r < '0' || r > '9' {
			return ""
		}
		parts = append(parts, "digits/"+string(r)+".wav")
	}
	if len(parts) == 0 {
		return ""
	}
	return "file_string://" + strings.Join(parts, "!")
}
