package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"callsign/models"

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

// SwitchCommand runs a command on the switch; an error means it wasn't run.
func (h *Handler) SwitchCommand(cmd string) (string, error) {
	if !fsConnected(h) {
		return "", errors.New("the switch isn't connected")
	}
	return fsAPIFunc(h, cmd)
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
	h.trunksChanged()
	if models.ThisServer() != "" && old != new {
		return // each server brings its own switch up to date (trunks.Sync)
	}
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

// Timings for profile restarts; replaced in tests.
var (
	profilePollInterval = time.Second
	// profileStopWait is how long a stopped profile may take to go: its
	// calls hang up and its sockets close first.
	profileStopWait = 20 * time.Second
	// profileBindWindow is how long a started profile may take to appear.
	// FreeSWITCH lists it only once it has bound its ports, retrying while
	// they are in use: 3 attempts, 5 seconds apart, then it gives up.
	profileBindWindow = 15 * time.Second
)

// profileChanges tracks profile changes still being applied, for tests.
var profileChanges sync.WaitGroup

// profileStartAttempts is how many times a profile is started before a
// restart gives up.
const profileStartAttempts = 3

// profileListed reports whether "sofia status" lists the profile.
func (h *Handler) profileListed(name string) (bool, error) {
	out, err := fsAPIFunc(h, "sofia status")
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(line, "\t")
		if len(f) >= 2 && strings.TrimSpace(f[0]) == name && strings.TrimSpace(f[1]) == "profile" {
			return true, nil
		}
	}
	return false, nil
}

// waitProfileGone waits for a stopping profile to leave "sofia status".
// Starting one on the same ports before then fails to bind.
func (h *Handler) waitProfileGone(name string) bool {
	deadline := time.Now().Add(profileStopWait)
	for {
		if listed, err := h.profileListed(name); err != nil || !listed {
			return err == nil
		}
		if time.Now().After(deadline) {
			return false
		}
		profileRetrySleep(profilePollInterval)
	}
}

// profileComesUp reports whether a just-started profile appears in
// "sofia status" within the bind window, and is still there a poll later.
// It is not listed while FreeSWITCH retries binding, so starting it again
// before the window ends would race those retries.
func (h *Handler) profileComesUp(name string) bool {
	deadline := time.Now().Add(profileBindWindow)
	seen := 0
	for {
		listed, err := h.profileListed(name)
		if err != nil {
			return false
		}
		if !listed {
			seen = 0
		} else if seen++; seen >= 2 {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		profileRetrySleep(profilePollInterval)
	}
}

// startProfile starts a profile and checks that it stays up, starting it
// again if its ports were still in use. FreeSWITCH answers "started
// successfully" even when it then fails to bind.
func (h *Handler) startProfile(name string) error {
	for attempt := 1; attempt <= profileStartAttempts; attempt++ {
		if _, err := h.sofiaAPI(fmt.Sprintf("sofia profile %s start", name)); err != nil {
			return err
		}
		if h.profileComesUp(name) {
			return nil
		}
		log.WithField("profile", name).Warnf("Profile did not come up within %s (attempt %d); its ports may still be in use", profileBindWindow, attempt)
	}
	return fmt.Errorf("profile %s did not start: its ports may be in use by something else", name)
}

// restartProfile stops a profile, waits for it to go and starts it again,
// checking each step. "sofia profile X restart" does the same in one
// command but says nothing when the start fails, and leaves the profile
// stopped if its ports are slow to close.
func (h *Handler) restartProfile(name string) error {
	listed, err := h.profileListed(name)
	if err != nil {
		return err
	}
	if listed {
		h.stopProfile(name)
		if !h.waitProfileGone(name) {
			return fmt.Errorf("profile %s did not stop within %s", name, profileStopWait)
		}
	}
	h.sofiaAPI("reloadxml")
	return h.startProfile(name)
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
	profileChanges.Add(1)
	go func() {
		defer profileChanges.Done()
		if running && (!wantRunning || renamed) {
			h.stopProfile(old.Name)
			if renamed {
				// The new name usually takes over the same ports
				h.waitProfileGone(old.Name)
			}
		}
		// Re-read sofia.conf (profiles are included from sip_profiles/*.xml)
		h.sofiaAPI("reloadxml")
		switch {
		case wantRunning && (!running || renamed):
			if err := h.startProfile(new.Name); err != nil {
				log.WithError(err).Warn("SIP profile change: profile did not start")
			}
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
