package callrequest

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"callsign/models"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type fakeDialer struct {
	up    bool
	calls []string
	reply string
	err   error
}

func (f *fakeDialer) IsConnected() bool { return f.up }
func (f *fakeDialer) DialAPI(cmd string, _ time.Duration) (string, error) {
	f.calls = append(f.calls, cmd)
	if f.err != nil {
		return "", f.err
	}
	if f.reply != "" {
		return f.reply, nil
	}
	return "+OK " + strings.Repeat("a", 8), nil
}

func setup(t *testing.T) (*gorm.DB, *fakeDialer) {
	t.Helper()
	background = func(f func()) { f() }
	t.Cleanup(func() { background = func(f func()) { go f() } })
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Tenant{}, &models.Extension{}, &models.CallRequest{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&models.Tenant{Name: "One", Domain: "one.test", Enabled: true})
	db.Create(&models.Tenant{Name: "Two", Domain: "two.test", Enabled: true})
	db.Create(&models.Extension{TenantID: 1, Extension: "101", Enabled: true, EffectiveCallerIDName: "Front desk"})
	db.Create(&models.Extension{TenantID: 1, Extension: "102", Enabled: true, Tags: []string{"room"}})
	db.Create(&models.Extension{TenantID: 1, Extension: "103", Enabled: true, Tags: []string{"room"}})
	db.Create(&models.Extension{TenantID: 2, Extension: "201", Enabled: true})
	return db, &fakeDialer{up: true}
}

func ext(n string) Endpoint  { return Endpoint{Type: "extension", Target: n} }
func num(n string) *Endpoint { return &Endpoint{Type: "number", Target: n} }

func refusedWith(t *testing.T, err error, status int, code string) {
	t.Helper()
	e, ok := err.(*Error)
	if !ok || e.Status != status || e.Code != code {
		t.Fatalf("got %v, want %d %s", err, status, code)
	}
}

func TestPlaceConnects(t *testing.T) {
	db, d := setup(t)
	to := ext("102")
	cr, err := Place(db, d, Request{TenantID: 1, APIKeyID: 9, Source: models.CallSourceAPI, From: ext("101"), To: &to}, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.calls) != 1 {
		t.Fatalf("dialled %d times", len(d.calls))
	}
	cmd := d.calls[0]
	for _, want := range []string{"origination_uuid=" + cr.UUID.String(), IDVar + "=" + cr.UUID.String(),
		"origination_caller_id_name='Front desk'", "originate_timeout=30", "}user/101@one.test 102 XML one.test"} {
		if !strings.Contains(cmd, want) {
			t.Errorf("command lacks %q: %s", want, cmd)
		}
	}
	if strings.Contains(cmd, "auto_answer") || strings.Contains(cmd, "socket") {
		t.Errorf("unexpected: %s", cmd)
	}
	var got models.CallRequest
	db.First(&got, cr.ID)
	if got.Status != models.CallReqAnswered || got.AnsweredAt == nil {
		t.Fatalf("status %s", got.Status)
	}
	Ended(db, 1, cr.UUID.String(), "NORMAL_CLEARING", 42)
	db.First(&got, cr.ID)
	if got.Status != models.CallReqEnded || got.DurationS != 42 {
		t.Fatalf("after record: %+v", got)
	}
}

func TestPlaceNoAnswer(t *testing.T) {
	db, d := setup(t)
	d.err = errors.New("-ERR NO_ANSWER\n")
	cr, err := Place(db, d, Request{TenantID: 1, From: ext("101"), To: num("5551234")}, Limits{AllowExternal: true})
	if err != nil {
		t.Fatal(err)
	}
	var got models.CallRequest
	db.First(&got, cr.ID)
	if got.Status != models.CallReqFailed || got.Cause != "NO_ANSWER" {
		t.Fatalf("got %s %s", got.Status, got.Cause)
	}
	// The record arriving later doesn't reopen it.
	Ended(db, 1, cr.UUID.String(), "NO_ANSWER", 0)
	db.First(&got, cr.ID)
	if got.Status != models.CallReqFailed {
		t.Fatalf("got %s", got.Status)
	}
}

func TestEndedBeforeReply(t *testing.T) {
	db, _ := setup(t)
	cr := models.CallRequest{TenantID: 1, FromExtension: "101", Status: models.CallReqRinging}
	db.Create(&cr)
	Ended(db, 2, cr.UUID.String(), "NO_ANSWER", 0) // another tenant's record: ignored
	Ended(db, 1, cr.UUID.String(), "NO_ANSWER", 0)
	var got models.CallRequest
	db.First(&got, cr.ID)
	if got.Status != models.CallReqFailed || got.Cause != "NO_ANSWER" {
		t.Fatalf("got %s %s", got.Status, got.Cause)
	}
}

