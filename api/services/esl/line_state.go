package esl

import (
	"strings"

	"callsign/models"
)

// LineState asks the switch how the tenant's extensions are now, for call
// handling conditions. What it answers is kept for as long as the returned
// function is, which is one call at one point.
func (m *Manager) LineState(domain string) models.LineState {
	if m == nil || domain == "" {
		return nil
	}
	state := lineState(m.API, domain, func(e *models.Extension) ([]string, error) {
		eps, err := models.ExtensionEndpoints(m.DB, e)
		users := []string{e.Extension}
		for _, x := range eps {
			if x.RegistrationUser != "" && x.RegistrationUser != e.Extension {
				users = append(users, x.RegistrationUser)
			}
		}
		return users, err
	})
	return func(e *models.Extension) (signedIn, onCall, ok bool) {
		signedIn, onCall, ok = state(e)
		if ok && !signedIn { // an app that rings while it's closed can be reached
			eps, err := models.ExtensionEndpoints(m.DB, e)
			signedIn = err == nil && len(models.WakeLegs(eps)) > 0
		}
		return signedIn, onCall, ok
	}
}

func lineState(api func(string) (string, error), domain string, usersOf func(*models.Extension) ([]string, error)) models.LineState {
	channels := ""
	return func(e *models.Extension) (signedIn, onCall, ok bool) {
		if channels == "" {
			out, err := api("show channels as json")
			if err != nil || !strings.HasPrefix(strings.TrimSpace(out), "{") {
				return false, false, false
			}
			channels = out
		}
		onCall = len(ExtensionLegs(channels, e.Extension, domain)) > 0
		users, err := usersOf(e)
		if err != nil {
			return false, false, false
		}
		for _, u := range users {
			if strings.ContainsAny(u, " \t\r\n") {
				continue
			}
			out, err := api("sofia_contact */" + u + "@" + domain)
			if err != nil {
				return false, false, false
			}
			if strings.HasPrefix(strings.TrimSpace(out), "sofia/") {
				return true, onCall, true
			}
		}
		// Someone on a call is there, even if the phone has just signed out.
		return onCall, onCall, true
	}
}
