package delivery

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"callsign/models"
	"callsign/utils/egress"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.FaxEndpoint{}, &models.FaxDelivery{}, &models.User{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func uptr(v uint) *uint { return &v }

func endpoint(db *gorm.DB, ep models.FaxEndpoint) models.FaxEndpoint {
	ep.TenantID = uptr(1)
	if ep.Type == "" {
		ep.Type = "tenant"
	}
	if ep.Events == "" {
		ep.Events = models.FaxEventReceived
	}
	ep.Enabled = true
	db.Create(&ep)
	return ep
}

// summary lists planned deliveries as "channel:target:kind@level/status".
func summary(ds []models.FaxDelivery) []string {
	var out []string
	for _, d := range ds {
		s := d.Channel + ":" + d.Target
		if d.EmailKind != "" {
			s += ":" + d.EmailKind
		}
		if d.Ladder {
			s += "@" + string(rune('0'+d.Level%10))
		}
		out = append(out, s+"/"+d.Status)
	}
	sort.Strings(out)
	return out
}

func same(t *testing.T, got []string, want ...string) {
	t.Helper()
	sort.Strings(want)
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("got\n  %v\nwant\n  %v", got, want)
	}
}

func TestPlanLadder(t *testing.T) {
	db := testDB(t)
	now := time.Now()
	box := &models.FaxBox{ID: 4, TenantID: 1, EmailOnReceive: true, NotifyEmails: pq.StringArray{"a@x.test"}}
	job := &models.FaxJob{ID: 9, TenantID: 1, Direction: "inbound", Status: models.FaxStatusComplete}

	endpoint(db, models.FaxEndpoint{EndpointType: "webhook", Endpoint: "https://t.test/hook", Priority: 5})
	endpoint(db, models.FaxEndpoint{EndpointType: "email", Endpoint: "t@x.test", EmailKind: "report", Priority: 1})
	endpoint(db, models.FaxEndpoint{EndpointType: "email", Endpoint: "never@x.test", Priority: 666})
	endpoint(db, models.FaxEndpoint{EndpointType: "email", Endpoint: "sent@x.test", Events: "sent"})

	// No box endpoints: the tenant's ladder, plus the box's addresses.
	same(t, summary(Plan(db, job, box, EventFor(job), now)),
		"email:a@x.test:full/pending", "email:t@x.test:report@1/pending", "webhook:https://t.test/hook@5/waiting")

	// The box's own endpoints replace the tenant's.
	endpoint(db, models.FaxEndpoint{Type: "box", FaxBoxID: uptr(4), EndpointType: "email", Endpoint: "b@x.test, a@x.test", EmailKind: "full", Priority: 2})
	endpoint(db, models.FaxEndpoint{Type: "box", FaxBoxID: uptr(4), EndpointType: "extension", Endpoint: "1001", Priority: 3})
	same(t, summary(Plan(db, job, box, EventFor(job), now)),
		"email:a@x.test:full/pending", "email:b@x.test:full@2/pending", "extension:1001@3/waiting")

	// Nothing arrived: nobody is told.
	failed := &models.FaxJob{ID: 10, TenantID: 1, Direction: "inbound", Status: models.FaxStatusFailed}
	if ds := Plan(db, failed, box, EventFor(failed), now); len(ds) != 0 {
		t.Fatalf("a failed reception planned %v", summary(ds))
	}
	// Part of it did: it's delivered.
	partial := &models.FaxJob{ID: 11, TenantID: 1, Direction: "inbound", Status: models.FaxStatusFailed, Partial: true, Pages: 2}
	if EventFor(partial) != models.FaxEventReceived {
		t.Fatal("a partial reception isn't delivered")
	}
}

