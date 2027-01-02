package callcontrol

import (
	"fmt"
	"os"
	"slices"
	"time"

	"callsign/models"
	"callsign/services/esl"

	"github.com/fiorix/go-eventsocket/eventsocket"
)

// Returning is a try to put a caller through to the person they last dealt
// with.
type Returning struct {
	models.ReturningCallers
	Among []string // only these extensions; nil is everyone
	// Except is an extension the call rings anyway.
	Except string
	// Before runs once it's known that somebody will ring, before they do.
	Before func(ext string)
	// Record starts a recording of the call where the settings ask for it.
	// Without it the extension's own settings decide.
	Record func()
	// Keep leaves the caller on the line when who answered hangs up, for the
	// module to go on with.
	Keep bool
}

// Returned is how that went.
type Returned struct {
	Ext      string // who rang, "" if nobody did
	Answered bool
	// Over: the call ended there, or someone has sent it elsewhere.
	// Otherwise the caller is as they were and the call can go on.
	Over bool
}

// RingLast rings the person the caller last dealt with, if they are free.
func RingLast(conn *esl.Call, m *esl.Manager, ev *eventsocket.Event, r Returning) Returned {
	s := New()
	s.BaseService.Init(m)
	return s.ringLast(newCallContext(conn, m, ev), ev, r)
}

func (s *Service) ringLast(ctx *callContext, ev *eventsocket.Event, r Returning) Returned {
	if ctx.callerHidden || r.ReturnHours <= 0 || ctx.conn.HungUp() {
		return Returned{}
	}
	now := time.Now()
	last, ok, err := models.LastDealtWith(ctx.db, ctx.tenantID, ctx.callerID, now.Add(-time.Duration(r.ReturnHours)*time.Hour), r.Among)
	if err != nil {
		ctx.logger.WithError(err).Error("Returning caller: couldn't look up who they dealt with")
	}
	if !ok || last.Extension == r.Except || last.Extension == ev.Get("Variable_"+models.ReturnTriedVar) {
		return Returned{}
	}
	ext := s.lookupExtension(ctx, last.Extension)
	if ext == nil {
		return Returned{}
	}
	what := ctx.who(ext.Extension) + " spoke to them"
	if last.Called {
		what = ctx.who(ext.Extension) + " called them"
	}
	what += " " + agoText(now.Sub(last.At))

	devices, whyNot := s.canRing(ctx, ext)
	if whyNot != "" {
		ctx.step(models.StepRule, "Returning caller: "+what, "not rung: "+whyNot)
		return Returned{}
	}
	ctx.step(models.StepRule, "Returning caller: "+what, "")
	ctx.conn.Execute("set", models.ReturnTriedVar+"="+ext.Extension, true)
	if r.Before != nil {
		r.Before(ext.Extension)
	}

	undo := func() {}
	if r.Record != nil {
		r.Record()
	} else {
		undo = s.recordForNow(ctx, ext)
	}
	// What someone already answered hears (a menu or a queue answers first).
	ctx.conn.Execute("set", "transfer_ringback="+models.TenantCountry(ctx.db, ctx.tenantID).Ring, true)
	ctx.keepCaller = r.Keep
	s.ringExtension(ctx, ext, &models.HandlingStep{Do: models.StepDoRing, Devices: devices, Timeout: r.ReturnRingSec})
	res := Returned{Ext: ext.Extension, Answered: s.getBridgeResult(ctx) == "SUCCESS"}
	if res.Over = res.Answered || s.getBridgeResult(ctx) == "PICKED_OFF" || ctx.conn.HungUp(); res.Over {
		return res
	}
	// Nobody took it. Leave nothing behind for wherever the call goes now.
	undo()
	for _, v := range []string{"transfer_ringback", "call_timeout", "hangup_after_bridge", "continue_on_fail", "ringback", "sip_h_Diversion", "dialed_user", "dialed_domain"} {
		ctx.conn.Execute("unset", v, true)
	}
	return res
}

// canRing finds which of an extension's devices would ring for this call, or
// why they shouldn't be rung at all.
func (s *Service) canRing(ctx *callContext, ext *models.Extension) (devices []string, whyNot string) {
	switch ext.StatusNow() {
	case models.StatusDND:
		return nil, "do not disturb is on"
	case models.StatusAway:
		return nil, "marked as away"
	case models.StatusBusy:
		return nil, "marked as busy"
	}
	h := s.loadHandling(ctx, ext)
	h.call.Line = ctx.manager.LineState(ctx.domain)
	devices, ok := h.list.RingsOwnPhones(h.call, models.DBHolidays(ctx.db))
	if !ok {
		return nil, "their call handling sends this call elsewhere"
	}
	if h.call.Line != nil {
		switch signedIn, onCall, known := h.call.Line(ext); {
		case !known: // trying costs no more than the ring time
		case !signedIn:
			return nil, "not signed in"
		case onCall:
			return nil, "on another call"
		}
	}
	return devices, ""
}

// recordForNow records the call if the extension's settings ask for it. undo
// forgets that, for a call that goes on to someone else: their settings
// decide then.
func (s *Service) recordForNow(ctx *callContext, ext *models.Extension) (undo func()) {
	ids := func() (ids []uint) {
		ctx.db.Model(&models.CallRecording{}).Where("call_uuid = ? AND trigger <> ?", ctx.uuid, models.RecordingOnDemand).Pluck("id", &ids)
		return ids
	}
	before := ids()
	s.recordIfNeeded(ctx, ext, ext.Extension)
	return func() {
		for _, id := range ids() {
			if slices.Contains(before, id) {
				continue
			}
			var rec models.CallRecording
			if ctx.db.First(&rec, id).Error != nil {
				continue
			}
			ctx.conn.Execute("unset", "execute_on_answer", true)
			ctx.conn.Execute("unset", "record_path", true)
			ctx.conn.Execute("stop_record_session", rec.FilePath, true)
			ctx.db.Unscoped().Delete(&rec)
			os.Remove(rec.FilePath) // there is only one if the caller had been answered
		}
	}
}

func agoText(d time.Duration) string {
	n, unit := int(d.Minutes()), "minute"
	switch {
	case n < 1:
		return "just now"
	case n >= 48*60:
		n, unit = n/(24*60), "day"
	case n >= 60:
		n, unit = n/60, "hour"
	}
	if n != 1 {
		unit += "s"
	}
	return fmt.Sprintf("%d %s ago", n, unit)
}

// handleReturning runs ahead of a number's destination. When it returns, the
// dialplan goes on to that.
func (s *Service) handleReturning(ctx *callContext, ev *eventsocket.Event, id string) {
	// A transfer later in the call must not come back here.
	ctx.conn.Execute("unset", models.ReturningVar, true)
	var d models.Destination
	if err := ctx.db.Where("id = ? AND tenant_id = ?", id, ctx.tenantID).First(&d).Error; err != nil {
		ctx.logger.WithError(err).Warn("Returning caller: number not found")
		return
	}
	if !d.ReturningNow(ctx.db, models.SwitchNow()) {
		return
	}
	r := Returning{ReturningCallers: d.ReturningCallers}
	if d.DestinationType == models.DestExtension {
		r.Except, _ = models.ResolveDestinationExtension(ctx.db, ctx.tenantID, d.DestinationType, d.DestinationTarget)
	}
	s.ringLast(ctx, ev, r)
}
