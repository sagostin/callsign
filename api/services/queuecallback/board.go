package queuecallback

import (
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"callsign/models"

	"gorm.io/gorm"
)

// What an agent is doing now.
const (
	AgentSignedOut = "signed_out"
	AgentOnBreak   = "break"
	AgentReady     = "ready"      // the next caller can ring them
	AgentRinging   = "ringing"    // being offered a caller
	AgentTalking   = "talking"    // with one of a queue's callers
	AgentWrapUp    = "wrap_up"    // just finished one
	AgentHeld      = "held"       // didn't take one, and isn't offered another for a while
	AgentOtherCall = "other_call" // on a call that isn't from a queue
	AgentUnknown   = "unknown"
)

// WaitingCaller is someone in a queue no agent has answered.
type WaitingCaller struct {
	Number string `json:"number"`
	Name   string `json:"name"`
	Waited int64  `json:"waited"` // seconds
	// Priority is "high" or "urgent", "" for everyone else, and Skill the name
	// of the one they need.
	Priority string `json:"priority,omitempty"`
	Skill    string `json:"skill,omitempty"`
}

// LiveAgent is an agent as FreeSWITCH sees them.
type LiveAgent struct {
	Name    string // ext@domain
	State   string
	For     int64 // seconds in State, -1 when not known
	ReadyIn int64 // seconds until they are offered callers again (wrap_up and held)
}

type commander interface{ API(string) (string, error) }

// list runs a mod_callcenter list command.
func list(s commander, cmd string) ([]map[string]string, error) {
	out, err := s.API("callcenter_config " + cmd)
	if err == nil && strings.HasPrefix(strings.TrimSpace(out), "-") {
		err = errors.New(strings.TrimSpace(out))
	}
	if err != nil {
		return nil, err
	}
	return table(out), nil
}

// Agents is every agent on the switch, by name, as "agent list" shows them.
func Agents(s commander) (map[string]map[string]string, error) {
	rows, err := list(s, "agent list")
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]string{}
	for _, r := range rows {
		out[r["name"]] = r
	}
	return out, nil
}

// PhonesInUse are the extensions (ext@domain) with a call up.
func PhonesInUse(s commander) (map[string]bool, error) {
	out, err := s.API("show channels as json")
	if err != nil {
		return nil, err
	}
	in, ok := phonesInUse(out)
	if !ok {
		return nil, errors.New("unreadable channel list")
	}
	return in, nil
}

// Look is who waits in a queue, in the order they are answered, and what its
// agents are doing. queues are what it is on the switch (Queue.SwitchQueues),
// itself first.
func Look(s commander, queues []models.SwitchQueue, domain string, inUse map[string]bool, now time.Time) ([]WaitingCaller, []LiveAgent, error) {
	main := models.SwitchQueueName(queues[0].Name, domain)
	rows, err := list(s, "queue list agents "+main)
	if err != nil {
		return nil, nil, err
	}
	type place struct {
		WaitingCaller
		score int64
	}
	var line []place
	for i, q := range queues {
		members, err := list(s, "queue list members "+models.SwitchQueueName(q.Name, domain))
		if err != nil {
			if i == 0 {
				return nil, nil, err
			}
			continue // just added, and not on the switch yet
		}
		for _, m := range members {
			if !stillWaiting(m) {
				continue
			}
			base := epoch(m, "base_score")
			p := place{WaitingCaller{Number: m["cid_number"], Name: m["cid_name"], Priority: models.PriorityOfScore(base)}, base}
			if q.Skill != nil {
				p.Skill = q.Skill.Name
			}
			if at := epoch(m, "joined_epoch"); at > 0 {
				p.Waited = max(now.Unix()-at, 0)
			}
			p.score += p.Waited
			line = append(line, p)
		}
	}
	sort.SliceStable(line, func(i, j int) bool { return line[i].score > line[j].score })
	callers := make([]WaitingCaller, len(line))
	for i, p := range line {
		callers[i] = p.WaitingCaller
	}
	agents := make([]LiveAgent, 0, len(rows))
	for _, a := range rows {
		agents = append(agents, liveAgent(a, inUse, now.Unix()))
	}
	return callers, agents, nil
}

// LongestWait is the longest anyone has waited, in seconds.
func LongestWait(callers []WaitingCaller) (longest int64) {
	for _, c := range callers {
		longest = max(longest, c.Waited)
	}
	return longest
}

func stillWaiting(member map[string]string) bool {
	return member["state"] == "Waiting" || member["state"] == "Trying"
}

func epoch(row map[string]string, col string) int64 {
	v, _ := strconv.ParseInt(row[col], 10, 64)
	return v
}

func liveAgent(a map[string]string, inUse map[string]bool, now int64) LiveAgent {
	l := LiveAgent{Name: a["name"], For: -1}
	since := func(at int64) {
		if at > 0 {
			l.For = max(now-at, 0)
		}
	}
	changed, ended := epoch(a, "last_status_change"), epoch(a, "last_bridge_end")
	wrapped := ended + epoch(a, "wrap_up_time")
	status := models.AgentStatus(a["status"])
	switch {
	// A call goes on when they sign out or take a break during it.
	case a["state"] == string(models.AgentStateInCall):
		l.State = AgentTalking
		since(epoch(a, "last_bridge_start"))
	case a["state"] == string(models.AgentStateReceiving):
		l.State = AgentRinging
		since(epoch(a, "last_offered_call"))
	case status == models.AgentStatusLoggedOut:
		l.State = AgentSignedOut
		since(changed)
	case status == models.AgentStatusOnBreak:
		l.State = AgentOnBreak
		since(changed)
	case inUse[l.Name]:
		l.State = AgentOtherCall
	case ended > 0 && wrapped > now:
		l.State, l.ReadyIn = AgentWrapUp, wrapped-now
		since(ended)
	case epoch(a, "ready_time") > now:
		l.State, l.ReadyIn = AgentHeld, epoch(a, "ready_time")-now
	case freeAgent(a, now):
		l.State = AgentReady
		since(max(changed, ended))
	default:
		l.State = AgentUnknown
	}
	return l
}

// Why a callback can't be cancelled.
var (
	ErrNotFound = errors.New("callback not found")
	ErrStarted  = errors.New("the callback is under way or has ended")
)

// Cancel ends a callback that waits for an agent or its next try. One being
// rung is left alone: the person may already be answering.
func Cancel(db *gorm.DB, tenantID, queueID, id uint, by string, now time.Time) error {
	mine := func() *gorm.DB {
		return db.Model(&models.QueueCallback{}).Where("id = ? AND queue_id = ? AND tenant_id = ?", id, queueID, tenantID)
	}
	// The worker starts a call only from pending too, so one of the two wins.
	res := mine().Where("status = ?", models.CallbackPending).Updates(final(models.CallbackCancelled, "Cancelled by "+by, now))
	if res.Error != nil || res.RowsAffected > 0 {
		return res.Error
	}
	var n int64
	if err := mine().Count(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return ErrStarted
}