func TestPlanSent(t *testing.T) {
	db := testDB(t)
	now := time.Now()
	u := models.User{Email: "sender@x.test", Username: "s"}
	if err := db.Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	box := &models.FaxBox{ID: 4, TenantID: 1}
	sent := &models.FaxJob{ID: 1, TenantID: 1, Direction: "outbound", Status: models.FaxStatusComplete, SentBy: &u.ID}
	fail := &models.FaxJob{ID: 2, TenantID: 1, Direction: "outbound", Status: models.FaxStatusFailed, SentBy: &u.ID}

	endpoint(db, models.FaxEndpoint{EndpointType: "email", Endpoint: "ops@x.test", EmailKind: "full_failure", Events: "sent"})
	endpoint(db, models.FaxEndpoint{EndpointType: "email", Endpoint: "log@x.test, sender@x.test", EmailKind: "report", Events: "all"})
	endpoint(db, models.FaxEndpoint{EndpointType: "extension", Endpoint: "1001", Events: "all"})

	// By default the sender hears only of failures; full_failure only
	// fires then; an extension never gets a sent fax.
	same(t, summary(Plan(db, sent, box, EventFor(sent), now)),
		"email:log@x.test:report@0/pending", "email:sender@x.test:report@0/pending")
	// On failure the sender gets the document, so not the report too.
	same(t, summary(Plan(db, fail, box, EventFor(fail), now)),
		"email:sender@x.test:full/pending", "email:ops@x.test:full@0/pending", "email:log@x.test:report@0/pending")

	box.NotifySender = "off"
	same(t, summary(Plan(db, fail, box, EventFor(fail), now)),
		"email:ops@x.test:full@0/pending", "email:log@x.test:report@0/pending", "email:sender@x.test:report@0/pending")
	cancelled := &models.FaxJob{ID: 3, TenantID: 1, Direction: "outbound", Status: models.FaxStatusCancelled}
	if EventFor(cancelled) != "" {
		t.Fatal("a cancelled fax raised an event")
	}
}

func TestAdvance(t *testing.T) {
	db := testDB(t)
	now := time.Now()
	mk := func(level uint, status string) models.FaxDelivery {
		d := models.FaxDelivery{TenantID: 1, FaxJobID: 1, Event: "received", Channel: "email", Target: "x", Ladder: true, Level: level, Status: status}
		db.Create(&d)
		return d
	}
	a, b := mk(0, models.FaxDeliveryPending), mk(0, models.FaxDeliveryPending)
	c, d := mk(1, models.FaxDeliveryWaiting), mk(2, models.FaxDeliveryWaiting)
	status := func(x models.FaxDelivery) string {
		var r models.FaxDelivery
		db.First(&r, x.ID)
		return r.Status
	}
	set := func(x models.FaxDelivery, s string) {
		db.Model(&models.FaxDelivery{}).Where("id = ?", x.ID).Update("status", s)
		Advance(db, 1, "received", now)
	}

	set(a, models.FaxDeliveryFailed) // b still running: wait
	if status(c) != models.FaxDeliveryWaiting {
		t.Fatal("moved on while a delivery on the rung was still running")
	}
	set(b, models.FaxDeliveryFailed) // the whole rung failed: next rung
	if status(c) != models.FaxDeliveryPending || status(d) != models.FaxDeliveryWaiting {
		t.Fatalf("after rung 0 failed: %s %s", status(c), status(d))
	}
	set(c, models.FaxDeliveryDone) // delivered: the rest are skipped
	if status(d) != models.FaxDeliverySkipped {
		t.Fatalf("after delivery: %s", status(d))
	}
}

func TestNextTry(t *testing.T) {
	now := time.Now()
	if _, again := NextTry("email", 1, now); again {
		t.Error("email is retried")
	}
	if at, again := NextTry("webhook", 1, now); !again || at.Sub(now) != 10*time.Second {
		t.Errorf("webhook first retry %v %v", at.Sub(now), again)
	}
	if _, again := NextTry("webhook", MaxTries("webhook"), now); again {
		t.Error("webhook retried past its last try")
	}
	if MaxTries("extension") != 4 {
		t.Errorf("extension tries %d", MaxTries("extension"))
	}
}

