package voicemail

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"callsign/models"
	"callsign/services/esl"
	"callsign/services/esl/esltest"

	"github.com/fiorix/go-eventsocket/eventsocket"
	"gorm.io/gorm"
)

type bench struct {
	t   *testing.T
	db  *gorm.DB
	svc *Service
	box models.VoicemailBox
}

func newBench(t *testing.T) *bench {
	old := esl.VoicemailRoot
	esl.VoicemailRoot = t.TempDir()
	t.Cleanup(func() { esl.VoicemailRoot = old })
	db := esltest.DB(t, &models.AIJob{}, &models.TranscriptSummary{}, &models.VoicemailEmail{}, &models.OnCallList{}, &models.OnCallAlert{}, &models.Connector{})
	off := false
	b := &bench{t: t, db: db, svc: New(), box: models.VoicemailBox{TenantID: 1, Extension: "1001", Password: "2468", Enabled: true, EmailNotify: &off}}
	esltest.Create(t, db, &b.box, &models.VoicemailBox{TenantID: 1, Extension: "1002", Enabled: true, EmailNotify: &off})
	if err := b.svc.Init(esl.NewManager(nil, db)); err != nil {
		t.Fatal(err)
	}
	return b
}

// message leaves one in the box, with its file.
func (b *bench) message(from string) models.VoicemailMessage {
	b.t.Helper()
	path := filepath.Join(esl.MailboxDir("a.test", "1001"), "msg_"+from+".wav")
	os.MkdirAll(filepath.Dir(path), 0755)
	if err := os.WriteFile(path, []byte("sound"), 0644); err != nil {
		b.t.Fatal(err)
	}
	m := models.VoicemailMessage{BoxID: b.box.ID, TenantID: 1, CallerIDNumber: from, Duration: 5, FilePath: path, IsNew: true}
	esltest.Create(b.t, b.db, &m)
	return m
}

func (b *bench) check(vc esl.VoicemailCall, keys ...string) []string {
	b.t.Helper()
	vc.UUID, vc.Domain = "call-1", "a.test"
	// One variable for the PIN and one for the menus; each reads its own.
	digits := esltest.Keys("digits", keys...)
	return esltest.Call(b.t, nil, func(app, arg string) esltest.Vars {
		v := digits(app, arg)
		if k, ok := v["Variable_digits"]; ok {
			v["Variable_menu_key"] = k
		}
		return v
	}, func(c *esl.Call, _ *eventsocket.Event) { b.svc.Check(c, vc) })
}

func (b *bench) messages(ext string) []models.VoicemailMessage {
	b.t.Helper()
	var out []models.VoicemailMessage
	if err := b.db.Joins("JOIN voicemail_boxes ON voicemail_boxes.id = voicemail_messages.box_id").
		Where("voicemail_boxes.extension = ?", ext).Find(&out).Error; err != nil {
		b.t.Fatal(err)
	}
	return out
}

const mainMenu = "voicemail/vm-you_have.wav"

func TestLeaveAMessage(t *testing.T) {
	b := newBench(t)
	record := func(secs string) esltest.Phone {
		return func(app, _ string) esltest.Vars {
			if app == "record" {
				return esltest.Vars{"Variable_record_seconds": secs}
			}
			return nil
		}
	}
	deposit := func(to string, phone esltest.Phone) []string {
		return esltest.Call(t, esltest.Vars{"Caller-Destination-Number": "vmdeposit-" + to}, phone, b.svc.Handle)
	}

	apps := deposit("1001", record("12"))
	got := b.messages("1001")
	if len(got) != 1 || got[0].Duration != 12 || got[0].CallerIDNumber != "+14155550100" || !got[0].IsNew {
		t.Fatalf("messages: %+v", got)
	}
	if !esltest.Has(apps, "say en number iterated 1001") || !esltest.Has(apps, "vm-goodbye") {
		t.Errorf("the caller heard %q", apps)
	}
	// The tone the instructions promise, right before recording.
	if !strings.Contains(strings.Join(apps, "\n"), "vm-record_message.wav\nplayback tone_stream://") {
		t.Errorf("no tone: %q", apps)
	}
	var box models.VoicemailBox
	b.db.First(&box, b.box.ID)
	if box.NewMessages != 1 {
		t.Errorf("the lamp's count is %d", box.NewMessages)
	}

	// Hanging up at the beep leaves nothing.
	deposit("1001", record("0"))
	if n := len(b.messages("1001")); n != 1 {
		t.Errorf("an empty recording was kept: %d messages", n)
	}

	// A full mailbox says so and takes nothing.
	one := 1
	b.db.Model(&b.box).Update("max_messages", &one)
	if apps = deposit("1001", record("12")); !esltest.Has(apps, "vm-mailbox_full") || esltest.Has(apps, "record ") {
		t.Errorf("full mailbox: %q", apps)
	}

	if apps = deposit("1999", nil); !esltest.Has(apps, "vm-not_available") || esltest.Has(apps, "record ") {
		t.Errorf("no such mailbox: %q", apps)
	}
}

