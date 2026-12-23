package models

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestChoiceSetting(t *testing.T) {
	d, ok := LookupSetting(ModuleTranscription, SetTRVoicemailMode)
	if !ok || d.Type != SettingChoice || d.Default != TranscribeAutomatic {
		t.Fatalf("definition: %+v", d)
	}
	for _, v := range []string{TranscribeOff, TranscribeOnDemand, TranscribeAutomatic} {
		raw, _ := json.Marshal(v)
		if got, err := d.Normalize(raw); err != nil || got != v {
			t.Errorf("%s: %v %v", v, got, err)
		}
	}
	for _, raw := range []string{`"sometimes"`, `1`, `true`, `null`} {
		if _, err := d.Normalize(json.RawMessage(raw)); err == nil || !strings.Contains(err.Error(), "When someone asks") {
			t.Errorf("%s: %v", raw, err)
		}
	}
	// A stored value that no longer fits gives the default.
	if v, ok := d.decode(`"never"`); ok || v != TranscribeAutomatic {
		t.Errorf("decode: %v %v", v, ok)
	}
}
