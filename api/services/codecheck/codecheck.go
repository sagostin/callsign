// Package codecheck asks a tenant's own system about an account code that
// isn't on the tenant's list (models.AccountCodeCheck).
package codecheck

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"callsign/models"
	"callsign/services/events"

	"gorm.io/gorm"
)

// EventType is the envelope type of a question.
const EventType = events.TypeCodeCheck

// maxWait is the longest a caller waits for the answer.
const maxWait = models.MaxRequestWaitMS * time.Millisecond

// Caller is who entered the code. Extension is the one the phone signed in
// as, which can be trusted; CallerID is what the call claimed.
type Caller struct {
	Extension string `json:"extension,omitempty"`
	Name      string `json:"name,omitempty"`
	CallerID  string `json:"caller_id,omitempty"`
}

// Question is what the other system is sent, as the envelope's data.
type Question struct {
	Code   string `json:"code"`
	Number string `json:"number"` // in international format, where it has one
	Dialed string `json:"dialed"`
	Caller Caller `json:"caller"`
	// NeedsTags are lists of tags: the code needs one of each. Empty when
	// any valid code will do.
	NeedsTags [][]string `json:"needs_tags"`
	CallID    string     `json:"call_id,omitempty"`
	Test      bool       `json:"test,omitempty"` // an admin trying it out; there's no call
}

// text takes a JSON string or a number: account codes are often numbers.
type text string

func (t *text) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil { // a null is ""
		*t = text(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	*t = text(n.String())
	return nil
}

var (
	// ErrNoAnswer: the system didn't answer in time, or not with a 2xx.
	ErrNoAnswer = errors.New("no usable answer")
	// ErrAnswer: it answered something else than was asked for.
	ErrAnswer = errors.New("the answer isn't one CallSign understands")
)

// Ask asks. The code is nil when the system says it isn't valid. Its tags
// may not open what's needed: that's for the caller to check (Opens).
// Anything but a clear answer is an error, and never lets a call out.
func Ask(db *gorm.DB, tenantID uint, k *models.AccountCodeCheck, c *models.Connector, q Question) (*models.AccountCode, events.Result, error) {
	if q.NeedsTags == nil {
		q.NeedsTags = [][]string{}
	}
	for i := range q.NeedsTags {
		if q.NeedsTags[i] == nil {
			q.NeedsTags[i] = []string{}
		}
	}
	wait := time.Duration(c.TimeoutMS) * time.Millisecond
	if wait <= 0 || wait > maxWait {
		wait = maxWait
	}
	kept := q
	kept.Code = events.Hidden
	r, _ := events.CallHiding(db, tenantID, c, k.Path, EventType, q, kept, q.Code, wait)
	if !r.OK() {
		return nil, r, ErrNoAnswer
	}
	code, err := parse(r.Response)
	return code, r, err
}

// parse reads the answer: {"valid": true, "account_code", "name", "tags"}.
func parse(body string) (*models.AccountCode, error) {
	var a struct {
		Valid   *bool    `json:"valid"`
		Account text     `json:"account_code"`
		Name    text     `json:"name"`
		Tags    []string `json:"tags"`
	}
	if json.Unmarshal([]byte(body), &a) != nil || a.Valid == nil {
		return nil, ErrAnswer
	}
	if !*a.Valid {
		return nil, nil
	}
	code := models.AccountCode{Name: strings.Join(strings.Fields(string(a.Name)), " "), Account: string(a.Account), Tags: a.Tags, Enabled: true, Outside: true}
	unnamed := code.Name == ""
	if unnamed {
		code.Name = "-"
	}
	if err := code.Clean(); err != nil {
		return nil, errors.Join(ErrAnswer, err)
	}
	if unnamed {
		code.Name = code.Account
	}
	return &code, nil
}