func TestPlaceMessageCall(t *testing.T) {
	db, d := setup(t)
	cr, err := Place(db, d, Request{TenantID: 1, From: ext("101"), Say: " Your table is ready ", AutoAnswer: true, TimeoutS: 20}, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	cmd := d.calls[0]
	for _, want := range []string{Var + "=" + cr.UUID.String(), "sip_auto_answer=true", "originate_timeout=20", "'&socket("} {
		if !strings.Contains(cmd, want) {
			t.Errorf("command lacks %q: %s", want, cmd)
		}
	}
	if cr.Say != "Your table is ready" {
		t.Errorf("say %q", cr.Say)
	}
}

func TestPlaceRefusals(t *testing.T) {
	db, d := setup(t)
	to := ext("102")
	cases := []struct {
		name   string
		r      Request
		lim    Limits
		status int
		code   string
	}{
		{"other tenant's from", Request{TenantID: 1, From: ext("201"), To: &to}, Limits{}, 404, "not_found"},
		{"other tenant's to", Request{TenantID: 1, From: ext("101"), To: &Endpoint{"extension", "201"}}, Limits{}, 404, "not_found"},
		{"from a number", Request{TenantID: 1, From: Endpoint{"number", "5551234"}, To: &to}, Limits{}, 400, "invalid_from"},
		{"bad from", Request{TenantID: 1, From: ext("101 &bridge"), To: &to}, Limits{}, 400, "invalid_from"},
		{"external not allowed", Request{TenantID: 1, From: ext("101"), To: num("5551234")}, Limits{}, 403, "out_of_scope"},
		{"injected number", Request{TenantID: 1, From: ext("101"), To: num("555 XML other")}, Limits{AllowExternal: true}, 400, "invalid_to"},
		{"bad type", Request{TenantID: 1, From: ext("101"), To: &Endpoint{"queue", "1"}}, Limits{}, 400, "invalid_to"},
		{"nothing to do", Request{TenantID: 1, From: ext("101")}, Limits{}, 400, "invalid_to"},
		{"to and message", Request{TenantID: 1, From: ext("101"), To: &to, Say: "hi"}, Limits{}, 400, "invalid_on_answer"},
		{"long say", Request{TenantID: 1, From: ext("101"), Say: strings.Repeat("a", MaxSay+1)}, Limits{}, 400, "invalid_on_answer"},
		{"quoted name", Request{TenantID: 1, From: ext("101"), To: &to, CallerIDName: "a',x=y"}, Limits{}, 400, "invalid_caller_id"},
		{"timeout", Request{TenantID: 1, From: ext("101"), To: &to, TimeoutS: 600}, Limits{}, 400, "invalid_timeout"},
		{"from outside the key's tags", Request{TenantID: 1, From: ext("101"), To: &to}, Limits{ExtensionTags: []string{"room"}}, 403, "out_of_scope"},
	}
	for _, c := range cases {
		_, err := Place(db, d, c.r, c.lim)
		if err == nil {
			t.Errorf("%s: placed", c.name)
			continue
		}
		if e, ok := err.(*Error); !ok || e.Status != c.status || e.Code != c.code {
			t.Errorf("%s: got %v, want %d %s", c.name, err, c.status, c.code)
		}
	}
	if len(d.calls) != 0 {
		t.Fatalf("dialled: %v", d.calls)
	}
	var n int64
	db.Model(&models.CallRequest{}).Count(&n)
	if n != 0 {
		t.Fatalf("%d saved", n)
	}

	db.Model(&models.Extension{}).Where("extension = ?", "102").UpdateColumn("enabled", false)
	_, err := Place(db, d, Request{TenantID: 1, From: ext("102"), To: num("101")}, Limits{AllowExternal: true})
	refusedWith(t, err, http.StatusConflict, "extension_disabled")

	// To an untagged extension, from a tagged one.
	_, err = Place(db, d, Request{TenantID: 1, From: ext("103"), To: &Endpoint{"extension", "101"}}, Limits{ExtensionTags: []string{"room"}})
	refusedWith(t, err, http.StatusForbidden, "out_of_scope")

	d.up = false
	_, err = Place(db, d, Request{TenantID: 1, From: ext("101"), To: &to}, Limits{})
	refusedWith(t, err, http.StatusServiceUnavailable, "switch_unavailable")
}

func TestPlaceConcurrentLimit(t *testing.T) {
	db, d := setup(t)
	to := ext("102")
	r := Request{TenantID: 1, APIKeyID: 5, From: ext("101"), To: &to}
	lim := Limits{MaxConcurrent: 2}
	for i := 0; i < 2; i++ {
		if _, err := Place(db, d, r, lim); err != nil {
			t.Fatal(err)
		}
	}
	_, err := Place(db, d, r, lim)
	refusedWith(t, err, http.StatusTooManyRequests, "too_many_calls")
	// Another key isn't affected, and an ended call frees a place.
	r2 := r
	r2.APIKeyID = 6
	if _, err := Place(db, d, r2, lim); err != nil {
		t.Fatal(err)
	}
	var first models.CallRequest
	db.Where("api_key_id = 5").First(&first)
	Ended(db, 1, first.UUID.String(), "NORMAL_CLEARING", 3)
	if _, err := Place(db, d, r, lim); err != nil {
		t.Fatal(err)
	}
}