func TestWhoMayOpenAMailbox(t *testing.T) {
	b := newBench(t)
	b.message("201")
	for _, c := range []struct {
		name  string
		call  esl.VoicemailCall
		keys  []string
		opens bool
	}{
		{"right PIN", esl.VoicemailCall{Mailbox: "1001", AuthExtension: "1001"}, []string{"2468"}, true},
		{"right at the third try", esl.VoicemailCall{Mailbox: "1001"}, []string{"1", "", "2468"}, true},
		{"three wrong PINs", esl.VoicemailCall{Mailbox: "1001", AuthExtension: "1001"}, []string{"1", "2", "3", "2468"}, false},
		{"asked which mailbox", esl.VoicemailCall{}, []string{"1001", "2468"}, true},
		// A mailbox without a PIN opens from its own phone and no other. The
		// caller's number proves nothing.
		{"no PIN, own phone", esl.VoicemailCall{Mailbox: "1002", AuthExtension: "1002"}, nil, true},
		{"no PIN, another's phone", esl.VoicemailCall{Mailbox: "1002", AuthExtension: "1001", CallerID: "1002"}, nil, false},
		{"no PIN, not signed in", esl.VoicemailCall{Mailbox: "1002", CallerID: "1002"}, nil, false},
		// Skipping the PIN takes the code's setting and the mailbox's.
		{"the code skips the PIN, the mailbox doesn't", esl.VoicemailCall{Mailbox: "1001", AuthExtension: "1001", SkipPINForOwn: true}, []string{"1", "2", "3"}, false},
	} {
		if apps := b.check(c.call, c.keys...); esltest.Has(apps, mainMenu) != c.opens {
			t.Errorf("%s: %q", c.name, apps)
		}
	}
	skip := models.PinFromOwnSkip
	b.db.Model(&b.box).Update("pin_from_own_endpoint", &skip)
	if apps := b.check(esl.VoicemailCall{Mailbox: "1001", AuthExtension: "1001", SkipPINForOwn: true}); !esltest.Has(apps, mainMenu) {
		t.Errorf("both skip the PIN: %q", apps)
	}
	if apps := b.check(esl.VoicemailCall{Mailbox: "1001", AuthExtension: "1002", SkipPINForOwn: true}, "1", "2", "3"); esltest.Has(apps, mainMenu) {
		t.Errorf("another's phone got in without the PIN: %q", apps)
	}
}

