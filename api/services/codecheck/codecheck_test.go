package codecheck

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"callsign/models"
	"callsign/services/events"
	"callsign/utils/egress"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestAsk(t *testing.T) {
	egress.SetAllowedCIDRs([]string{"127.0.0.0/8"})
	t.Cleanup(func() { egress.SetAllowedCIDRs(nil) })
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.TenantProfile{}, &models.Tenant{}, &models.EventOutbox{}, &models.EventDelivery{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&models.Tenant{ID: 1, Name: "One", Domain: "one.test"})
	var got struct {
		Type string
		Data Question
	}
	var path, sig string
	status, answer, delay := 200, "", time.Duration(0)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &got)
		path, sig = r.URL.Path, r.Header.Get(events.SignatureHeader)
		time.Sleep(delay)
		w.WriteHeader(status)
		io.WriteString(w, answer)
	}))
	defer srv.Close()
	c := &models.Connector{ID: 5, TenantID: 1, URL: srv.URL + "/api", TimeoutMS: 2000, SigningSecretEnc: models.SealSecret("whsec_x")}
	k := &models.AccountCodeCheck{Path: "/codes"}
	ask := func() (*models.AccountCode, error) {
		code, _, err := Ask(db, 1, k, c, Question{Code: "48213", Number: "+14155550100", Dialed: "4155550100", NeedsTags: [][]string{{"legal"}, nil}, CallID: "call-1"})
		return code, err
	}

	for _, tc := range []struct {
		name, answer string
		status       int
		account      string // "-": no code
		err          error
	}{
		{"right", `{"valid":true,"account_code":"M-1042","name":"Smith\nv. Jones","tags":["Legal"]}`, 200, "M-1042", nil},
		{"a number", `{"valid":true,"account_code":1042}`, 200, "1042", nil},
		{"no account", `{"valid":true,"account_code":null}`, 200, "", nil},
		{"wrong", `{"valid":false}`, 200, "-", nil},
		{"wrong, whatever else it says", `{"valid":false,"account_code":"M-1"}`, 200, "-", nil},
		{"empty", ``, 200, "-", ErrAnswer},
		{"doesn't say", `{"account_code":"M-1"}`, 200, "-", ErrAnswer},
		{"not a yes or no", `{"valid":"true"}`, 200, "-", ErrAnswer},
		{"an account that can't go on a record", `{"valid":true,"account_code":"${system(x)}"}`, 200, "-", ErrAnswer},
		{"bad tags", `{"valid":true,"tags":["a,b"]}`, 200, "-", ErrAnswer},
		{"not found", `{"valid":true}`, 404, "-", ErrNoAnswer},
		{"broken", `{"valid":true}`, 500, "-", ErrNoAnswer},
	} {
		status, answer = tc.status, tc.answer
		code, err := ask()
		if !errors.Is(err, tc.err) || (code == nil) != (tc.account == "-") || (code != nil && code.OnRecord() != tc.account) {
			t.Errorf("%s: %+v, %v", tc.name, code, err)
		}
		if tc.name == "right" && (code.Name != "Smith v. Jones" || !code.Opens([][]string{{"legal"}}) || code.Opens([][]string{{"sat"}})) {
			t.Errorf("%+v", code)
		}
	}
	if got.Type != EventType || got.Data.Code != "48213" || got.Data.Number != "+14155550100" || got.Data.NeedsTags[0][0] != "legal" ||
		path != "/api/codes" || !strings.Contains(sig, "v1=") {
		t.Errorf("asked %s %+v signed %q", path, got, sig)
	}

	// The delivery log has the question without the code, even when the
	// answer repeats it, and can't send it again.
	status, answer = 200, `{"valid":true,"name":"48213"}`
	ask()
	var rows []models.EventOutbox
	var sent []models.EventDelivery
	db.Find(&rows)
	db.Find(&sent)
	if len(rows) != 13 || len(sent) != 13 {
		t.Fatalf("kept %d, %d", len(rows), len(sent))
	}
	for i := range rows {
		if strings.Contains(rows[i].Envelope, "48213") || strings.Contains(sent[i].LastResponse, "48213") {
			t.Errorf("the code was kept: %s %s", rows[i].Envelope, sent[i].LastResponse)
		}
	}
	if n := events.Redeliver(db, 1, []uint{sent[0].ID}); n != 0 {
		t.Error("queued again")
	}

	delay, c.TimeoutMS = 400*time.Millisecond, 100
	if code, err := ask(); code != nil || !errors.Is(err, ErrNoAnswer) {
		t.Errorf("too late: %+v, %v", code, err)
	}
}
