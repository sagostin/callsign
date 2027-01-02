package alerts

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"callsign/models"
	"callsign/services/queuecallback"
	"callsign/services/trunks"
)

const (
	// shareCalls is how many calls a queue must have had today before its
	// share means something.
	shareCalls = 5
	// refused is how many calls in a row a trunk must fail to place.
	refused = 3
	// recent is how long a trunk's last failed call says how it is now.
	recent = 15 * time.Minute
	// attackOver is how long without a ban it takes for an attack to be over.
	attackOver = 24 * time.Hour
)

type commander func(string) (string, error)

func (c commander) API(cmd string) (string, error) { return c(cmd) }

// queues are those on this server that want an alert of a sort.
func (w *Watcher) queues(col string) (list []models.Queue, err error) {
	return list, models.Here(w.DB, "tenant_id").Where("enabled = ? AND "+col+" > 0", true).Order("tenant_id, id").Find(&list).Error
}

func aboutQueue(q *models.Queue, kind, title string) models.Alert {
	return models.Alert{TenantID: q.TenantID, Kind: kind, Ref: fmt.Sprint(q.ID), Title: title, Also: q.AlertEmails,
		Link: fmt.Sprintf("/admin/queues/wallboard?queue=%d", q.ID)}
}

// waits are the queues where someone may wait too long.
func (w *Watcher) waits(time.Time) (out []finding, err error) {
	list, err := w.queues("alert_wait")
	domains := map[uint]string{}
	for i := range list {
		q := &list[i]
		if _, ok := domains[q.TenantID]; !ok {
			var t models.Tenant
			w.DB.Select("domain").Limit(1).Find(&t, q.TenantID)
			domains[q.TenantID] = t.Domain
		}
		f := finding{Alert: aboutQueue(q, models.AlertQueueWait, "Long wait in "+q.Name), clear: 2 * time.Minute}
		f.Over = fmt.Sprintf("Nobody waits longer than %s in %s any more.", length(q.AlertWait), q.Name)
		if models.ValidQueueName(q.Name) {
			domain := domains[q.TenantID]
			queues, err := models.LoadSwitchQueues(w.DB, q, domain)
			if err != nil {
				return nil, err
			}
			if callers, _, err := queuecallback.Look(commander(w.API), queues, domain, nil, models.SwitchNow()); err == nil {
				longest := queuecallback.LongestWait(callers)
				f.state = fine
				if len(callers) > 0 && longest >= int64(q.AlertWait) {
					f.state = bad
					f.Text = fmt.Sprintf("A caller has waited %s in %s, longer than the %s set for it. ", length(int(longest)), q.Name, length(q.AlertWait))
					if n := len(callers); n == 1 {
						f.Text += "Nobody else is waiting."
					} else {
						f.Text += fmt.Sprintf("%d callers are waiting.", n)
					}
				}
			}
		}
		out = append(out, f)
	}
	return out, err
}

// shares are the queues that should answer so many of a day's calls in time.
func (w *Watcher) shares(now time.Time) (out []finding, err error) {
	list, err := w.queues("alert_share")
	if err != nil {
		return nil, err
	}
	var from time.Time
	var of map[uint]models.QueueShare
	for i := range list {
		q := &list[i]
		if i == 0 || list[i-1].TenantID != q.TenantID {
			from = models.DayStart(w.DB, q.TenantID, now)
			if of, err = models.QueueShares(w.DB, q.TenantID, from); err != nil {
				return nil, err
			}
		}
		s := of[q.ID]
		f := finding{Alert: aboutQueue(q, models.AlertQueueShare, "Too few calls answered in time in "+q.Name), from: from, clear: 5 * time.Minute}
		text := fmt.Sprintf("%g%% of today's %d calls to %s were answered within %s. ", s.Percent(), s.Calls, q.Name, length(q.AnswerWithin))
		f.Text, f.Over = text+fmt.Sprintf("The alert is set at %d%%.", q.AlertShare), strings.TrimSpace(text)
		switch {
		case s.Calls < shareCalls:
		case s.Within*100 < int64(q.AlertShare)*s.Calls:
			f.state = bad
		default:
			f.state = fine
		}
		out = append(out, f)
	}
	return out, nil
}

