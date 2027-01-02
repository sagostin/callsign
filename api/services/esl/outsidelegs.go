package esl

import (
	"time"

	"callsign/models"

	"github.com/fiorix/go-eventsocket/eventsocket"
	log "github.com/sirupsen/logrus"
)

// OutsideLeg is a leg to a carrier, as one of its events tells of it. What
// it counts as comes from the mark every way out puts on it
// (models.OutsideVar).
type OutsideLeg struct {
	Call     models.OutsideCall // whose it is, its ids, and when it started and was answered
	Ended    bool
	At       time.Time // of the event
	Answered bool      // this event is its answer
}

// startOutsideLegs hands the events of legs to carriers to OnOutsideLeg, off
// the event loop.
func (m *Manager) startOutsideLegs() {
	in := make(chan OutsideLeg, 2048)
	for _, name := range []string{"CHANNEL_CREATE", "CHANNEL_PROGRESS", "CHANNEL_PROGRESS_MEDIA", "CHANNEL_ANSWER", "CHANNEL_HANGUP_COMPLETE"} {
		m.Processor.On(name, func(ev *eventsocket.Event, _ *CallSession) {
			leg, ok := outsideLegOf(name, ev)
			if !ok || m.OnOutsideLeg == nil {
				return
			}
			select {
			case in <- leg:
			default:
				log.Warn("Call limits: too many calls waiting to be counted; one was dropped")
			}
		})
	}
	go func() {
		for leg := range in {
			m.OnOutsideLeg(leg)
		}
	}()
}

// startTrunkLegs tells OnTrunkLeg how each call out on a trunk went, emergency
// calls too.
func (m *Manager) startTrunkLegs() {
	for _, name := range []string{"CHANNEL_ANSWER", "CHANNEL_HANGUP_COMPLETE"} {
		m.Processor.On(name, func(ev *eventsocket.Event, _ *CallSession) {
			trunk := ev.Get("Variable_sip_gateway_name")
			if m.OnTrunkLeg == nil || trunk == "" || ev.Get("Call-Direction") == "inbound" {
				return
			}
			answered := name == "CHANNEL_ANSWER" || ev.Get("Variable_answer_epoch") != "" && ev.Get("Variable_answer_epoch") != "0"
			m.OnTrunkLeg(trunk, ev.Get("Caller-Destination-Number"), answered, ev.Get("Hangup-Cause"), ev.Get("Variable_sip_term_status"))
		})
	}
}

func outsideLegOf(name string, ev *eventsocket.Event) (leg OutsideLeg, ok bool) {
	// The library spells header names this way, whatever the switch sends.
	// A caller's leg can be given the mark of the one it's joined to.
	mark := ev.Get("Variable_" + models.OutsideVar)
	if mark == "" || ev.Get("Call-Direction") == "inbound" {
		return leg, false
	}
	if leg.Call, ok = models.ReadOutsideMark(mark); !ok {
		return leg, false
	}
	leg.At = parseEventTimestamp(ev)
	leg.Call.LegID = ev.Get("Unique-Id")
	leg.Call.CallID = firstOf(ev.Get("Channel-Call-Uuid"), leg.Call.LegID)
	leg.Call.StartedAt = leg.At
	leg.Answered, leg.Ended = name == "CHANNEL_ANSWER", name == "CHANNEL_HANGUP_COMPLETE"
	return leg, leg.Call.LegID != ""
}

func firstOf(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
