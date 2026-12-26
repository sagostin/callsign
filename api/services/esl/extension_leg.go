package esl

import (
	"encoding/json"
	"strconv"
	"strings"
)

// ExtensionLeg finds an extension's own leg in FreeSWITCH's "show channels
// as json" (presence_id ext@domain): the newest answered one, on hold or
// not, else the newest one still ringing or dialing, with its call state. ""
// when it has none.
func ExtensionLeg(channelsJSON, ext, domain string) (leg, state string) {
	var list struct {
		Rows []struct {
			UUID       string `json:"uuid"`
			Name       string `json:"name"`
			CallState  string `json:"callstate"`
			PresenceID string `json:"presence_id"`
			Created    string `json:"created_epoch"`
		} `json:"rows"`
	}
	if ext == "" || json.Unmarshal([]byte(channelsJSON), &list) != nil {
		return "", ""
	}
	want := strings.ToLower(ext + "@" + domain)
	legUp, legAt := false, int64(0)
	for _, r := range list.Rows {
		// A loopback channel is the system's, not a phone's.
		if strings.ToLower(r.PresenceID) != want || strings.HasPrefix(r.Name, "loopback/") {
			continue
		}
		up := false
		switch r.CallState {
		case "ACTIVE", "HELD", "UNHELD":
			up = true
		case "DIALING", "RINGING", "EARLY", "RING_WAIT":
		default:
			continue
		}
		at, _ := strconv.ParseInt(r.Created, 10, 64)
		if leg == "" || (up && !legUp) || (up == legUp && at > legAt) {
			leg, state, legUp, legAt = r.UUID, r.CallState, up, at
		}
	}
	return leg, state
}
