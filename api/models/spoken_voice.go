package models

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"gorm.io/gorm"
)

// The voice that reads text to callers: menus, phone codes, reminder calls
// and broadcasts. A voice is written "flite|slt" (one of FreeSWITCH's own)
// or "profile:3|alloy" (a speech provider profile that speaks, and one of
// its voices; "profile:3|" is the profile's usual one). A tenant has one,
// and a menu step can have another.

// BuiltinVoice is the voice used without any setting, and when a provider
// can't be asked.
const BuiltinVoice = "flite|kal"

// BuiltinVoices are FreeSWITCH's own voices.
var BuiltinVoices = []SettingOption{
	{"flite|slt", "Built-in: woman, American"},
	{"flite|rms", "Built-in: man, American"},
	{"flite|awb", "Built-in: man, Scottish"},
	{BuiltinVoice, "Built-in: man, robotic"},
}

var spokenVoiceValue = regexp.MustCompile(`^(flite\|(kal|kal16|slt|rms|awb)|profile:[1-9][0-9]{0,8}\|[\w .:/@+-]{0,120})$`)

// SplitVoice splits a voice into its speech profile (0: built in) and the
// name of the voice there. ok is false for anything else.
func SplitVoice(v string) (profile uint, name string, ok bool) {
	if !spokenVoiceValue.MatchString(v) {
		return 0, "", false
	}
	who, name, _ := strings.Cut(v, "|")
	if id, isProfile := strings.CutPrefix(who, "profile:"); isProfile {
		n, _ := strconv.ParseUint(id, 10, 32)
		return uint(n), name, true
	}
	return 0, name, true
}

// SpokenVoice is the tenant's voice.
func SpokenVoice(db *gorm.DB, tenantID uint) string {
	if db == nil {
		return BuiltinVoice
	}
	if v := settingString(tenantLayers(db, tenantID), SettingsCallHandling, SetCHSpokenVoice); v != "" {
		return v
	}
	return BuiltinVoice
}

// StepVoice is a menu step's voice, "" for the tenant's. Steps saved before
// there was a tenant's voice say "kal", which nobody had to pick.
func StepVoice(v string) string {
	switch v {
	case "", "default", "kal":
		return ""
	}
	if IVRFliteVoices[v] {
		return "flite|" + v
	}
	return v
}

// checkStepVoice is whether a menu step may be saved with a voice.
func checkStepVoice(db *gorm.DB, tenantID uint, v string) error {
	if v = StepVoice(v); v == "" {
		return nil
	}
	id, _, ok := SplitVoice(v)
	if !ok {
		return fmt.Errorf("unknown voice %q", v)
	}
	if id == 0 || db == nil {
		return nil
	}
	var n int64
	db.Model(&SpeechProfile{}).Where("id = ? AND enabled = ? AND speaks = ? AND (tenant_id IS NULL OR tenant_id = ?)", id, true, true, tenantID).Count(&n)
	if n == 0 {
		return errors.New("its voice isn't available any more: choose another")
	}
	return nil
}

// SpokenText is something a menu says, and in which voice ("" = the
// tenant's).
type SpokenText struct{ Voice, Text string }

// IVRSpokenTexts are what a menu's steps always say the same way: text
// that's filled in during the call isn't among them.
func IVRSpokenTexts(f *IVRFlowData) []SpokenText {
	var out []SpokenText
	for _, n := range f.Nodes {
		text, voice := "", "ttsVoice"
		switch n.Type {
		case IVRNodeGather, IVRNodeSpeech:
			if IVRConfigString(n.Config, "promptType") != "audio" {
				text = IVRConfigString(n.Config, "ttsText")
			}
		case IVRNodePlayTTS:
			text, voice = IVRConfigString(n.Config, "text"), "voice"
		}
		if strings.TrimSpace(text) != "" && !strings.Contains(text, "${") {
			out = append(out, SpokenText{StepVoice(IVRConfigString(n.Config, voice)), text})
		}
	}
	return out
}
