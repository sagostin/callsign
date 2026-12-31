package handlers

import (
	"encoding/json"
	"strings"
)

// profileCounts is what goes on at one SIP profile. A number that couldn't
// be read is left out.
type profileCounts struct {
	Registrations *int `json:"registrations,omitempty"`
	Trunks        int  `json:"trunks"`
	Calls         *int `json:"calls,omitempty"`
}

// countProfiles counts for each running profile that "sofia status" lists.
// FreeSWITCH's own totals won't do: its registrations include phones that
// are long gone, and its number behind RUNNING is of call legs.
func (h *Handler) countProfiles(status string) map[string]*profileCounts {
	counts := map[string]*profileCounts{}
	trunks := map[string]int{}
	for line := range strings.Lines(status) {
		cols := strings.Split(line, "\t")
		if len(cols) < 4 {
			continue
		}
		name := strings.TrimSpace(cols[0])
		switch strings.TrimSpace(cols[1]) {
		case "profile":
			if strings.HasPrefix(strings.TrimSpace(cols[3]), "RUNNING") {
				counts[name] = &profileCounts{}
			}
		case "gateway": // profile::trunk
			if profile, _, ok := strings.Cut(name, "::"); ok {
				trunks[profile]++
			}
		}
	}

	calls := map[string]map[string]bool{}
	raw, err := fsAPIFunc(h, "show channels as json")
	var channels struct {
		Rows []struct {
			UUID     string `json:"uuid"`
			CallUUID string `json:"call_uuid"`
			Name     string `json:"name"` // sofia/internal/1001@one.example
		} `json:"rows"`
	}
	known := err == nil && json.Unmarshal([]byte(raw), &channels) == nil
	for _, ch := range channels.Rows {
		parts := strings.SplitN(ch.Name, "/", 3)
		if len(parts) < 3 || parts[0] != "sofia" {
			continue
		}
		call := ch.CallUUID
		if call == "" {
			call = ch.UUID
		}
		if calls[parts[1]] == nil {
			calls[parts[1]] = map[string]bool{}
		}
		calls[parts[1]][call] = true
	}

	for name, c := range counts {
		c.Trunks = trunks[name]
		if known {
			n := len(calls[name])
			c.Calls = &n
		}
		if regs, ok := h.registrationsOn(name); ok {
			n := 0
			for i := range regs {
				if !regs[i].over(regGrace) {
					n++
				}
			}
			c.Registrations = &n
		}
	}
	return counts
}
