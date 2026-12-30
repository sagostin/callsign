package esl

import (
	"errors"
	"strings"
	"testing"

	"callsign/models"
)

func TestMoveLeg(t *testing.T) {
	asked := ""
	perms := func(ext string) models.EffectivePermissions {
		asked = ext
		return models.EffectivePermissions{TollAllow: "local"}
	}
	// Talking to 1001: 1001's permissions, and 1001's leg ends.
	f := &fakeAPI{answers: map[string]string{
		"uuid_dump them": `{"Unique-ID":"them","variable_bridge_uuid":"mine"}`,
		"uuid_dump mine": `{"Unique-ID":"mine","variable_user_name":"1001","variable_sip_from_user":"1001"}`,
		"uuid_getvar":    "them",
	}}
	if err := MoveLeg(nil, f, 1, "them", "+15551234", "pbx.test", perms); err != nil || asked != "1001" {
		t.Fatalf("%v, asked %q", err, asked)
	}
	sent := strings.Join(f.sent, "\n")
	for _, want := range []string{"uuid_setvar them toll_allow local", "uuid_transfer them +15551234 XML pbx.test", "uuid_kill mine NORMAL_CLEARING"} {
		if !strings.Contains(sent, want) {
			t.Errorf("missing %q in\n%s", want, sent)
		}
	}
	f = &fakeAPI{answers: map[string]string{"uuid_dump": "-ERR No such channel!"}}
	if err := MoveLeg(nil, f, 1, "them", "6000", "pbx.test", perms); !errors.Is(err, ErrLegGone) {
		t.Errorf("gone: %v", err)
	}
	f = &fakeAPI{}
	if err := MoveLeg(nil, f, 1, "them", "6000 XML other.test", "pbx.test", perms); !errors.Is(err, ErrBadTransferDest) || len(f.sent) != 0 {
		t.Errorf("two words: %v, sent %v", err, f.sent)
	}
}

func TestListenCommand(t *testing.T) {
	for mode, want := range map[string]string{
		ListenOnly:    "eavesdrop_enable_dtmf=false}user/1001@pbx.test &eavesdrop(leg)",
		ListenWhisper: "eavesdrop_whisper_bleg=true}user/1001@pbx.test &eavesdrop(leg)",
		ListenBarge:   "&three_way(leg)",
	} {
		got := ListenCommand("id", mode, "leg", "1001", "1002", "A'}, x=1 {B", "pbx.test")
		if !strings.HasSuffix(got, want) || !strings.Contains(got, "origination_caller_id_name='A x=1 B',") {
			t.Errorf("%s: %s", mode, got)
		}
		if mode != ListenWhisper && strings.Contains(got, "whisper") {
			t.Errorf("%s can be heard: %s", mode, got)
		}
	}
}
