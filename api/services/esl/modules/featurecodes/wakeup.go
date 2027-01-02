package featurecodes

import (
	"fmt"
	"strconv"
	"time"

	"callsign/models"
	"callsign/services/events"
	"callsign/services/wakeup"

	log "github.com/sirupsen/logrus"
)

// schedule.wakeup (*925): set, keep, change or cancel the caller's own
// wake-up call.

// parseHHMM reads four keypad digits as a 24-hour time.
func parseHHMM(d string) (string, bool) {
	if len(d) != 4 {
		return "", false
	}
	h, err1 := strconv.Atoi(d[:2])
	m, err2 := strconv.Atoi(d[2:])
	if err1 != nil || err2 != nil || h > 23 || m > 59 {
		return "", false
	}
	return fmt.Sprintf("%02d:%02d", h, m), true
}

// spokenWhen is "6:30 AM tomorrow", for reading a time back.
func spokenWhen(at, now time.Time) string {
	day := ""
	switch {
	case at.YearDay() == now.YearDay() && at.Year() == now.Year():
		day = " today"
	case at.Sub(now) < 48*time.Hour:
		day = " tomorrow"
	default:
		day = " on " + at.Format("Monday")
	}
	return at.Format("3:04 PM") + day
}

func handleScheduleWakeup(ctx *ExecutionContext) {
	if ctx.AuthExt == "" {
		ctx.Conn.Execute("playback", promptCannotComplete, true)
		return
	}
	loc := models.ZoneOfNumber(ctx.DB, ctx.TenantID, ctx.AuthExt)
	now := time.Now().In(loc)
	var existing []models.WakeupCall
	ctx.DB.Where("tenant_id = ? AND extension = ? AND purpose = ? AND status IN ?", ctx.TenantID, ctx.AuthExt,
		models.PurposeWakeup, []string{models.WakeupPending, models.WakeupActive, models.WakeupRinging}).
		Order("next_run_at").Find(&existing)

	if len(existing) > 0 && existing[0].NextRunAt != nil {
		first := existing[0]
		when := spokenWhen(first.NextRunAt.In(loc), now)
		if first.Recurrence != models.WakeupOnce {
			when = first.NextRunAt.In(loc).Format("3:04 PM") + " every day"
			if first.Recurrence == models.WakeupWeekdays {
				when = first.NextRunAt.In(loc).Format("3:04 PM") + " on weekdays"
			}
		}
		menu := fmt.Sprintf("You have a wake-up call at %s. Press 1 to keep it. Press 2 to set a new time. Press 3 to cancel it.", when)
		switch ctx.readDigits(ctx.spokenFile(menu), 1, 1, 6000) {
		case "3":
			for i := range existing {
				wakeup.Cancel(ctx.DB, &existing[i])
			}
			ctx.Conn.Execute("playback", "ivr/ivr-wakeup_call_cancelled.wav", true)
			ctx.Conn.Execute("playback", promptGoodbye, true)
			return
		case "2":
		default:
			ctx.Conn.Execute("playback", promptGoodbye, true)
			return
		}
	}

	ask := ctx.spokenFile("Enter the wake-up time as four digits, using the 24 hour clock. For example, 0 6 3 0 for 6:30 in the morning.")
	for try := 0; try < 3; try++ {
		hm, ok := parseHHMM(ctx.readDigits(ask, 4, 4, 10000))
		if ctx.hungUp() {
			return
		}
		if !ok {
			ctx.Conn.Execute("playback", promptInvalid, true)
			continue
		}
		snooze, retries, retryMin := models.ScheduledCallDefaults(ctx.DB, ctx.TenantID)
		w := models.WakeupCall{TenantID: ctx.TenantID, Extension: ctx.AuthExt, Time: hm, Recurrence: models.WakeupOnce,
			Status: models.WakeupPending, Purpose: models.PurposeWakeup, Source: models.SourceFeatureCode,
			Confirm: ctx.Params["confirm"] != "no", SnoozeMin: snooze, Retries: retries, RetryMin: retryMin}
		at := w.NextRun(now, loc)
		if at == nil {
			ctx.Conn.Execute("playback", promptInvalid, true)
			continue
		}
		check := fmt.Sprintf("Wake-up call at %s. Press 1 to confirm, or 2 to enter it again.", spokenWhen(at.In(loc), now))
		switch ctx.readDigits(ctx.spokenFile(check), 1, 1, 6000) {
		case "1":
			for i := range existing {
				wakeup.Cancel(ctx.DB, &existing[i])
			}
			w.NextRunAt = at
			if err := ctx.DB.Create(&w).Error; err != nil {
				log.WithError(err).WithField("extension", ctx.AuthExt).Warn("Wake-up code: couldn't save the call")
				ctx.Conn.Execute("playback", promptError, true)
				return
			}
			wakeup.Announce(ctx.DB, &w, events.ScheduleCreated)
			ctx.sayText("Your wake-up call is set.")
			ctx.Conn.Execute("playback", promptGoodbye, true)
			return
		case "2":
			continue
		}
		if ctx.hungUp() {
			return
		}
	}
	ctx.Conn.Execute("playback", promptGoodbye, true)
}
