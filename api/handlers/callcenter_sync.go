package handlers

import (
	"callsign/models"
	"callsign/services/queuecallback"
	"fmt"
	"strconv"
	"strings"

	log "github.com/sirupsen/logrus"
)

// liveTier is one row of mod_callcenter's "tier list".
type liveTier struct {
	Level, Position int
}

// parseTierList reads "callcenter_config tier list" output
// (queue|agent|state|level|position) into the tiers of queue, by agent.
func parseTierList(out, queue string) map[string]liveTier {
	tiers := map[string]liveTier{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(strings.TrimSpace(line), "|")
		if len(f) < 5 || f[0] != queue {
			continue
		}
		lvl, err1 := strconv.Atoi(f[3])
		pos, err2 := strconv.Atoi(f[4])
		if err1 != nil || err2 != nil {
			continue
		}
		tiers[f[1]] = liveTier{lvl, pos}
	}
	return tiers
}

// syncQueueLive makes the running mod_callcenter match a saved queue: it
// reloads the queue's settings and adds, moves or removes its tiers. A
// queue save used to flush the XML cache only, so changes (tier rules,
// agents) didn't apply until FreeSWITCH restarted. Callers already
// waiting stay in the queue. oldName is the queue's previous name, if it
// was renamed; deleted queues pass enabled=false.
func (h *Handler) syncQueueLive(tenantID, queueID uint, oldName string) {
	var tenant models.Tenant
	if h.DB.Select("id", "domain").First(&tenant, tenantID).Error != nil {
		return
	}
	h.syncTenantQueue(tenant, queueID, oldName)
}

// syncTenantQueue is syncQueueLive for a tenant that may be gone.
func (h *Handler) syncTenantQueue(tenant models.Tenant, queueID uint, oldName string) {
	if h.ESLManager == nil || !h.ESLManager.IsConnected() {
		return
	}
	tenantID := tenant.ID
	api := func(cmd string) string {
		out, err := h.ESLManager.API(cmd)
		if err != nil {
			log.Warnf("callcenter: %s: %v", cmd, err)
		}
		return out
	}

	// Agents' delays follow all their queues, so leaving this one, or it
	// being turned off, can change them too.
	defer h.syncAgentTimings(&tenant, api)

	var q models.Queue
	found := h.DB.Preload("Agents").Where("id = ? AND tenant_id = ?", queueID, tenantID).First(&q).Error == nil &&
		models.Elsewhere(h.DB, tenantID) == "" // it moved to another server
	if models.ValidQueueName(oldName) && (!found || oldName != q.Name) {
		h.dropQueueLive(oldName, tenant.Domain, api)
	}
	if !found {
		return
	}
	if !models.ValidQueueName(q.Name) {
		log.Warnf("callcenter: queue %d has an unusable name %q: rename it", q.ID, q.Name)
		return
	}
	on := q.Enabled && models.ModuleEnabled(h.DB, tenantID, models.ModuleCallCenter)
	skills, err := models.QueueSkills(h.DB, tenantID)
	if err != nil {
		log.Warnf("callcenter: skills of tenant %d: %v", tenantID, err)
		return
	}
	queues := q.SwitchQueues(skills, tenant.Domain)
	// The queues of skills nobody in it has any more go.
	kept := map[string]bool{}
	for _, sq := range queues {
		kept[sq.Name] = on
	}
	for _, name := range skillQueuesLive(api("callcenter_config queue list"), q.Name, tenant.Domain) {
		if !kept[name] {
			h.dropSwitchQueue(name, tenant.Domain, api)
		}
	}
	if !on {
		api("callcenter_config queue unload " + models.SwitchQueueName(q.Name, tenant.Domain))
		return
	}

	known := api("callcenter_config agent list")
	for _, a := range q.Agents {
		contact, ok := a.LiveContact(tenant.Domain)
		if !ok {
			log.Warnf("callcenter: agent row %d is named %q, not an extension of %s: left out", a.ID, a.AgentName, tenant.Domain)
			continue
		}
		if !strings.Contains(known, "\n"+a.AgentName+"|") {
			// A new agent starts with its saved status (normally Logged Out).
			api(fmt.Sprintf("callcenter_config agent add %s callback", a.AgentName))
			api(fmt.Sprintf("callcenter_config agent set status %s '%s'", a.AgentName, a.LiveStatus()))
		}
		api(fmt.Sprintf("callcenter_config agent set contact %s %s", a.AgentName, contact))
	}
	for _, sq := range queues {
		// full is the name as an argument; lists show it without quotes.
		full := models.SwitchQueueName(sq.Name, tenant.Domain)
		if out := api("callcenter_config queue reload " + full); !strings.HasPrefix(strings.TrimSpace(out), "+OK") {
			api("callcenter_config queue load " + full)
		}
		live := parseTierList(api("callcenter_config tier list"), sq.Name+"@"+tenant.Domain)
		want := map[string]bool{}
		for _, w := range sq.Tiers {
			want[w.Agent] = true
			t, ok := live[w.Agent]
			switch {
			case !ok:
				api(fmt.Sprintf("callcenter_config tier add %s %s %d %d", full, w.Agent, w.Level, w.Position))
			case t.Level != w.Level || t.Position != w.Position:
				api(fmt.Sprintf("callcenter_config tier set level %s %s %d", full, w.Agent, w.Level))
				api(fmt.Sprintf("callcenter_config tier set position %s %s %d", full, w.Agent, w.Position))
			}
		}
		for agent := range live {
			if !want[agent] {
				api(fmt.Sprintf("callcenter_config tier del %s %s", full, agent))
				h.dropIdleAgent(agent, api)
			}
		}
	}
}