func TestWebhook(t *testing.T) {
	egress.SetAllowedCIDRs([]string{"127.0.0.0/8", "::1/128"})
	defer egress.SetAllowedCIDRs(nil)

	dir := t.TempDir()
	doc := filepath.Join(dir, "fax.pdf")
	os.WriteFile(doc, []byte("%PDF-1.4 test"), 0o600)
	callID := uuid.New()
	job := &models.FaxJob{ID: 7, UUID: uuid.New(), TenantID: 1, Direction: "inbound", Status: "complete", Success: true,
		Pages: 1, CallerNumber: "+15555550123", PDFFileName: doc, CallUUID: &callID}
	legs := []models.FaxAttempt{{Kind: models.FaxLegReception, Attempt: 1, Outcome: "success", CallUUID: &callID},
		{Kind: models.FaxLegDelivery, Channel: "email"}}

	var got *http.Request
	var body []byte
	code := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		body, _ = io.ReadAll(r.Body)
		if code == http.StatusFound {
			w.Header().Set("Location", "/elsewhere")
		}
		w.WriteHeader(code)
		w.Write([]byte("nope"))
	}))
	defer srv.Close()

	now := time.Now()
	exp := now.Add(DocLinkTTL)
	d := &models.FaxDelivery{Event: "received", DocToken: strings.Repeat("ab", 24), DocExpires: &exp}

	// With a public address the document is a link…
	p, err := BuildPayload(job, &models.FaxBox{ID: 4, Name: "Main"}, legs, d, "https://pbx.test", now)
	if err != nil || p.Document == nil || p.Document.Data != "" || p.Document.URL != "https://pbx.test/api/fax/documents/"+d.DocToken {
		t.Fatalf("link payload %+v %v", p.Document, err)
	}
	if len(p.Legs) != 1 || !p.CallSuccess || p.Event != "fax.received" {
		t.Fatalf("payload %+v", p)
	}
	// …and without one it goes inline.
	p, _ = BuildPayload(job, nil, legs, d, "", now)
	if p.Document.Data == "" || p.Document.URL != "" {
		t.Fatalf("inline payload %+v", p.Document)
	}

	res := Post(srv.URL, "whsec_test", p, 2, callID.String(), now)
	if !res.OK() || res.Retry {
		t.Fatalf("2xx: %+v", res)
	}
	sig := got.Header.Get(SignatureHeader)
	mac := hmac.New(sha256.New, []byte("whsec_test"))
	mac.Write([]byte(strings.Split(strings.TrimPrefix(sig, "t="), ",")[0] + "."))
	mac.Write(body)
	if !strings.HasSuffix(sig, ",v1="+hex.EncodeToString(mac.Sum(nil))) {
		t.Fatalf("signature %q doesn't verify", sig)
	}
	if got.Header.Get("X-Attempt") != "2" || got.Header.Get("X-Fax-UUID") != job.UUID.String() ||
		got.Header.Get("X-Call-UUID") != callID.String() || got.Header.Get("X-File-SHA256") != p.Document.SHA256 {
		t.Fatalf("headers %v", got.Header)
	}
	var echo Payload
	if json.Unmarshal(body, &echo) != nil || echo.Fax.ID != 7 {
		t.Fatalf("body %s", body)
	}

	for _, c := range []struct {
		code  int
		retry bool
	}{{500, true}, {429, true}, {408, true}, {404, false}, {410, false}, {http.StatusFound, false}} {
		code = c.code
		res := Post(srv.URL, "", p, 1, "", now)
		if res.OK() || res.Retry != c.retry || res.Status != c.code {
			t.Errorf("%d: %+v", c.code, res)
		}
	}
	// No answer at all is worth retrying; a refused address isn't.
	srv.Close()
	if res := Post(srv.URL, "", p, 1, "", now); res.OK() || !res.Retry {
		t.Errorf("closed server: %+v", res)
	}
	egress.SetAllowedCIDRs(nil)
	if res := Post("http://127.0.0.1:9/", "", p, 1, "", now); res.Retry {
		t.Errorf("blocked address retried: %+v", res)
	}
}

func TestSplitAddresses(t *testing.T) {
	if got := SplitAddresses(" a@x.test,b@x.test; c@x.test\n"); strings.Join(got, "|") != "a@x.test|b@x.test|c@x.test" {
		t.Fatal(got)
	}
}
