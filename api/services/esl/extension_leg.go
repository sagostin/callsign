package esl

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
)

type extensionLeg struct {
	id, state string
	up        bool // answered, on hold or not
	at        int64
}

// extensionLegs are an extension's own legs in FreeSWITCH's "show channels
// as json" (presence_id ext@domain), answered ones first, then newest first.
// With apps, also calls placed from its browser and app sign-ins, whose
// presence is web_<ext>_<id> or app_<ext>_<id>
// (models.GenerateRegistrationUser).
func extensionLegs(channelsJSON, ext, domain string, apps bool) []extensionLeg {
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
		return nil
	}
	ext, domain = strings.ToLower(ext), strings.ToLower(domain)
	mine := func(presence string) bool {
		user, dom, _ := strings.Cut(strings.ToLower(presence), "@")
		return dom == domain && (user == ext ||
			apps && (strings.HasPrefix(user, "web_"+ext+"_") || strings.HasPrefix(user, "app_"+ext+"_")))
	}
	var legs []extensionLeg
	for _, r := range list.Rows {
		// A loopback channel is the system's, not a phone's.
		if !mine(r.PresenceID) || strings.HasPrefix(r.Name, "loopback/") {
			continue
		}
		l := extensionLeg{id: r.UUID, state: r.CallState}
		switch r.CallState {
		case "ACTIVE", "HELD", "UNHELD":
			l.up = true
		case "DIALING", "RINGING", "EARLY", "RING_WAIT":
		default:
			continue
		}
		l.at, _ = strconv.ParseInt(r.Created, 10, 64)
		legs = append(legs, l)
	}
	sort.SliceStable(legs, func(i, j int) bool {
		if legs[i].up != legs[j].up {
			return legs[i].up
		}
		return legs[i].at > legs[j].at
	})
	return legs
}

// ExtensionLeg is an extension's newest answered leg, on hold or not, else
// its newest one still ringing or dialing, with its call state. "" when it
// has none. It's for desk phones, so it leaves out calls placed from the
// extension's browser and apps.
func ExtensionLeg(channelsJSON, ext, domain string) (leg, state string) {
	if legs := extensionLegs(channelsJSON, ext, domain, false); len(legs) > 0 {
		return legs[0].id, legs[0].state
	}
	return "", ""
}

// ExtensionLegs are all of an extension's answered legs, its browser and apps
// included, newest first.
func ExtensionLegs(channelsJSON, ext, domain string) []string {
	var out []string
	for _, l := range extensionLegs(channelsJSON, ext, domain, true) {
		if l.up {
			out = append(out, l.id)
		}
	}
	return out
}
