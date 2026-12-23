package fax

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"callsign/models"
	"callsign/services/esl"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func sendDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.FaxJob{}, &models.FaxAttempt{}, &models.CallEvent{}); err != nil {
		t.Fatal(err)
	}
	return db
}

// After an attempt: success completes; a failure retries with backoff
// until the attempts run out; a permanent cause fails at once; a job
// cancelled during the call stays cancelled.
func TestFinishJob(t *testing.T) {
	db := sendDB(t)
	s, m := New(), &esl.Manager{DB: db}
	job := func(attempts int, status string) *models.FaxJob {
		j := models.FaxJob{TenantID: 1, Direction: "outbound", Status: status, Attempts: attempts, MaxRetries: 3, CalleeNumber: "5551234"}
		db.Create(&j)
		return &j
	}
	get := func(j *models.FaxJob) models.FaxJob {
		var out models.FaxJob
		db.First(&out, j.ID)
		return out
	}

	j := job(1, models.FaxStatusSending)
	s.finishJob(db, m, j, nil, faxResult{Success: true, TransferredPages: 2, ResultText: "OK"}, false)
	if g := get(j); g.Status != models.FaxStatusComplete || !g.Success || g.TransferredPages != 2 || g.CompletedAt == nil {
		t.Fatalf("success: %+v", g)
	}

	j = job(1, models.FaxStatusSending)
	before := time.Now()
	s.finishJob(db, m, j, nil, faxResult{HangupCause: "USER_BUSY", ResultText: "The line was busy"}, false)
	g := get(j)
	if g.Status != models.FaxStatusRetry || g.NextRetryAt == nil || g.LastError != "The line was busy" {
		t.Fatalf("retry: %+v", g)
	}
	if d := g.NextRetryAt.Sub(before); d < 45*time.Second || d > 75*time.Second {
		t.Fatalf("first backoff %s, want about a minute", d)
	}

	j = job(4, models.FaxStatusSending) // the 4th attempt of 1 + 3 retries
	s.finishJob(db, m, j, nil, faxResult{HangupCause: "NO_ANSWER"}, false)
	if g := get(j); g.Status != models.FaxStatusFailed || g.LastError != "Nobody answered" {
		t.Fatalf("out of attempts: %+v", g)
	}

	j = job(1, models.FaxStatusSending)
	s.finishJob(db, m, j, nil, faxResult{HangupCause: "UNALLOCATED_NUMBER", ResultText: CauseText("UNALLOCATED_NUMBER")}, true)
	if g := get(j); g.Status != models.FaxStatusFailed {
		t.Fatalf("permanent: %+v", g)
	}

	j = job(1, models.FaxStatusCancelled)
	s.finishJob(db, m, j, nil, faxResult{HangupCause: "ORIGINATOR_CANCEL"}, false)
	if g := get(j); g.Status != models.FaxStatusCancelled || g.NextRetryAt != nil {
		t.Fatalf("cancelled: %+v", g)
	}
}

// A restart requeues faxes that were mid-call and closes their open legs.
func TestRecoverInterrupted(t *testing.T) {
	db := sendDB(t)
	until := time.Now().Add(time.Hour)
	j := models.FaxJob{TenantID: 1, Direction: "outbound", Status: models.FaxStatusSending, ClaimedUntil: &until}
	db.Create(&j)
	db.Create(&models.FaxAttempt{FaxJobID: j.ID, TenantID: 1, Kind: models.FaxLegTransmission})
	old := models.FaxJob{TenantID: 1, Direction: "inbound", Status: "receiving"}
	db.Create(&old)
	start := time.Now()
	fresh := models.FaxJob{TenantID: 1, Direction: "inbound", Status: "receiving"}
	db.Create(&fresh)
	recoverInterrupted(db, start)
	var rx []models.FaxJob
	db.Where("direction = ?", "inbound").Order("id").Find(&rx)
	if rx[0].Status != models.FaxStatusFailed || rx[0].LastError == "" || rx[1].Status != "receiving" {
		t.Errorf("receiving after restart: %s / %s", rx[0].Status, rx[1].Status)
	}
	var g models.FaxJob
	db.First(&g, j.ID)
	var leg models.FaxAttempt
	db.First(&leg)
	if g.Status != models.FaxStatusRetry || g.ClaimedUntil != nil || leg.EndedAt == nil || leg.Outcome != models.FaxOutcomeFailure {
		t.Fatalf("job %+v leg %+v", g, leg)
	}
}

func TestVarValue(t *testing.T) {
	for in, want := range map[string]string{
		"Acme":                  "Acme",
		"Acme, Inc {x}":         "'Acme Inc x'",
		"it's\nhere":            "itshere",
		strings.Repeat("a", 80): strings.Repeat("a", 60),
	} {
		if got := varValue(in); got != want {
			t.Errorf("varValue(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOriginateCommand(t *testing.T) {
	got := originateCommand([]string{"a=1", "b='x y'"}, "sofia/gateway/gw1/+15555550200", "127.0.0.1:9001")
	want := "originate {a=1,b='x y'}sofia/gateway/gw1/+15555550200 '&socket(127.0.0.1:9001 async full)'"
	if got != want {
		t.Fatalf("originateCommand = %q, want %q", got, want)
	}
}

func TestOriginateFailure(t *testing.T) {
	cases := []struct {
		body      string
		err       error
		failed    bool
		cause     string
		permanent bool
	}{
		{"+OK 5506c4ca", nil, false, "", false},
		{"", errors.New("NO_ROUTE_DESTINATION"), true, "NO_ROUTE_DESTINATION", true},
		{"", errors.New("USER_BUSY"), true, "USER_BUSY", false},
		{"-ERR NO_ANSWER\n", nil, true, "NO_ANSWER", false},
		{"", errors.New("dial tcp: connection refused"), true, "", false},
	}
	for _, c := range cases {
		res, failed := originateFailure(c.body, c.err)
		if failed != c.failed || res.HangupCause != c.cause || permanentCauses[res.HangupCause] != c.permanent {
			t.Errorf("originateFailure(%q, %v) = %+v, %v", c.body, c.err, res, failed)
		}
	}
}
