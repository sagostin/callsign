package handlers

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	log "github.com/sirupsen/logrus"
)

// FreeSWITCH apply sequences for gateway and SIP profile changes.
//
// sofia applies changes only through specific commands:
//   - "sofia profile P rescan" ADDS gateways that are new in the config. It
//     does not change or remove gateways that are already loaded.
//   - "sofia profile P killgw G" removes a loaded gateway; a following rescan
//     loads it again from current config. So an edit is killgw + rescan.
//   - A new profile needs "start", a removed or disabled one "stop".
//   - Most profile settings (ports, IPs, TLS, codecs) only apply on
//     "restart", which drops that profile's calls and registrations, so it is
//     left to the admin (the API reports restart_required).
// Commands run in order, synchronously, in the background, so a killgw has
// finished before the rescan that re-adds the gateway.

// sofiaNameRe limits gateway and profile names to characters that are safe in
// ESL command lines and file names (a newline in a name would inject a
// second ESL command).
var sofiaNameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

func validSofiaName(kind, name string) error {
	if !sofiaNameRe.MatchString(name) {
		return fmt.Errorf("invalid %s name %q: use letters, digits, '_', '-' or '.' (max 64)", kind, name)
	}
	return nil
}

type gatewayRef struct {
	Name    string
	Profile string
}

func profileOrDefault(p string) string {
	if p == "" {
		return "external"
	}
	return p
}

// fsAPIFunc runs a FreeSWITCH API command; replaced in tests.
var fsAPIFunc = func(h *Handler, cmd string) (string, error) { return h.ESLManager.API(cmd) }

// fsConnected reports whether commands can be sent; replaced in tests.
var fsConnected = func(h *Handler) bool { return h.ESLManager != nil && h.ESLManager.IsConnected() }

// sofiaAPI runs one synchronous FreeSWITCH API command.
func (h *Handler) sofiaAPI(cmd string) (string, error) {
	out, err := fsAPIFunc(h, cmd)
	if err == nil && strings.HasPrefix(strings.TrimSpace(out), "-ERR") {
		err = fmt.Errorf("%s", strings.TrimSpace(out))
	}
	if err != nil {
		log.WithError(err).WithField("cmd", cmd).Warn("FreeSWITCH command failed")
	} else {
		log.WithField("cmd", cmd).Debug("FreeSWITCH command ok")
	}
	return out, err
}

func (h *Handler) eslReady(what string) bool {
	if !fsConnected(h) {
		log.Warnf("%s: FreeSWITCH ESL not connected; change saved but not applied (it applies on the next profile start/rescan)", what)
		return false
	}
	return true
}

// applyGatewayChange makes FreeSWITCH match a gateway create (old == nil),
// update, or delete (new == nil).
func (h *Handler) applyGatewayChange(old, new *gatewayRef) {
	h.flushXMLCache()
	if !h.eslReady("gateway change") {
		return
	}
	go func() {
		if old != nil {
			h.sofiaAPI(fmt.Sprintf("sofia profile %s killgw %s", old.Profile, old.Name))
			h.waitGatewayGone(old.Name)
		}
		if new != nil {
			h.sofiaAPI(fmt.Sprintf("sofia profile %s rescan", new.Profile))
		}
	}()
}

// waitGatewayGone polls until sofia has reaped a killed gateway, so the
// rescan that follows loads it fresh instead of skipping an existing name.
func (h *Handler) waitGatewayGone(name string) {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		out, err := fsAPIFunc(h, "sofia status gateway "+name)
		if err != nil || strings.Contains(out, "Invalid Gateway") {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	log.WithField("gateway", name).Warn("Gateway still present 5s after killgw; rescanning anyway")
}

// sofiaTooYoungRe matches sofia's refusal to stop or restart a profile that
// has been up for less than 10 seconds. It is not an -ERR reply, so without
// this the stop is silently skipped and the profile keeps running.
var sofiaTooYoungRe = regexp.MustCompile(`must be up for at least \d+ seconds[^\n]*\n?\s*Please wait (\d+) seconds?`)

// profileRetrySleep is replaced in tests.
var profileRetrySleep = time.Sleep

// stopProfile stops a sofia profile, waiting out the "up for at least 10
// seconds" guard if needed.
func (h *Handler) stopProfile(name string) {
	cmd := fmt.Sprintf("sofia profile %s stop", name)
	for attempt := 0; attempt < 3; attempt++ {
		out, err := h.sofiaAPI(cmd)
		if err != nil {
			return
		}
		m := sofiaTooYoungRe.FindStringSubmatch(out)
		if m == nil {
			return
		}
		wait, _ := strconv.Atoi(m[1])
		log.WithField("profile", name).Infof("Profile started recently; stopping it in %ds", wait+1)
		profileRetrySleep(time.Duration(wait+1) * time.Second)
	}
	log.WithField("profile", name).Warn("Profile did not stop; stop it from the SIP profiles page")
}

type profileRef struct {
	Name    string
	Enabled bool
}

// applyProfileChange makes FreeSWITCH match a profile create (old == nil),
// update, or delete (new == nil). It returns true when the change needs a
// manual profile restart to take full effect.
func (h *Handler) applyProfileChange(old, new *profileRef) (restartRequired bool) {
	h.flushXMLCache()
	running := old != nil && old.Enabled
	wantRunning := new != nil && new.Enabled
	renamed := old != nil && new != nil && old.Name != new.Name

	// Settings changes on a profile that keeps running need a restart.
	restartRequired = running && wantRunning && !renamed

	if !h.eslReady("SIP profile change") {
		return restartRequired
	}
	go func() {
		if running && (!wantRunning || renamed) {
			h.stopProfile(old.Name)
		}
		// Re-read sofia.conf (profiles are included from sip_profiles/*.xml)
		h.sofiaAPI("reloadxml")
		switch {
		case wantRunning && (!running || renamed):
			h.sofiaAPI(fmt.Sprintf("sofia profile %s start", new.Name))
		case restartRequired:
			// Applies gateway/alias changes; the rest waits for a restart
			h.sofiaAPI(fmt.Sprintf("sofia profile %s rescan", new.Name))
		}
	}()
	return restartRequired
}

// jsonHasKey reports whether a JSON object body sets key at the top level, to
// tell an omitted bool (use the default) from an explicit false.
func jsonHasKey(body []byte, key string) bool {
	var m map[string]json.RawMessage
	if json.Unmarshal(body, &m) != nil {
		return false
	}
	_, ok := m[key]
	return ok
}