func TestListenSaveDeleteAndForward(t *testing.T) {
	b := newBench(t)
	first, second, third := b.message("201"), b.message("202"), b.message("203")
	own := esl.VoicemailCall{Mailbox: "1001", AuthExtension: "1001"}

	// New messages: save the first, delete the second, forward the third.
	apps := b.check(own, "2468", "1", "2", "7", "8", "1002", "*")
	for _, m := range []models.VoicemailMessage{first, second, third} {
		if !esltest.Has(apps, "playback "+m.FilePath) {
			t.Errorf("message from %s wasn't played", m.CallerIDNumber)
		}
	}
	if got := b.messages("1001"); len(got) != 2 || got[0].IsNew || got[0].ID != first.ID {
		t.Errorf("left in the mailbox: %+v", got)
	}
	if _, err := os.Stat(second.FilePath); !os.IsNotExist(err) {
		t.Error("the deleted message's recording is still there")
	}
	got := b.messages("1002")
	if len(got) != 1 || got[0].CallerIDNumber != "203" || !got[0].IsNew {
		t.Fatalf("forwarded: %+v", got)
	}

	// The copy shares the recording, so deleting the original leaves it.
	b.check(own, "2468", "1", "7", "*")
	if _, err := os.Stat(third.FilePath); err != nil {
		t.Errorf("the forwarded copy lost its recording: %v", err)
	}

	// Calling back leaves the mailbox for the dialplan.
	if apps = b.check(own, "2468", "2", "9"); !strings.HasPrefix(apps[len(apps)-1], "transfer 201 XML a.test") {
		t.Errorf("call back: %q", apps[len(apps)-1])
	}
}

// What callers hear makes whole sentences: several stock prompts are only
// part of one.
func TestPromptsAreFinished(t *testing.T) {
	b := newBench(t)
	b.message("+12505550123")
	b.message("anonymous")
	own := esl.VoicemailCall{Mailbox: "1001", AuthExtension: "1001"}

	apps := b.check(esl.VoicemailCall{}, "1001", "2468", "*")
	for _, want := range []string{promptEnterID, promptEnterPIN} {
		if !strings.Contains(want, "digits/pound.wav") || !esltest.Has(apps, want) {
			t.Errorf("%s: %q", want, apps)
		}
	}
	// "+" would silence the number, and nobody is no caller.
	apps = b.check(own, "2468", "1", "#", "#", "*")
	from := 0
	for i, a := range apps {
		if a == "playback voicemail/vm-from.wav" {
			if from++; apps[i+1] != "say en number iterated 12505550123" {
				t.Errorf("message from: %q", apps[i+1])
			}
		}
	}
	if from != 1 {
		t.Errorf("%d messages said who they're from", from)
	}

	// A mailbox that isn't there takes no copy, and the caller is told.
	apps = b.check(own, "2468", "2", "8", "1999", "8", "1002", "*")
	if !esltest.Has(apps, "vm-that_was_an_invalid_ext") || len(b.messages("1002")) != 1 {
		t.Errorf("forwarding: %q", apps)
	}
	// Nobody there: the menu stops by itself.
	apps = b.check(own, "2468", "", "", "", "", "")
	if apps[len(apps)-1] != "hangup" || !esltest.Has(apps, "vm-goodbye") || esltest.Has(apps, "invalid_entry") {
		t.Errorf("silent caller: %q", apps)
	}
}

func TestRecordAGreeting(t *testing.T) {
	b := newBench(t)
	keys := esltest.Keys("menu_key", "1", "2", "*", "*")
	take := 0
	apps := esltest.Call(t, nil, func(app, arg string) esltest.Vars {
		if app != "record" {
			return keys(app, arg)
		}
		if take++; take == 1 {
			return esltest.Vars{"Variable_record_ms": "100"} // said nothing: asked again
		}
		path, _, _ := strings.Cut(arg, " ")
		os.WriteFile(path, []byte("hello"), 0644)
		return esltest.Vars{"Variable_record_ms": "3000"}
	}, func(c *esl.Call, _ *eventsocket.Event) {
		b.svc.greetingMenu(c, b.svc.Manager(), "call-1", &b.box, "a.test", vmLogger(esl.VoicemailCall{}, "test"))
	})
	var box models.VoicemailBox
	b.db.First(&box, b.box.ID)
	if sound, _ := os.ReadFile(box.GreetingPath); take != 2 || string(sound) != "hello" {
		t.Errorf("after %d takes the greeting is %q: %q", take, box.GreetingPath, apps)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(box.GreetingPath), "greeting_new_*")); len(left) != 0 {
		t.Errorf("left behind: %q", left)
	}
}
