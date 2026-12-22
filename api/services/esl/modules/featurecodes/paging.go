package featurecodes

import (
	"callsign/models"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	log "github.com/sirupsen/logrus"
)

// pageAnswerWait is how long a paged phone has to answer by itself. Auto
// answer is immediate; a phone that only rings is dropped after this.
const pageAnswerWait = 10

// handlePageGroup pages a group: the caller talks into a private
// conference, and every member's phone is dialled into it with
// auto-answer headers. It used to bridge to all members at once, so the
// first phone to answer took the page and the rest stopped ringing.
// Calls still being placed are cancelled when the page ends.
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
	if !found || !group.Enabled {
		models.LogCallStep(ctx.DB, ctx.TenantID, ctx.UUID, models.StepBlocked, "No such paging group", "")
		ctx.Conn.Execute("playback", promptInvalid, true)
		return
	}
	pageGroup(ctx, &group)
}

// pageGroup runs a page to group from the current call.
func pageGroup(ctx *ExecutionContext, group *models.PageGroup) {
	members := models.PageGroupMembers(ctx.DB, ctx.TenantID, group.ID)

	busy := map[string]bool{}
	if group.CheckBusy {
		if m := ctx.Service.Manager(); m != nil {
			if out, err := m.API("show channels as json"); err == nil {
				busy = busyExtensions(out, ctx.Domain, ctx.UUID)
			} else {
				log.WithError(err).Warn("Paging: can't list channels")
			}
		}
	}

	var paged, skipped []string
	for _, e := range members {
		switch {
		case e == ctx.AuthExt:
		case busy[e]:
			skipped = append(skipped, e)
		default:
			paged = append(paged, e)
		}
	}
	label := "Paging " + group.Name
	if len(paged) == 0 {
		detail := "the group has no members"
		if len(skipped) > 0 {
			detail = "everyone is on a call"
		}
		models.LogCallStep(ctx.DB, ctx.TenantID, ctx.UUID, models.StepBlocked, "Nobody to page in "+group.Name, detail)
		ctx.Conn.Execute("playback", promptCannotComplete, true)
		return
	}
	detail := fmt.Sprintf("%d phones: %s", len(paged), strings.Join(paged, ", "))
	if len(skipped) > 0 {
		detail += "; skipped (on a call): " + strings.Join(skipped, ", ")
	}
	models.LogCallStep(ctx.DB, ctx.TenantID, ctx.UUID, models.StepPage, label, detail)
	log.WithFields(log.Fields{"group": group.Name, "paged": paged, "skipped": skipped}).Info("Paging")

	m := ctx.Service.Manager()
	if m == nil {
		ctx.Conn.Execute("playback", promptCannotComplete, true)
		return
	}
	name, number := pageCallerID(ctx, group)
	room := "page-" + ctx.UUID
	vars := pageLegVars(ctx.Domain)
	// Quoted: the conference API splits its arguments on spaces.
	vars = append(vars, "origination_caller_id_name='"+name+"'", "origination_caller_id_number="+number,
		fmt.Sprintf("originate_timeout=%d", pageAnswerWait))
	if group.Mute {
		vars = append(vars, "conference_member_flags=mute")
	}

	// Each phone is dialled into the room once the caller is in it, with
	// its own UUID so that legs still ringing when the page ends can be
	// hung up (the conference doesn't cancel them).
	legs := make([]string, len(paged))
	for i := range legs {
		legs[i] = uuid.NewString()
	}
	go func() {
		for try := 0; try < 30; try++ {
			if out, err := m.API("conference " + room + " list count"); err == nil && !strings.Contains(out, "not found") {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		for i, e := range paged {
			v := append(append([]string{}, vars...), "origination_uuid="+legs[i])
			if _, err := m.API(fmt.Sprintf("conference %s bgdial {%s}user/%s@%s %s", room, strings.Join(v, ","), e, ctx.Domain, number)); err != nil {
				log.WithError(err).WithField("ext", e).Warn("Paging: dial failed")
			}
		}
	}()

	ctx.Conn.Execute("conference", room+"@default+flags{moderator|endconf}", true)
	for _, id := range legs {
		m.API("uuid_kill " + id)
	}
}

// pageLegVars are the variables each paged phone's call carries: auto
// answer (both the generic Call-Info and the Alert-Info most desk phones
// read), and no early media.
func pageLegVars(domain string) []string {
	return []string{
		"sip_auto_answer=true",
		"sip_h_Call-Info=<sip:" + domain + ">;answer-after=0",
		"sip_h_Alert-Info=<http://" + domain + ">;info=alert-autoanswer;delay=0",
		"ignore_early_media=true",
	}
}

// pageCallerID is what paged phones show: the group's caller ID if set,
// otherwise "Page: <group>" from the group's number.
func pageCallerID(ctx *ExecutionContext, g *models.PageGroup) (string, string) {
	name, number := g.CallerIDName, g.CallerIDNumber
	if name == "" {
		name = "Page " + g.Name
	}
	if number == "" {
		number = g.Extension
	}
	clean := strings.NewReplacer(",", " ", ":", " ", "{", "", "}", "", "'", "", "\"", "")
	return clean.Replace(name), clean.Replace(number)
}

// busyExtensions lists the extensions (presence_id ext@domain) that have
// an answered call, from FreeSWITCH's "show channels as json". The
// paging call itself is ignored.
func busyExtensions(channelsJSON, domain, ownUUID string) map[string]bool {
	var list struct {
		Rows []struct {
			UUID       string `json:"uuid"`
			CallState  string `json:"callstate"`
			PresenceID string `json:"presence_id"`
			CallUUID   string `json:"call_uuid"`
		} `json:"rows"`
	}
	busy := map[string]bool{}
	if json.Unmarshal([]byte(channelsJSON), &list) != nil {
		return busy
	}
	suffix := "@" + strings.ToLower(domain)
	for _, r := range list.Rows {
		if r.UUID == ownUUID || r.CallUUID == ownUUID || r.CallState != "ACTIVE" {
			continue
		}
		p := strings.ToLower(r.PresenceID)
		if strings.HasSuffix(p, suffix) {
			busy[strings.TrimSuffix(p, suffix)] = true
		}
	}
	return busy
}
