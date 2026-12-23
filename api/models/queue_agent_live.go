package models

import (
	"regexp"
	"strings"
)

var agentExtRe = regexp.MustCompile(`^[0-9A-Za-z_.+*#\-]{1,64}$`)

// ValidQueueName reports whether a queue can be named name. It goes into
// callcenter_config commands as "<name>@<tenant domain>", so an "@" could
// name another tenant's queue, and quotes or control characters could
// change how the command is read.
func ValidQueueName(name string) bool {
	return name != "" && !strings.ContainsAny(name, "@'\"\\|") &&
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
