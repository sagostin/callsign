package featurecodes

import (
	"encoding/json"
	"strconv"
	"strings"

	"callsign/models"

	log "github.com/sirupsen/logrus"
)

// handleMonitor listens to (*33), whispers on (*34) or barges into (*35)
// an extension's call. Only an extension with the Monitor calls
// permission may, and only on its own tenant's extensions. Each use is
// written to both calls' journeys, so call history shows who listened.
func handleMonitor(ctx *ExecutionContext) {
	step := func(uuid, kind, label, detail string) {
		models.LogCallStep(ctx.DB, ctx.TenantID, uuid, kind, label, detail)
	}
	if ctx.AuthExt == "" {
		ctx.Conn.Execute("playback", promptNotAuthorized, true)
		return
	}
	var me models.Extension
	if ctx.DB.Where("tenant_id = ? AND extension = ?", ctx.TenantID, ctx.AuthExt).First(&me).Error != nil ||
		!models.EffectivePermissionsOf(ctx.DB, &me).Monitor {
		log.WithField("ext", ctx.AuthExt).Info("Monitor: not permitted")
		step(ctx.UUID, models.StepBlocked, "Not allowed to monitor calls", "needs the Monitor calls permission")
		ctx.Conn.Execute("playback", promptNotAuthorized, true)
		return
	}

	target := ctx.target("extension", promptEnterExt, 10)
	who := models.ExtensionDisplayName(ctx.DB, ctx.TenantID, target)
	if target == "" || target == ctx.AuthExt || who == "" {
		ctx.Conn.Execute("playback", promptInvalid, true)
		return
	}

	leg, call := "", ""
	if m := ctx.Service.Manager(); m != nil {
		if out, err := m.API("show channels as json"); err == nil {
			leg, call = activeLegFor(out, target, ctx.Domain, ctx.UUID)
		} else {
			log.WithError(err).Warn("Monitor: can't list channels")
		}
	}
	if leg == "" {
		step(ctx.UUID, models.StepBlocked, who+" isn't on a call", "")
		ctx.Conn.Execute("playback", promptCannotComplete, true)
		return
	}

	monitor := models.ExtensionDisplayName(ctx.DB, ctx.TenantID, ctx.AuthExt)
	var mode, app string
	switch ctx.Function {
	case models.FnMonitorWhisper:
		mode, app = "whispering to "+who, "eavesdrop"
		ctx.Conn.Execute("set", "eavesdrop_enable_dtmf=false", true)
		ctx.Conn.Execute("set", "eavesdrop_whisper_aleg=true", true) // the target's leg hears us
	case models.FnMonitorBarge:
		mode, app = "barged in", "three_way"
	default:
		mode, app = "listening", "eavesdrop"
		// 1: talk to the other party, 2: to the extension, 3: to both, 0: listen.
		ctx.Conn.Execute("set", "eavesdrop_enable_dtmf=true", true)
	}
	log.WithFields(log.Fields{"monitor": ctx.AuthExt, "target": target, "leg": leg, "mode": mode}).Info("Monitor: starting")
	step(ctx.UUID, models.StepMonitor, "Monitoring "+who+"'s call", mode)
	step(call, models.StepMonitor, "Monitored by "+monitor, mode)
	ctx.Conn.Execute(app, leg, true)
}

// activeLegFor finds, in FreeSWITCH's "show channels as json", the
// answered leg of ext's call (presence_id ext@domain) and the call it
// belongs to (its call_uuid: the call record's UUID). The monitor's own
// channel is skipped.
func activeLegFor(channelsJSON, ext, domain, ownUUID string) (leg, call string) {
	var list struct {
		Rows []struct {
			UUID       string `json:"uuid"`
			CallState  string `json:"callstate"`
			PresenceID string `json:"presence_id"`
			CallUUID   string `json:"call_uuid"`
			Created    string `json:"created_epoch"`
		} `json:"rows"`
	}
	if json.Unmarshal([]byte(channelsJSON), &list) != nil {
		return "", ""
	}
	want := strings.ToLower(ext + "@" + domain)
	newest := int64(-1)
	for _, r := range list.Rows {
		if r.UUID == ownUUID || r.CallUUID == ownUUID || r.CallState != "ACTIVE" || strings.ToLower(r.PresenceID) != want {
			continue
		}
		at, _ := strconv.ParseInt(r.Created, 10, 64)
		if at > newest {
			newest, leg, call = at, r.UUID, r.CallUUID
			if call == "" {
				call = r.UUID
			}
		}
	}
	return leg, call
}
