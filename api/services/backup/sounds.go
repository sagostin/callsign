package backup

import (
	"regexp"
	"strconv"

	"callsign/models"
)

// A prompt can be a row of the recordings table, stored as
// "recording:<id>" (models.AudioRefRecording). Import moves those to the
// new ids. Only the fields models.ResolveIVRAudio reads are looked at:
// the same text anywhere else is just text.

// soundColumns are the columns that hold a sound. A call request holds
// one too, but isn't exported.
var soundColumns = map[string][]string{
	"broadcast_campaigns": {"play"},
	"ivr_menus":           {"greet_long", "greet_short", "invalid_sound", "exit_sound", "transfer_sound"},
	"wakeup_calls":        {"prompt"},
}

// flowNodeSounds are the config keys that hold a sound, by node type.
var flowNodeSounds = map[string][]string{
	models.IVRNodeGather:    {"audioFile", "retryAudioFile", "invalidSound", "timeoutSound"},
	models.IVRNodeSpeech:    {"audioFile"},
	models.IVRNodePlayAudio: {"audioFile"},
}

var recordingRef = regexp.MustCompile(`^` + models.AudioRefRecording + `([0-9]+)$`)

// renumberSounds moves a row's recordings to their new ids. A reference to
// a recording that isn't in the export is emptied and reported to cleared:
// it played nothing, and kept as it is it would play whichever recording
// gets that id here, now or later.
func renumberSounds(t string, r map[string]interface{}, recordings map[uint64]uint64, cleared func(col string)) {
	one := func(m map[string]interface{}, key, col string) bool {
		str, _ := m[key].(string)
		ref := recordingRef.FindStringSubmatch(str)
		if ref == nil {
			return false
		}
		old, _ := strconv.ParseUint(ref[1], 10, 64) // too big a number is no recording's either
		if id := recordings[old]; id != 0 {
			m[key] = models.AudioRefRecording + strconv.FormatUint(id, 10)
		} else {
			m[key] = ""
			cleared(col)
		}
		return true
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
		}
		return changed
	})
}
