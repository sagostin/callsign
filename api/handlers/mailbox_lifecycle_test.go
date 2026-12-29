package handlers

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"callsign/models"

	"gorm.io/gorm"
)

type mailboxFixture struct {
	t  *testing.T
	db *gorm.DB
	do func(method, path, body string, want int) uint
}

func newMailboxFixture(t *testing.T) *mailboxFixture {
	all := append(models.NumberModels(), &models.TenantProfile{}, &models.Tenant{}, &models.Extension{}, &models.VoicemailBox{}, &models.VoicemailMessage{},
		&models.SettingValue{}, &models.OnCallList{}, &models.OnCallAlert{}, &models.TranscriptSummary{}, &models.GreetingScript{}, &models.AuthSession{},
		&models.ClassOfService{}, &models.ExtensionProfile{}, &models.Location{}, &models.Device{}, &models.DeviceLine{}, &models.ClientRegistration{},
		&models.ModuleState{}, &models.AppMigration{}, &models.ExtensionPresence{})
	db := newTestDB(t, all...)
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test"})
	db.Create(&models.Tenant{ID: 2, Name: "U", Domain: "u.test"})
	h := &Handler{DB: db}
	app := tenantApp(1)
	app.Post("/extensions", h.CreateExtension)
	app.Put("/extensions/:ext", h.UpdateExtension)
	app.Delete("/extensions/:ext", h.DeleteExtension)
	return &mailboxFixture{t, db, func(method, path, body string, want int) uint {
		t.Helper()
		st, raw := doJSON(t, app, method, path, body)
		if st != want {
			t.Fatalf("%s %s: %d %s, want %d", method, path, st, raw, want)
		}
		var out struct{ Data struct{ ID uint } }
		json.Unmarshal(raw, &out)
		return out.Data.ID
	}}
}

func (f *mailboxFixture) add(number string) uint {
	f.t.Helper()
	return f.do("POST", "/extensions", fmt.Sprintf(`{"extension":%q,"voicemail_pin":"482913"}`, number), 201)
}

// box is the only mailbox on a number, which must be ext's.
func (f *mailboxFixture) box(number string, ext uint) models.VoicemailBox {
	f.t.Helper()
	var boxes []models.VoicemailBox
	f.db.Where("tenant_id = 1 AND extension = ?", number).Find(&boxes)
	if len(boxes) != 1 || boxes[0].ExtensionID != ext {
		f.t.Fatalf("mailboxes on %s: %+v, want one of extension %d", number, boxes, ext)
	}
	return boxes[0]
}

func (f *mailboxFixture) message(box uint, from string) string {
	f.t.Helper()
	path := filepath.Join(f.t.TempDir(), "msg.wav")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		f.t.Fatal(err)
	}
	if err := f.db.Create(&models.VoicemailMessage{TenantID: 1, BoxID: box, CallerIDName: from, FilePath: path}).Error; err != nil {
		f.t.Fatal(err)
	}
	return path
}

func (f *mailboxFixture) messages(box uint) string {
	names := []string{}
	f.db.Model(&models.VoicemailMessage{}).Where("box_id = ?", box).Order("id").Pluck("caller_id_name", &names)
	return fmt.Sprint(names)
}

// A deleted extension's mailbox stayed, and opened for the next person to
// get the number.
func TestDeletedExtensionTakesItsMailbox(t *testing.T) {
	f := newMailboxFixture(t)
	first, other := f.add("1001"), f.add("1002")
	old := f.box("1001", first)
	file := f.message(old.ID, "private")
	f.message(f.box("1002", other).ID, "keep")
	f.db.Create(&models.OnCallList{TenantID: 1, BoxID: old.ID, Enabled: true})
	f.db.Create(&models.OnCallAlert{TenantID: 1, BoxID: old.ID, MessageID: 1, Status: models.OnCallWaiting})
	theirs := models.VoicemailBox{TenantID: 2, Extension: "1001", ExtensionID: 99}
	f.db.Create(&theirs)

	f.do("DELETE", fmt.Sprintf("/extensions/%d", first), "", 200)
	var n int64
	if f.db.Model(&models.VoicemailBox{}).Where("tenant_id = 1 AND extension = '1001'").Count(&n); n != 0 {
		t.Errorf("%d mailboxes left", n)
	}
	if f.db.Model(&models.OnCallList{}).Count(&n); n != 0 {
		t.Errorf("%d on-call lists left", n)
	}
	var alert models.OnCallAlert
	if f.db.First(&alert); alert.Status != models.OnCallCancelled {
		t.Errorf("alert still %q", alert.Status)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("recording left: %v", err)
	}
	if got := f.messages(f.box("1002", other).ID); got != "[keep]" {
		t.Errorf("someone else's messages: %s", got)
	}
	if f.db.First(&models.VoicemailBox{}, theirs.ID).Error != nil {
		t.Error("another tenant's mailbox was deleted")
	}

	second := f.add("1001")
	if got := f.messages(f.box("1001", second).ID); got != "[]" {
		t.Errorf("the next person sees %s", got)
	}
}

// Mailboxes left behind before that are replaced when the number is used
// again; one made on purpose without an extension is taken over.
func TestNewExtensionAndLeftoverMailbox(t *testing.T) {
	f := newMailboxFixture(t)
	left := models.VoicemailBox{TenantID: 1, Extension: "1001", ExtensionID: 77}
	f.db.Create(&left)
	f.message(left.ID, "old")
	shared := models.VoicemailBox{TenantID: 1, Extension: "1002"}
	f.db.Create(&shared)
	f.message(shared.ID, "shared")

	if b := f.box("1001", f.add("1001")); b.ID == left.ID || f.messages(b.ID) != "[]" {
		t.Errorf("got the old mailbox: %+v", b)
	}
	if b := f.box("1002", f.add("1002")); b.ID != shared.ID || f.messages(b.ID) != "[shared]" {
		t.Errorf("didn't take over the shared mailbox: %+v", b)
	}
}

// A changed number left the mailbox, with its messages, on the old one.
func TestMailboxFollowsChangedNumber(t *testing.T) {
	f := newMailboxFixture(t)
	ext := f.add("1001")
	box := f.box("1001", ext)
	f.message(box.ID, "mine")
	f.do("PUT", fmt.Sprintf("/extensions/%d", ext), `{"extension":"1005"}`, 200)
	if b := f.box("1005", ext); b.ID != box.ID || f.messages(b.ID) != "[mine]" || b.Password != "482913" {
		t.Errorf("after the change: %+v %s", b, f.messages(b.ID))
	}

	// One left on the old number by an earlier version goes back to its
	// owner, not to the next person.
	stray := models.VoicemailBox{TenantID: 1, Extension: "1001", ExtensionID: ext}
	f.db.Create(&stray)
	f.message(stray.ID, "also mine")
	next := f.add("1001")
	if got := f.messages(f.box("1001", next).ID); got != "[]" {
		t.Errorf("the next person sees %s", got)
	}
	if got := f.messages(f.box("1005", ext).ID); got != "[mine also mine]" {
		t.Errorf("the owner has %s", got)
	}
}
