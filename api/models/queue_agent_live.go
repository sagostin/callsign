package models

import (
	"fmt"
	"regexp"
	"strings"
)

var agentExtRe = regexp.MustCompile(`^[0-9A-Za-z_.+*#\-]{1,64}$`)

// ValidQueueName reports whether a queue can be named name. It goes into
// callcenter_config commands as "<name>@<tenant domain>", so an "@" could
// name another tenant's queue, and quotes or control characters could
// change how the command is read.
func ValidQueueName(name string) bool {
	return name != "" && !strings.ContainsAny(name, "@'\"\\|") && !skillSuffix.MatchString(name) &&
		strings.IndexFunc(name, func(r rune) bool { return r < ' ' || r == 0x7f }) < 0
}

// LiveContact is the dial string mod_callcenter gets for the agent: always
// the agent's own extension. ok is false when the row must not reach
// FreeSWITCH at all, because its name isn't an extension of domain (the
// row's tenant). Rows could once be saved with any name and contact, so
// what is stored is not trusted here.
func (a QueueAgent) LiveContact(domain string) (contact string, ok bool) {
	ext, dom, found := strings.Cut(a.AgentName, "@")
	if !found || domain == "" || dom != domain || !agentExtRe.MatchString(ext) {
		return "", false
	}
	return "user/" + a.AgentName, true
}

// LiveStatus is the agent's status if it is one mod_callcenter knows,
// otherwise Logged Out.
func (a QueueAgent) LiveStatus() AgentStatus {
	switch a.Status {
	case AgentStatusAvailable, AgentStatusOnBreak, AgentStatusLoggedOut, AgentStatusAvailableOnDemand:
		return a.Status
	}
	return AgentStatusLoggedOut
}

// AgentTimings are an agent's settings in mod_callcenter: the seconds
// before they are offered another call, and how many calls they may miss in
// a row before they are put on break (0 = any).
type AgentTimings struct {
	WrapUp, Reject, Busy, NoAnswer int
	MaxNoAnswer                    int
}

// TimingsByAgent works out each agent's timings from the queues they serve
// (with Agents loaded). mod_callcenter keeps one set per agent, so somebody
// in several queues gets the longest delays and the lowest limit.
func TimingsByAgent(queues []Queue) map[string]AgentTimings {
	out := map[string]AgentTimings{}
	for _, q := range queues {
		if !q.Enabled {
			continue
		}
		for _, a := range q.Agents {
			t := out[a.AgentName]
			t.WrapUp = max(t.WrapUp, q.WrapUpTime)
			t.Reject = max(t.Reject, q.RejectDelayTime)
			t.Busy = max(t.Busy, q.BusyDelayTime)
			t.NoAnswer = max(t.NoAnswer, q.NoAnswerDelayTime)
			if q.MaxNoAnswer > 0 && (t.MaxNoAnswer == 0 || q.MaxNoAnswer < t.MaxNoAnswer) {
				t.MaxNoAnswer = q.MaxNoAnswer
			}
			out[a.AgentName] = t
		}
	}
	return out
}

// Commands set t on the switch for agent. have is their "agent list" row,
// if known: what already matches is left out.
func (t AgentTimings) Commands(agent string, have map[string]string) []string {
	var cmds []string
	for _, s := range []struct {
		name  string
		value int
	}{
		{"wrap_up_time", t.WrapUp}, {"reject_delay_time", t.Reject}, {"busy_delay_time", t.Busy},
		{"no_answer_delay_time", t.NoAnswer}, {"max_no_answer", t.MaxNoAnswer},
	} {
		if have[s.name] != fmt.Sprint(s.value) {
			cmds = append(cmds, fmt.Sprintf("callcenter_config agent set %s %s %d", s.name, agent, s.value))
		}
	}
	return cmds
}