// skillQueuesLive are the queues the switch has for a queue's skills, from
// "queue list", without their domain.
func skillQueuesLive(out, queue, domain string) (names []string) {
	for _, line := range strings.Split(out, "\n") {
		full, _, _ := strings.Cut(strings.TrimSpace(line), "|")
		if name, ok := strings.CutSuffix(full, "@"+domain); ok && models.IsSkillQueue(name, queue) {
			names = append(names, name)
		}
	}
	return names
}

// syncTenantSkills makes every queue of a tenant on the switch follow its
// skills.
func (h *Handler) syncTenantSkills(tenantID uint) {
	var ids []uint
	h.DB.Model(&models.Queue{}).Where("tenant_id = ?", tenantID).Order("id").Pluck("id", &ids)
	for _, id := range ids {
		h.syncQueueLive(tenantID, id, "")
	}
}

// dropQueueLive takes a queue that isn't called this any more, and those of
// its skills, off the switch.
func (h *Handler) dropQueueLive(name, domain string, api func(string) string) {
	for _, skill := range skillQueuesLive(api("callcenter_config queue list"), name, domain) {
		h.dropSwitchQueue(skill, domain, api)
	}
	h.dropSwitchQueue(name, domain, api)
}

func (h *Handler) dropSwitchQueue(name, domain string, api func(string) string) {
	full := models.SwitchQueueName(name, domain)
	api("callcenter_config queue unload " + full)
	for agent := range parseTierList(api("callcenter_config tier list"), name+"@"+domain) {
		api(fmt.Sprintf("callcenter_config tier del %s %s", full, agent))
		h.dropIdleAgent(agent, api)
	}
}

// dropIdleAgent removes an agent left in no queue from mod_callcenter too.
func (h *Handler) dropIdleAgent(agent string, api func(string) string) {
	var n int64
	models.Here(h.DB, "tenant_id").Model(&models.QueueAgent{}).Where("agent_name = ?", agent).Count(&n)
	if n == 0 {
		api("callcenter_config agent del " + agent)
	}
}

// syncAgentTimings gives a tenant's agents on the switch the delays their
// queues ask for.
func (h *Handler) syncAgentTimings(tenant *models.Tenant, api func(string) string) {
	have, err := queuecallback.Agents(h.ESLManager)
	if err != nil {
		log.Warnf("callcenter: agent list: %v", err)
		return
	}
	var queues []models.Queue
	if err := h.DB.Preload("Agents").Where("tenant_id = ? AND enabled = ?", tenant.ID, true).Find(&queues).Error; err != nil {
		log.Warnf("callcenter: agent delays: %v", err)
		return
	}
	for name, t := range models.TimingsByAgent(queues) {
		if _, ok := (models.QueueAgent{AgentName: name}).LiveContact(tenant.Domain); !ok || have[name] == nil {
			continue
		}
		for _, cmd := range t.Commands(name, have[name]) {
			api(cmd)
		}
	}
}

// reloadQueueMusic has the switch re-read queues that play the inherited
// hold music, after it changed: a tenant's, or everyone's (0). Callers
// waiting stay in the queue.
func (h *Handler) reloadQueueMusic(tenantID uint) {
	if h.ESLManager == nil || !h.ESLManager.IsConnected() {
		return
	}
	var rows []struct {
		ID       uint
		Name     string
		Domain   string
		TenantID uint
	}
	q := models.Here(h.DB, "queues.tenant_id").Model(&models.Queue{}).Select("queues.id, queues.name, tenants.domain, queues.tenant_id").
		Joins("JOIN tenants ON tenants.id = queues.tenant_id AND tenants.deleted_at IS NULL").
		Where("queues.enabled = ? AND COALESCE(queues.moh_sound, '') = ''", true)
	if tenantID != 0 {
		q = q.Where("queues.tenant_id = ?", tenantID)
	}
	if err := q.Scan(&rows).Error; err != nil {
		log.Warnf("callcenter: hold music: %v", err)
		return
	}
	for _, r := range rows {
		if models.ValidQueueName(r.Name) && models.ModuleEnabled(h.DB, r.TenantID, models.ModuleCallCenter) {
			for _, name := range h.switchNames(&models.Queue{ID: r.ID, TenantID: r.TenantID, Name: r.Name}, r.Domain) {
				if _, err := h.ESLManager.API("callcenter_config queue reload " + name); err != nil {
					log.Warnf("callcenter: hold music for %s: %v", r.Name, err)
				}
			}
		}
	}
}

// switchNames are a queue's names as arguments to mod_callcenter: its own, then
// those for its skills.
func (h *Handler) switchNames(q *models.Queue, domain string) []string {
	queues, err := models.LoadSwitchQueues(h.DB, q, domain)
	if err != nil {
		log.Warnf("callcenter: skills in %s: %v", q.Name, err)
		return []string{models.SwitchQueueName(q.Name, domain)}
	}
	names := make([]string, len(queues))
	for i, sq := range queues {
		names[i] = models.SwitchQueueName(sq.Name, domain)
	}
	return names
}
