package freeswitch

import (
	"time"

	"callsign/models"
	"callsign/services/events"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// cdrEvent is the data of cdr.created and call.updated: the call record for a
// billing or reporting system. CallSign classifies calls; it doesn't
// rate them.
type cdrEvent struct {
	CDRID         uint       `json:"cdr_id"`
	CallID        string     `json:"call_id"`
	Direction     string     `json:"direction"` // inbound, outbound or internal
	CallClass     string     `json:"call_class"`
	Extension     string     `json:"extension,omitempty"`
	From          string     `json:"from"`
	FromName      string     `json:"from_name,omitempty"`
	To            string     `json:"to"`
	AccountCode   string     `json:"account_code,omitempty"`
	StartedAt     time.Time  `json:"started_at"`
	AnsweredAt    *time.Time `json:"answered_at"`
	EndedAt       *time.Time `json:"ended_at"`
	Duration      int        `json:"duration"`
	Billsec       int        `json:"billsec"`
	HoldSeconds   int        `json:"hold_seconds"`
	Outcome       string     `json:"outcome"`
	HangupCause   string     `json:"hangup_cause"`
	SIPCode       int        `json:"sip_code,omitempty"`
	Gateway       string     `json:"gateway,omitempty"`
	OutboundRoute string     `json:"outbound_route,omitempty"`
	Queue         string     `json:"queue,omitempty"`
	Recorded      bool       `json:"recorded"`
	Result        string     `json:"result,omitempty"` // what people wrote about it
	Note          string     `json:"note,omitempty"`
	NoteBy        string     `json:"note_by,omitempty"`

	Survey []models.SurveyAnswer `json:"survey,omitempty"` // what the caller answered after a queue's call
}

func cdrEventOf(r *models.CallRecord) cdrEvent {
	dir := string(r.Direction)
	if r.Direction == models.CallDirectionLocal {
		dir = "internal"
	}
	utc := func(t *time.Time) *time.Time {
		if t == nil {
			return nil
		}
		u := t.UTC()
		return &u
	}
	return cdrEvent{
		CDRID: r.ID, CallID: r.UUID.String(), Direction: dir, CallClass: r.CallClass, Extension: r.Extension,
		From: r.CallerIDNumber, FromName: r.CallerIDName, To: r.DestinationNumber, AccountCode: r.AccountCode,
		StartedAt: r.StartTime.UTC(), AnsweredAt: utc(r.AnswerTime), EndedAt: utc(r.EndTime),
		Duration: r.Duration, Billsec: r.BillableSec, HoldSeconds: r.HoldSeconds,
		Outcome: models.CallOutcomeOf(r), HangupCause: r.HangupCause, SIPCode: r.SIPCode,
		Gateway: r.GatewayName, OutboundRoute: r.OutboundRoute, Queue: r.QueueName, Recorded: r.Recorded,
	}
}

// PublishCDR raises cdr.created or call.updated for a stored call record, with
// its note.
func PublishCDR(db *gorm.DB, r *models.CallRecord, typ string) {
	if r.TenantID == 0 {
		return
	}
	data := cdrEventOf(r)
	if n, err := models.CallNoteOf(db, r.TenantID, r.UUID); err != nil {
		log.WithError(err).WithField("uuid", r.UUID).Warn("CDR: couldn't read the call's note")
	} else {
		data.Result, data.Note, data.NoteBy = n.Result, n.Note, n.By
	}
	if s, err := models.SurveysOf(db, r.TenantID, []string{r.UUID.String()}); err != nil {
		log.WithError(err).WithField("uuid", r.UUID).Warn("CDR: couldn't read the call's survey")
	} else {
		data.Survey = s[r.UUID.String()]
	}
	events.Publish(db, r.TenantID, typ, data, events.Options{
		OrderKey: "call:" + r.UUID.String(),
		Internal: r.Direction == models.CallDirectionLocal,
	})
}
