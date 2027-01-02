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

	dropIdleAgent := func(agent string) { h.dropIdleAgent(agent, api) }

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
	// full is the name as an argument; lists show it without quotes.
	full := models.SwitchQueueName(q.Name, tenant.Domain)
	if !q.Enabled || !models.ModuleEnabled(h.DB, tenantID, models.ModuleCallCenter) {
		api("callcenter_config queue unload " + full)
		return
	}
	if out := api("callcenter_config queue reload " + full); !strings.HasPrefix(strings.TrimSpace(out), "+OK") {
		api("callcenter_config queue load " + full)
	}

	live := parseTierList(api("callcenter_config tier list"), q.Name+"@"+tenant.Domain)
	want := map[string]bool{}
	agents := api("callcenter_config agent list")
	for _, a := range q.Agents {
		contact, ok := a.LiveContact(tenant.Domain)
		if !ok {
			log.Warnf("callcenter: agent row %d is named %q, not an extension of %s: left out", a.ID, a.AgentName, tenant.Domain)
			continue
		}
		want[a.AgentName] = true
		if !strings.Contains(agents, "\n"+a.AgentName+"|") {
			// A new agent starts with its saved status (normally Logged Out).
			api(fmt.Sprintf("callcenter_config agent add %s callback", a.AgentName))
			api(fmt.Sprintf("callcenter_config agent set status %s '%s'", a.AgentName, a.LiveStatus()))
		}
		api(fmt.Sprintf("callcenter_config agent set contact %s %s", a.AgentName, contact))
		t, ok := live[a.AgentName]
		switch {
		case !ok:
			api(fmt.Sprintf("callcenter_config tier add %s %s %d %d", full, a.AgentName, a.SwitchLevel(), a.TierPosition))
		case t.Level != a.SwitchLevel() || t.Position != a.TierPosition:
			api(fmt.Sprintf("callcenter_config tier set level %s %s %d", full, a.AgentName, a.SwitchLevel()))
			api(fmt.Sprintf("callcenter_config tier set position %s %s %d", full, a.AgentName, a.TierPosition))
		}
	}
	for agent := range live {
		if !want[agent] {
			api(fmt.Sprintf("callcenter_config tier del %s %s", full, agent))
			dropIdleAgent(agent)
		}
	}
}

// dropQueueLive takes a queue that isn't called this any more, and its tiers,
// off the switch.
func (h *Handler) dropQueueLive(name, domain string, api func(string) string) {
	old := models.SwitchQueueName(name, domain)
	api("callcenter_config queue unload " + old)
	for agent := range parseTierList(api("callcenter_config tier list"), name+"@"+domain) {
		api(fmt.Sprintf("callcenter_config tier del %s %s", old, agent))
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
		Name     string
		Domain   string
		TenantID uint
	}
	q := models.Here(h.DB, "queues.tenant_id").Model(&models.Queue{}).Select("queues.name, tenants.domain, queues.tenant_id").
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
			if _, err := h.ESLManager.API("callcenter_config queue reload " + models.SwitchQueueName(r.Name, r.Domain)); err != nil {
				log.Warnf("callcenter: hold music for %s: %v", r.Name, err)
			}
		}
	}
}