// lately is how the last calls out on a trunk went.
type lately struct {
	failed  int      // in a row
	numbers []string // called, at most two
	why     string
	at      time.Time
}

// failures are the ways a call ends when the carrier doesn't take it,
// whoever was called.
var failures = map[string]bool{
	"RECOVERY_ON_TIMER_EXPIRE": true, "NORMAL_TEMPORARY_FAILURE": true, "NETWORK_OUT_OF_ORDER": true,
	"SERVICE_UNAVAILABLE": true, "GATEWAY_DOWN": true, "SWITCH_CONGESTION": true, "PROTOCOL_ERROR": true,
}

// Leg takes how a call out on a trunk went: answered, or ended with a cause
// and the carrier's SIP answer.
func (w *Watcher) Leg(trunk, number string, answered bool, cause, sip string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.legs == nil {
		w.legs = map[string]*lately{}
	}
	switch {
	case !answered && (failures[cause] || slices.Contains([]string{"401", "402", "403", "407"}, sip)):
		l := w.legs[trunk]
		if l == nil {
			l = &lately{}
			w.legs[trunk] = l
		}
		l.failed++
		if len(l.numbers) < 2 && !slices.Contains(l.numbers, number) {
			l.numbers = append(l.numbers, number)
		}
		l.at, l.why = w.time(), reason(cause, sip)
	case !answered && slices.Contains([]string{"ORIGINATOR_CANCEL", "LOSE_RACE", "PICKED_OFF", "NONE", ""}, cause):
		// Given up here before the carrier said anything.
	default:
		w.legs[trunk] = &lately{at: w.time()}
	}
}

func reason(cause, sip string) string {
	switch {
	case sip == "401" || sip == "407":
		return "the carrier doesn't accept the username and password"
	case sip == "402" || sip == "403":
		return "the carrier refuses the calls"
	case cause == "RECOVERY_ON_TIMER_EXPIRE" && sip == "" || sip == "408":
		return "the carrier doesn't answer"
	case sip != "":
		return "the carrier answers with error " + sip
	}
	return "the carrier can't be reached"
}

// trunks are the trunks that should work on this server.
func (w *Watcher) trunks(now time.Time) (out []finding, err error) {
	var list []models.Gateway
	if err := models.LiveTrunks(w.DB).Order("id").Find(&list).Error; err != nil {
		return nil, err
	}
	for i := range list {
		g := &list[i]
		f := finding{Alert: models.Alert{Kind: models.AlertTrunk, Ref: fmt.Sprint(g.ID), Title: "Trunk " + g.GatewayName + " doesn't work", Link: "/system/trunks",
			Over: "Trunk " + g.GatewayName + " works again."}, after: 2 * time.Minute, clear: 2 * time.Minute}
		if g.ByTenant && g.TenantID != nil {
			f.TenantID, f.Link = *g.TenantID, "/admin/own-trunks"
		}
		f.state, f.Text = w.trunk(g, now)
		if here := models.ThisServer(); here != "" && f.Text != "" {
			f.Text = "On " + here + ": " + f.Text
		}
		out = append(out, f)
	}
	return out, nil
}

