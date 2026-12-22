package featurecodes

import (
	"callsign/models"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	log "github.com/sirupsen/logrus"
)

// handlePickup answers a ringing call: one ringing at an extension in the
// caller's pickup group, or at one extension. It finds the ringing leg in
// FreeSWITCH and intercepts the caller on the other end, so the ringing
// stops and the call is bridged to whoever dialled the code.
func handlePickup(ctx *ExecutionContext) {
	var targets []string
	if ctx.Function == models.FnPickupGroup {
		// The group comes from the caller's own extension, so it must be
		// the one they signed in as.
		if ctx.AuthExt == "" {
			ctx.Conn.Execute("playback", promptNotAuthorized, true)
			return
		}
		targets = models.PickupTargets(ctx.DB, ctx.TenantID, ctx.AuthExt)
		if len(targets) == 0 {
			log.WithField("ext", ctx.AuthExt).Info("Group pickup: caller is in no pickup group")
			ctx.Conn.Execute("playback", promptCannotComplete, true)
			return
		}
	} else {
		ext := ctx.target("extension", promptEnterExt, 10)
		if ext == "" {
			ctx.Conn.Execute("playback", promptInvalid, true)
			return
		}
		targets = []string{ext}
	}

	leg := ""
	if m := ctx.Service.Manager(); m != nil {
		if out, err := m.API("show channels as json"); err == nil {
			leg = ringingLegFor(out, targets, ctx.Domain, ctx.UUID)
		} else {
			log.WithError(err).Warn("Pickup: can't list channels")
		}
	}
	if leg == "" {
		log.WithField("targets", targets).Info("Pickup: nothing ringing")
		ctx.Conn.Execute("playback", promptCannotComplete, true)
		return
	}
	log.WithFields(log.Fields{"targets": targets, "leg": leg}).Info("Pickup")
	// -bleg takes the ringing leg's partner, the caller, and hangs up the
	// ringing phone(s) with PICKED_OFF.
	ctx.Conn.Execute("intercept", "-bleg "+leg, true)
	// The caller is now bridged to this channel; closing the socket would
	// hang it up, so hold it until the call ends.
	<-ctx.Conn.Done()
}

// ringingLegFor picks, from FreeSWITCH's "show channels as json", the
// longest-ringing outbound leg to one of the extensions (matched by
// presence_id ext@domain). Legs of the caller's own call are skipped.
func ringingLegFor(channelsJSON string, exts []string, domain, ownUUID string) string {
	var list struct {
		Rows []struct {
			UUID       string `json:"uuid"`
			Direction  string `json:"direction"`
			CallState  string `json:"callstate"`
			PresenceID string `json:"presence_id"`
			CallUUID   string `json:"call_uuid"`
			Created    string `json:"created_epoch"`
		} `json:"rows"`
	}
	if json.Unmarshal([]byte(channelsJSON), &list) != nil {
		return ""
	}
	want := map[string]bool{}
	for _, e := range exts {
		want[strings.ToLower(e+"@"+domain)] = true
	}
	best, bestAt := "", int64(0)
	for _, r := range list.Rows {
		if r.Direction != "outbound" || r.UUID == ownUUID || r.CallUUID == ownUUID {
			continue
		}
		if r.CallState != "RINGING" && r.CallState != "EARLY" {
			continue
		}
		if !want[strings.ToLower(r.PresenceID)] {
			continue
		}
		at, _ := strconv.ParseInt(r.Created, 10, 64)
		if best == "" || at < bestAt {
			best, bestAt = r.UUID, at
		}
	}
	return best
}

// autoAnswer asks the called phone to answer on speaker.
func autoAnswer(ctx *ExecutionContext) {
	ctx.Conn.Execute("set", "sip_auto_answer=true", true)
	ctx.Conn.Execute("set", "sip_h_Alert-Info=<http://0.0.0.0>;info=alert-autoanswer;delay=0", true)
	ctx.Conn.Execute("set", "sip_h_Call-Info=<sip:0.0.0.0>;answer-after=0", true)
}

// handleIntercom calls an extension that answers automatically.
func handleIntercom(ctx *ExecutionContext) {
	ext := ctx.target("extension", promptEnterExt, 10)
	if ext == "" {
		ctx.Conn.Execute("playback", promptInvalid, true)
		return
	}
	autoAnswer(ctx)
	ctx.Conn.Execute("bridge", fmt.Sprintf("user/%s@%s", ext, ctx.Domain), true)
	log.WithField("target", ext).Info("Intercom call")
}

// handlePageGroup pages every phone of a paging group. The group is found
// by its extension; legacy codes name it by GroupID.
func handlePageGroup(ctx *ExecutionContext) {
	var group models.PageGroup
	found := false
	if number := ctx.target("group", promptEnterExt, 10); number != "" {
		found = ctx.DB.Where("tenant_id = ? AND extension = ?", ctx.TenantID, number).
			First(&group).Error == nil
	} else if gid := ctx.FeatureCode.GroupID; gid != nil {
		found = ctx.DB.Where("tenant_id = ? AND id = ?", ctx.TenantID, *gid).
			First(&group).Error == nil
	}
	if !found {
		ctx.Conn.Execute("playback", promptInvalid, true)
		return
	}

	var members []models.PageGroupDestination
	ctx.DB.Where("page_group_id = ?", group.ID).Find(&members)
	var legs []string
	for _, m := range members {
		if m.Destination != "" && m.Destination != ctx.AuthExt && m.Destination != ctx.CallerID {
			legs = append(legs, fmt.Sprintf("user/%s@%s", m.Destination, ctx.Domain))
		}
	}
	if len(legs) == 0 {
		ctx.Conn.Execute("playback", promptCannotComplete, true)
		return
	}
	autoAnswer(ctx)
	ctx.Conn.Execute("bridge", "{ignore_early_media=true}"+strings.Join(legs, ","), true)
}
