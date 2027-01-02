package backup

import (
	"regexp"
	"strconv"

	"callsign/models"
)

// A prompt can be a row of the recordings table, stored as
// "recording:<id>" (models.AudioRefRecording), or a phrase, "phrase:<id>",
// and the voice that reads text a speech provider's, "profile:<id>|<voice>".
// Import moves those to the new ids. Only the fields models.ResolveIVRAudio reads are looked at:
// the same text anywhere else is just text.

// soundColumns are the columns that hold a sound. A call request holds
// one too, but isn't exported.
var soundColumns = map[string][]string{
	"broadcast_campaigns": {"play"},
	"ivr_menus":           {"greet_long", "greet_short", "invalid_sound", "exit_sound", "transfer_sound"},
	"queues":              {"join_sound"},
	"wakeup_calls":        {"prompt"},
}

// flowNodeSounds are the config keys that hold a sound, by node type.
var flowNodeSounds = map[string][]string{
	models.IVRNodeGather:    {"audioFile", "retryAudioFile", "invalidSound", "timeoutSound"},
	models.IVRNodeSpeech:    {"audioFile"},
	models.IVRNodePlayAudio: {"audioFile"},
}

// flowNodeVoices are the config keys that hold a voice, by node type.
var flowNodeVoices = map[string]string{
	models.IVRNodeGather:  "ttsVoice",
	models.IVRNodeSpeech:  "ttsVoice",
	models.IVRNodePlayTTS: "voice",
}

var (
	// A setting's value is JSON, so its voice is in quotes.
	soundRef = regexp.MustCompile(`^(recording|phrase):([0-9]+)$`)
	voiceRef = regexp.MustCompile(`^("?)profile:([0-9]+)(\|.*)$`)
)

// soundTables hold what soundRef names.
var soundTables = map[string]string{"recording": "recordings", "phrase": "audio_phrases"}

// renumberSounds moves a row's recordings, phrases and voices to their new ids. A reference to
// a recording that isn't in the export is emptied and reported to cleared:
// it played nothing, and kept as it is it would play whichever recording
// gets that id here, now or later.
func renumberSounds(t string, r map[string]interface{}, ids map[string]map[uint64]uint64, cleared func(col string)) {
	one := func(m map[string]interface{}, key, col string) bool {
		str, _ := m[key].(string)
		ref := soundRef.FindStringSubmatch(str)
		if ref == nil {
			return false
		}
		old, _ := strconv.ParseUint(ref[2], 10, 64) // too big a number is no recording's either
		if id := ids[soundTables[ref[1]]][old]; id != 0 {
			m[key] = ref[1] + ":" + strconv.FormatUint(id, 10)
		} else {
			m[key] = ""
			cleared(col)
		}
		return true
	}

	// A provider that isn't the tenant's own has another id here: the
	// tenant's voice, or the built-in one, reads instead.
	voice := func(m map[string]interface{}, key, col string) bool {
		str, _ := m[key].(string)
		ref := voiceRef.FindStringSubmatch(str)
		if ref == nil {
			return false
		}
		old, _ := strconv.ParseUint(ref[2], 10, 64)
		if id := ids["speech_profiles"][old]; id != 0 {
			m[key] = ref[1] + "profile:" + strconv.FormatUint(id, 10) + ref[3]
		} else {
			m[key] = ref[1] + ref[1]
			cleared(col)
		}
		return true
	}
	if t == "setting_values" && r["key"] == models.SetCHSpokenVoice {
		voice(r, "value", "value")
	}
	if t == "audio_phrases" {
		editJSON(r, "pieces", func(v interface{}) bool {
			changed := false
			for _, p := range objects(v) {
				changed = one(p, "sound", "pieces") || changed
				changed = voice(p, "voice", "pieces") || changed
			}
			return changed
		})
	}

	if t == "queues" {
		editJSON(r, "survey_questions", func(v interface{}) bool {
			changed := false
			for _, q := range objects(v) {
				changed = one(q, "sound", "survey_questions") || changed
			}
			return changed
		})
	}

	for _, c := range soundColumns[t] {
		one(r, c, c)
	}
	// The key list of a menu that isn't a flow yet.
	if t == "ivr_menu_options" && r["action"] == models.IVRActionPlayback {
		one(r, "action_param", "action_param")
	}
	if t != "ivr_menus" {
		return
	}
	editJSON(r, "flow_data", func(v interface{}) bool {
		flow, _ := v.(map[string]interface{})
		changed := false
		for _, n := range objects(flow["nodes"]) {
			config, _ := n["config"].(map[string]interface{})
			kind, _ := n["type"].(string)
			for _, key := range flowNodeSounds[kind] {
				changed = one(config, key, "flow_data") || changed
			}
			if key := flowNodeVoices[kind]; key != "" {
				changed = voice(config, key, "flow_data") || changed
			}
		}
		return changed
	})
}