func (w *Watcher) trunk(g *models.Gateway, now time.Time) (state, string) {
	reply, err := w.API("sofia status gateway " + g.GatewayName)
	if err != nil {
		return unknown, ""
	}
	why := ""
	if w.Problem != nil {
		if why = w.Problem(g.ID); why != "" {
			why = " What is known: " + why + "."
		}
	}
	text := ""
	status := trunks.Status(g, reply)
	switch {
	case status == "unknown":
		return unknown, ""
	case status == "not_loaded":
		text = "The phone system hasn't loaded it, so calls can't go out or come in on it."
	case g.Register && status != "registered":
		text = fmt.Sprintf("It can't sign in to the carrier at %s. Calls out on it fail, and calls in may not arrive.", g.Proxy)
	case status == "down":
		text = fmt.Sprintf("The carrier at %s doesn't answer. Calls out on it fail, and calls in may not arrive.", g.Proxy)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	last := w.legs[g.GatewayName]
	if text != "" {
		delete(w.legs, g.GatewayName) // that explains calls that failed
		return bad, text + why
	}
	switch {
	case last != nil && last.failed >= refused && len(last.numbers) > 1:
		if now.Sub(last.at) > recent {
			return unknown, ""
		}
		return bad, fmt.Sprintf("The last %d calls out on it failed: %s.%s", last.failed, last.why, why)
	case !g.Register && g.Ping == "" && (last == nil || last.failed > 0):
		return unknown, "" // only calls tell
	}
	return fine, ""
}

// attacks are the addresses banned lately, and the extensions they were after.
func (w *Watcher) attacks(now time.Time) ([]finding, error) {
	var bans []models.BannedIP
	if err := w.DB.Where("source <> ? AND banned_at > ?", "manual", now.Add(-attackOver)).Order("banned_at DESC").Find(&bans).Error; err != nil {
		return nil, err
	}
	all := finding{Alert: models.Alert{Kind: models.AlertAttack, Title: "Addresses banned for attacks", Link: "/system/security",
		Over: "No address was banned in the last 24 hours."}, state: fine}
	var ips []string
	out := map[string]*finding{}
	var order []string
	for i := range bans {
		b := &bans[i]
		if !slices.Contains(ips, b.IP) {
			ips = append(ips, b.IP)
		}
		if b.Extension == "" || b.Domain == "" {
			continue
		}
		var e models.Extension
		if w.DB.Select("extensions.id", "extensions.extension", "extensions.tenant_id").Joins("JOIN tenants ON tenants.id = extensions.tenant_id AND tenants.deleted_at IS NULL").
			Where("LOWER(tenants.domain) = ? AND extensions.extension = ?", strings.ToLower(b.Domain), b.Extension).Limit(1).Find(&e).RowsAffected == 0 {
			continue
		}
		ref := fmt.Sprint(e.ID)
		if out[ref] == nil {
			order = append(order, ref)
			out[ref] = &finding{state: bad, Alert: models.Alert{TenantID: e.TenantID, Kind: models.AlertGuessing, Ref: ref, Title: "Wrong passwords for extension " + e.Extension,
				Text: fmt.Sprintf("%s was banned after %d failed tries to sign in as extension %s. If that is one of your own phones or apps, its password is wrong: correct it, and have your provider lift the ban. If not, someone is guessing.", b.IP, b.Failures, e.Extension),
				Link: "/admin/extensions", Over: fmt.Sprintf("No address was banned for extension %s in the last 24 hours.", e.Extension)}}
		}
	}
	if len(ips) > 0 {
		all.state = bad
		who := "1 address was"
		if len(ips) > 1 {
			who = fmt.Sprintf("%d addresses were", len(ips))
		}
		all.Text = fmt.Sprintf("%s banned in the last 24 hours after failed sign-ins or scans. The last was %s: %s.", who, bans[0].IP, strings.TrimSuffix(bans[0].Reason, "."))
		if len(order) > 0 {
			all.Text += " Some tried an extension that exists."
		}
	}
	found := []finding{all}
	for _, ref := range order {
		found = append(found, *out[ref])
	}
	return append(found, w.over(order)...), nil
}

// over are the extensions nobody was banned for lately.
func (w *Watcher) over(still []string) (out []finding) {
	var open []models.Alert
	w.DB.Where("kind = ? AND over_at IS NULL", models.AlertGuessing).Find(&open)
	for _, a := range open {
		if !slices.Contains(still, a.Ref) {
			out = append(out, finding{Alert: a, state: fine})
		}
	}
	return out
}

// length is a number of seconds in words.
func length(sec int) string {
	if sec < 120 {
		return fmt.Sprintf("%d seconds", sec)
	}
	if sec%60 == 0 || sec >= 600 {
		return fmt.Sprintf("%d minutes", sec/60)
	}
	return fmt.Sprintf("%d min %d s", sec/60, sec%60)
}
