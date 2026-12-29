package esl

import (
	"errors"
	"strings"
	"testing"

	"callsign/models"
)

// fakeAPI answers commands by prefix and keeps what it was sent.
type fakeAPI struct {
	answers map[string]string
	sent    []string
}

func (f *fakeAPI) API(cmd string) (string, error) {
	f.sent = append(f.sent, cmd)
	for p, a := range f.answers {
		if strings.HasPrefix(cmd, p) {
			return a, nil
		}
	}
	return "+OK", nil
}

func TestTransferOther(t *testing.T) {
	f := &fakeAPI{answers: map[string]string{"uuid_getvar me bridge_uuid": "them\n"}}
	if err := TransferOther(f, "me", "1003", "pbx.test", models.EffectivePermissions{TollAllow: "local", Tags: []string{"sales"}, Location: 4}, "1001"); err != nil {
		t.Fatal(err)
	}
	expect(t, f.sent, []string{
		"uuid_getvar me bridge_uuid",
		"uuid_setvar them toll_allow local",
		"uuid_setvar them callsign_tags sales",
		"uuid_setvar them callsign_location 4",
		"uuid_setvar them sip_h_Referred-By <sip:1001@pbx.test>",
		"uuid_setvar me transfer_destination blind:1003",
		"uuid_transfer them 1003 XML pbx.test",
		"uuid_kill me NORMAL_CLEARING",
	})

	// Refused: the call stays as it was, and no transfer is reported.
	f = &fakeAPI{answers: map[string]string{"uuid_getvar": "them", "uuid_transfer": "-ERR No such channel!\n"}}
	if err := TransferOther(f, "me", "1003", "pbx.test", models.EffectivePermissions{}, ""); err == nil {
		t.Fatal("no error")
	}
	if last := f.sent[len(f.sent)-1]; last != "uuid_setvar me transfer_destination" {
		t.Errorf("last command: %s", last)
	}

	for _, peer := range []string{"_undef_", "", "-ERR No such channel!"} {
		f = &fakeAPI{answers: map[string]string{"uuid_getvar": peer}}
		if err := TransferOther(f, "me", "1003", "pbx.test", models.EffectivePermissions{}, ""); !errors.Is(err, ErrNoOtherParty) || len(f.sent) != 1 {
			t.Errorf("peer %q: %v, sent %v", peer, err, f.sent)
		}
	}
	for _, dest := range []string{"", "1003 XML other.test", "1003\nhupall"} {
		f = &fakeAPI{}
		if err := TransferOther(f, "me", dest, "pbx.test", models.EffectivePermissions{}, ""); !errors.Is(err, ErrBadTransferDest) || len(f.sent) != 0 {
			t.Errorf("dest %q: %v, sent %v", dest, err, f.sent)
		}
	}
}

func TestExtensionLeg(t *testing.T) {
	rows := `{"rows":[
	 {"uuid":"old","name":"sofia/internal/1001@x","callstate":"HELD","presence_id":"1001@pbx.test","created_epoch":"100"},
	 {"uuid":"new","name":"sofia/internal/1001@x","callstate":"ACTIVE","presence_id":"1001@pbx.test","created_epoch":"200"},
	 {"uuid":"ringing","name":"sofia/internal/1001@x","callstate":"RINGING","presence_id":"1001@pbx.test","created_epoch":"300"},
	 {"uuid":"loop","name":"loopback/1003-a","callstate":"ACTIVE","presence_id":"1001@pbx.test","created_epoch":"400"},
	 {"uuid":"other","name":"sofia/internal/1001@y","callstate":"ACTIVE","presence_id":"1001@other.test","created_epoch":"500"},
	 {"uuid":"r2","name":"sofia/internal/1002@x","callstate":"RINGING","presence_id":"1002@pbx.test","created_epoch":"100"},
	 {"uuid":"web","name":"sofia/internal/web_1001_ab12","callstate":"ACTIVE","presence_id":"web_1001_ab12@pbx.test","created_epoch":"600"},
	 {"uuid":"app","name":"sofia/internal/app_10010_ab12","callstate":"ACTIVE","presence_id":"app_10010_ab12@pbx.test","created_epoch":"700"},
	 {"uuid":"web2","name":"sofia/internal/web_1001_ab12","callstate":"ACTIVE","presence_id":"web_1001_ab12@other.test","created_epoch":"800"},
	 {"uuid":"gone","name":"sofia/internal/1003@x","callstate":"HANGUP","presence_id":"1003@pbx.test","created_epoch":"100"}]}`
	for ext, want := range map[string]string{"1001": "new ACTIVE", "1002": "r2 RINGING", "1003": " ", "": " "} {
		leg, state := ExtensionLeg(rows, ext, "pbx.test")
		if got := leg + " " + state; got != want {
			t.Errorf("%s: %q, want %q", ext, got, want)
		}
	}
	if got := strings.Join(ExtensionLegs(rows, "1001", "pbx.test"), " "); got != "web new old" {
		t.Errorf("with its browser: %q", got)
	}
}
