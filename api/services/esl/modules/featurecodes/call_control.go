package featurecodes

import (
	"callsign/models"
	"fmt"
	"strings"

	log "github.com/sirupsen/logrus"
)

// handlePickup answers a ringing call: in the caller's pickup group, or at
// one extension.
func handlePickup(ctx *ExecutionContext) {
	if ctx.Function == models.FnPickupGroup {
		// The group is keyed by the caller's own extension, so it must be
		// the one they signed in as.
		if ctx.AuthExt == "" {
			ctx.Conn.Execute("playback", promptNotAuthorized, true)
			return
		}
		ctx.Conn.Execute("pickup", fmt.Sprintf("%s@%s", ctx.AuthExt, ctx.Domain), true)
		log.Info("Group pickup")
		return
	}
	ext := ctx.target("extension", promptEnterExt, 10)
	if ext == "" {
		ctx.Conn.Execute("playback", promptInvalid, true)
		return
	}
	ctx.Conn.Execute("intercept", fmt.Sprintf("-bleg %s@%s", ext, ctx.Domain), true)
	log.WithField("target", ext).Info("Directed pickup")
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
