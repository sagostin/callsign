package freeswitch

import (
	"time"

	"callsign/models"
	"callsign/services/events"

	"gorm.io/gorm"
)

// cdrEvent is the data of a cdr.created event: the call record for a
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

// publishCDR raises cdr.created for a stored call record.
func publishCDR(db *gorm.DB, r *models.CallRecord) {
	if r.TenantID == 0 {
		return
	}
	events.Publish(db, r.TenantID, events.CDRCreated, cdrEventOf(r), events.Options{
		OrderKey: "call:" + r.UUID.String(),
		Internal: r.Direction == models.CallDirectionLocal,
	})
}
