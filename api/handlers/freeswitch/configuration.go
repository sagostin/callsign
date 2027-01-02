package freeswitch

import (
	"callsign/models"
	"callsign/services/trunks"
	"callsign/services/xmlcache"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	log "github.com/sirupsen/logrus"
)

// handleConfiguration processes configuration section requests (sofia.conf, ivr.conf, etc.)
func (h *FSHandler) handleConfiguration(req *XMLCurlRequest, hostname string) string {
	configName := req.KeyValue

	log.WithFields(log.Fields{
		"config":   configName,
		"hostname": hostname,
		"tag_name": req.TagName,
		"key_name": req.KeyName,
	}).Debug("Configuration request received")

	// Check cache first
	cacheKey := xmlcache.ConfigKey(hostname, configName)
	if cached, ok := h.Cache.Get(cacheKey); ok {
		log.Debugf("Configuration cache hit for %s", configName)
		return cached
	}

	var xml string

	// Dispatch to specific configuration handler
	switch configName {
	case "sofia.conf":
		xml = h.buildSofiaConfig(hostname)
	case "acl.conf":
		xml = h.buildACLConfig()
	case "conference.conf":
		xml = h.buildConferenceConfig()
	case "local_stream.conf":
		xml = h.buildLocalStreamConfig()
	case "callcenter.conf":
		xml = h.buildCallcenterConfig()
	case "voicemail.conf":
		xml = h.buildVoicemailConfig()
	case "xml_cdr.conf":
		xml = h.buildXMLCDRConfig()
	default:
		// Unknown config, let FreeSWITCH fall back to static file
		log.WithField("config", configName).Debug("Configuration not handled, falling back to static file")
		return ""
	}

	if configName == "acl.conf" {
		// Read rarely, and an old answer would let in who no longer may.
		return xml
	}
	if xml != "" {
		log.WithField("config", configName).Debug("Configuration generated from database")
		h.Cache.Set(cacheKey, xml, CacheTTL.Configuration)
	}

	return xml
}

// xmlCDRErrLogDir is where mod_xml_cdr writes CDRs it could not post after
// all retries (FreeSWITCH's log dir is shared with the host in docker-compose).
const xmlCDRErrLogDir = "/var/log/freeswitch/xml_cdr"

// freeswitchAPIBaseURL is the base URL FreeSWITCH uses to reach this API's
// /api/freeswitch endpoints: FREESWITCH_XML_CURL_URL when set (the same value
// the FreeSWITCH container renders xml_curl.conf from), else the local API
// port, matching the entrypoint default.
func (h *FSHandler) freeswitchAPIBaseURL() string {
	if u := strings.TrimSpace(os.Getenv("FREESWITCH_XML_CURL_URL")); u != "" {
		return strings.TrimRight(u, "/")
	}
	port := "8080"
	if h.Config != nil && h.Config.ServerPort != "" {
		port = h.Config.ServerPort
	}
	return "http://127.0.0.1:" + port + "/api/freeswitch"
}

// buildXMLCDRConfig generates xml_cdr.conf so mod_xml_cdr posts every call
// record to POST /api/freeswitch/cdr with the same Basic Auth credentials as
// the xml_curl bindings (user "freeswitch", password FREESWITCH_API_KEY).
// encode=true sends "cdr=<url-encoded xml>" as a form body, which
// HandleXMLCDR reads via FormValue("cdr").
func (h *FSHandler) buildXMLCDRConfig() string {
	apiKey := ""
	if h.Config != nil {
		apiKey = h.Config.FreeSwitchAPIKey
	}
	param := func(b *strings.Builder, name, value string) {
		fmt.Fprintf(b, "        <param name=\"%s\" value=\"%s\"/>\n", xmlEscape(name), xmlEscape(value))
	}

	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="no"?>` + "\n")
	b.WriteString(`<document type="freeswitch/xml">` + "\n")
	b.WriteString(`  <section name="configuration">` + "\n")
	b.WriteString(`    <configuration name="xml_cdr.conf" description="XML CDR CURL logger">` + "\n")
	b.WriteString(`      <settings>` + "\n")
	param(&b, "url", h.freeswitchAPIBaseURL()+"/cdr")
	if apiKey != "" {
		param(&b, "cred", "freeswitch:"+apiKey)
		param(&b, "auth-scheme", "basic")
	}
	param(&b, "encode", "true")
	param(&b, "retries", "3")
	param(&b, "delay", "5")
	param(&b, "timeout", "10")
	param(&b, "disable-100-continue", "true")
	param(&b, "log-b-leg", "false")
	param(&b, "prefix-a-leg", "true")
	param(&b, "log-http-and-disk", "false")
	param(&b, "err-log-dir", xmlCDRErrLogDir)
	b.WriteString(`      </settings>` + "\n")
	b.WriteString(`    </configuration>` + "\n")
	b.WriteString(`  </section>` + "\n")
	b.WriteString(`</document>` + "\n")
	return b.String()
}

// buildSofiaConfig - sofia.conf is handled via static files
// SIP profiles are stored as individual XML files in sip_profiles/ directory
// and included via: <X-PRE-PROCESS cmd="include" data="sip_profiles/*.xml"/>
// Gateways are served dynamically via directory (purpose=gateways)
// Return empty to let FreeSWITCH use the static sofia.conf.xml
func (h *FSHandler) buildSofiaConfig(hostname string) string {
	log.Debug("sofia.conf requested - using static file (profiles on disk, gateways via directory)")
	return ""
}

// buildACLConfig generates acl.conf XML for access control lists
func (h *FSHandler) buildACLConfig() string {
	var b strings.Builder

	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="no"?>`)
	b.WriteString("\n")
	b.WriteString(`<document type="freeswitch/xml">`)
	b.WriteString("\n")
	b.WriteString(`  <section name="configuration">`)
	b.WriteString("\n")
	b.WriteString(`    <configuration name="acl.conf" description="Network Lists">`)
	b.WriteString("\n")
	b.WriteString(`      <network-lists>`)
	b.WriteString("\n")

	// Fetch all ACLs from database
	var acls []models.ACL
	h.DB.Where("enabled = ?", true).Preload("Nodes", "enabled = ?", true).Find(&acls)

	// Trunks' addresses are let in; a tenant's own only for that tenant's
	// numbers (wrongTenant).
	letIn := func() {
		for _, p := range h.Trunks.Allowed() {
			b.WriteString(fmt.Sprintf("          <node type=\"allow\" cidr=\"%s\"/>\n", p))
		}
	}
	if len(h.Trunks.Allowed()) > 0 && !slices.ContainsFunc(acls, func(a models.ACL) bool { return a.Name == trunks.ProvidersACL }) {
		b.WriteString(`        <list name="` + trunks.ProvidersACL + `" default="deny">` + "\n")
		letIn()
		b.WriteString("        </list>\n")
	}

	for _, acl := range acls {
		defaultAction := acl.Default
		if defaultAction == "" {
			defaultAction = "deny"
		}
		b.WriteString(fmt.Sprintf(`        <list name="%s" default="%s">`, xmlEscape(acl.Name), xmlEscape(defaultAction)))
		b.WriteString("\n")

		for _, node := range acl.Nodes {
			nodeType := node.Type
			if nodeType == "" {
				nodeType = "allow"
			}
			if node.CIDR != "" {
				b.WriteString(fmt.Sprintf(`          <node type="%s" cidr="%s"/>`, xmlEscape(nodeType), xmlEscape(node.CIDR)))
				b.WriteString("\n")
			} else if node.Domain != "" {
				b.WriteString(fmt.Sprintf(`          <node type="%s" domain="%s"/>`, xmlEscape(nodeType), xmlEscape(node.Domain)))
				b.WriteString("\n")
			}
		}

		// Auto-include enabled tenant domains for 'providers' and 'domains' ACLs
		// This matches FusionPBX behavior where these ACLs dynamically include active domains
		if acl.Name == "providers" || acl.Name == "domains" {
			var tenants []models.Tenant
			h.DB.Where("enabled = ?", true).Find(&tenants)
			for _, tenant := range tenants {
				if tenant.Domain != "" {
					b.WriteString(fmt.Sprintf(`          <node type="allow" domain="%s" description="%s"/>`,
						xmlEscape(tenant.Domain), xmlEscape(tenant.Name)))
					b.WriteString("\n")
				}
			}
		}

		if acl.Name == trunks.ProvidersACL {
			letIn()
		}

		b.WriteString(`        </list>`)
		b.WriteString("\n")
	}

	// If no ACLs in database, provide sensible defaults
	if len(acls) == 0 {
		b.WriteString(`        <list name="lan" default="allow">`)
		b.WriteString("\n")
		b.WriteString(`          <node type="allow" cidr="192.168.0.0/16"/>`)
		b.WriteString("\n")
		b.WriteString(`          <node type="allow" cidr="10.0.0.0/8"/>`)
		b.WriteString("\n")
		b.WriteString(`          <node type="allow" cidr="172.16.0.0/12"/>`)
		b.WriteString("\n")
		b.WriteString(`        </list>`)
		b.WriteString("\n")
		b.WriteString(`        <list name="loopback.auto" default="allow"/>`)
		b.WriteString("\n")
	}

	b.WriteString(`      </network-lists>`)
	b.WriteString("\n")
	b.WriteString(`    </configuration>`)
	b.WriteString("\n")
	b.WriteString(`  </section>`)
	b.WriteString("\n")
	b.WriteString(`</document>`)

	return b.String()
}

// buildConferenceConfig generates conference.conf XML from database
func (h *FSHandler) buildConferenceConfig() string {
	var b strings.Builder

	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="no"?>`)
	b.WriteString("\n")
	b.WriteString(`<document type="freeswitch/xml">`)
	b.WriteString("\n")
	b.WriteString(`  <section name="configuration">`)
	b.WriteString("\n")
	b.WriteString(`    <configuration name="conference.conf" description="Audio Conference">`)
	b.WriteString("\n")

	// Caller controls — always include defaults
	b.WriteString(`      <caller-controls>`)
	b.WriteString("\n")
	b.WriteString(`        <group name="default">`)
	b.WriteString("\n")
	b.WriteString(`          <control action="mute" digits="0"/>`)
	b.WriteString("\n")
	b.WriteString(`          <control action="deaf mute" digits="*"/>`)
	b.WriteString("\n")
	b.WriteString(`          <control action="energy up" digits="9"/>`)
	b.WriteString("\n")
	b.WriteString(`          <control action="energy equ" digits="8"/>`)
	b.WriteString("\n")
	b.WriteString(`          <control action="energy dn" digits="7"/>`)
	b.WriteString("\n")
	b.WriteString(`          <control action="vol talk up" digits="3"/>`)
	b.WriteString("\n")
	b.WriteString(`          <control action="vol talk zero" digits="2"/>`)
	b.WriteString("\n")
	b.WriteString(`          <control action="vol talk dn" digits="1"/>`)
	b.WriteString("\n")
	b.WriteString(`          <control action="vol listen up" digits="6"/>`)
	b.WriteString("\n")
	b.WriteString(`          <control action="vol listen zero" digits="5"/>`)
	b.WriteString("\n")
	b.WriteString(`          <control action="vol listen dn" digits="4"/>`)
	b.WriteString("\n")
	b.WriteString(`          <control action="hangup" digits="#"/>`)
	b.WriteString("\n")
	b.WriteString(`        </group>`)
	b.WriteString("\n")
	b.WriteString(`        <group name="moderator">`)
	b.WriteString("\n")
	b.WriteString(`          <control action="mute" digits="0"/>`)
	b.WriteString("\n")
	b.WriteString(`          <control action="deaf mute" digits="*"/>`)
	b.WriteString("\n")
	b.WriteString(`          <control action="energy up" digits="9"/>`)
	b.WriteString("\n")
	b.WriteString(`          <control action="energy equ" digits="8"/>`)
	b.WriteString("\n")
	b.WriteString(`          <control action="energy dn" digits="7"/>`)
	b.WriteString("\n")
	b.WriteString(`          <control action="vol talk up" digits="3"/>`)
	b.WriteString("\n")
	b.WriteString(`          <control action="vol talk zero" digits="2"/>`)
	b.WriteString("\n")
	b.WriteString(`          <control action="vol talk dn" digits="1"/>`)
	b.WriteString("\n")
	b.WriteString(`          <control action="vol listen up" digits="6"/>`)
	b.WriteString("\n")
	b.WriteString(`          <control action="vol listen zero" digits="5"/>`)
	b.WriteString("\n")
	b.WriteString(`          <control action="vol listen dn" digits="4"/>`)
	b.WriteString("\n")
	b.WriteString(`          <control action="hangup" digits="#"/>`)
	b.WriteString("\n")
	b.WriteString(`        </group>`)
	b.WriteString("\n")
	b.WriteString(`      </caller-controls>`)
	b.WriteString("\n")

	b.WriteString(`      <profiles>`)
	b.WriteString("\n")

	// Always include the default profile
	b.WriteString(`        <profile name="default">`)
	b.WriteString("\n")
	b.WriteString(`          <param name="rate" value="16000"/>`)
	b.WriteString("\n")
	b.WriteString(`          <param name="interval" value="20"/>`)
	b.WriteString("\n")
	b.WriteString(`          <param name="energy-level" value="100"/>`)
	b.WriteString("\n")
	b.WriteString(`          <param name="moh-sound" value="local_stream://default"/>`)
	b.WriteString("\n")
	b.WriteString(`          <param name="caller-controls" value="default"/>`)
	b.WriteString("\n")
	b.WriteString(`          <param name="moderator-controls" value="moderator"/>`)
	b.WriteString("\n")
	b.WriteString(`          <param name="comfort-noise" value="true"/>`)
	b.WriteString("\n")
	b.WriteString(`        </profile>`)
	b.WriteString("\n")

	// A profile per room, for the settings the switch applies itself. PINs,
	// the participant limit and recording aren't here: the conference module
	// handles those.
	var conferences []models.Conference
	h.DB.Where("enabled = ?", true).Order("id").Find(&conferences)
	for _, conf := range conferences {
		moh := conf.MusicOnHold
		if moh == "" {
			moh = models.HoldMusic(h.DB, conf.TenantID, nil)
		}
		if moh == "" {
			moh = "local_stream://default"
		}
		params := [][2]string{
			{"rate", "16000"},
			{"interval", "20"},
			{"energy-level", "100"},
			{"moh-sound", moh},
			{"caller-controls", "default"},
			{"moderator-controls", "moderator"},
			{"comfort-noise", "true"},
			{"muted-sound", "conference/conf-muted.wav"},
			{"unmuted-sound", "conference/conf-unmuted.wav"},
			{"kicked-sound", "conference/conf-kicked.wav"},
		}
		if conf.JoinTones {
			params = append(params, [2]string{"enter-sound", "tone_stream://%(200,0,500,600,700)"},
				[2]string{"exit-sound", "tone_stream://%(500,0,300,200,100,50,25)"})
		}
		if conf.WaitsForModerator() {
			params = append(params, [2]string{"conference-flags", "wait-mod"})
		}
		b.WriteString(fmt.Sprintf("        <profile name=\"%s\">\n", models.ConferenceProfile(conf.ID)))
		for _, p := range params {
			b.WriteString(fmt.Sprintf("          <param name=\"%s\" value=\"%s\"/>\n", p[0], xmlEscape(p[1])))
		}
		b.WriteString("        </profile>\n")
	}

	b.WriteString(`      </profiles>`)
	b.WriteString("\n")
	b.WriteString(`    </configuration>`)
	b.WriteString("\n")
	b.WriteString(`  </section>`)
	b.WriteString("\n")
	b.WriteString(`</document>`)

	return b.String()
}

// buildLocalStreamConfig generates local_stream.conf XML for music on hold
func (h *FSHandler) buildLocalStreamConfig() string {
	var b strings.Builder

	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="no"?>`)
	b.WriteString("\n")
	b.WriteString(`<document type="freeswitch/xml">`)
	b.WriteString("\n")
	b.WriteString(`  <section name="configuration">`)
	b.WriteString("\n")
	b.WriteString(`    <configuration name="local_stream.conf" description="Local Streams">`)
	b.WriteString("\n")

	dir := func(name, path string, rate int) {
		b.WriteString(fmt.Sprintf(`      <directory name="%s" path="%s">`, xmlEscape(name), xmlEscape(path)))
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`        <param name="rate" value="%d"/>`, rate))
		b.WriteString("\n")
		b.WriteString(`        <param name="shuffle" value="true"/>`)
		b.WriteString("\n")
		b.WriteString(`        <param name="channels" value="1"/>`)
		b.WriteString("\n")
		b.WriteString(`        <param name="interval" value="20"/>`)
		b.WriteString("\n")
		b.WriteString(`        <param name="timer-name" value="soft"/>`)
		b.WriteString("\n")
		b.WriteString(`      </directory>`)
		b.WriteString("\n")
	}
	// A stream's folders as FreeSWITCH sees them: the same tree under
	// $${sounds_dir}/music. local_stream://<name> plays <name>/<rate> for a call at
	// that rate, else <name>, which is the highest rate.
	emit := func(st models.MusicStream) {
		rates := st.StreamRates()
		for i, r := range rates {
			rel, err := filepath.Rel(models.MusicRoot, st.Dirs[r])
			if err != nil || strings.HasPrefix(rel, "..") {
				continue
			}
			path := "$${sounds_dir}/music/" + filepath.ToSlash(rel)
			if i == len(rates)-1 {
				dir(st.Name, path, r)
			}
			dir(fmt.Sprintf("%s/%d", st.Name, r), path, r)
		}
	}

	for _, st := range models.SystemMusicStreams() {
		if st.Name == "default" && len(st.Dirs) == 0 {
			// No stock music found: keep the old location so the stream exists.
			dir("default", "$${sounds_dir}/music/default", 8000)
			continue
		}
		emit(st)
	}

	// moh/<rate> are older names for the stock music at each rate
	// (local_stream://moh in IVR flows).
	for _, rate := range []int{8000, 16000, 32000, 48000} {
		dir(fmt.Sprintf("moh/%d", rate), fmt.Sprintf("$${sounds_dir}/music/%d", rate), rate)
	}

	// Each tenant's uploaded music (Music on Hold page).
	var tenantIDs []uint
	models.Here(h.DB, "id").Model(&models.Tenant{}).Order("id").Pluck("id", &tenantIDs)
	for _, id := range tenantIDs {
		for _, st := range models.TenantMusicStreams(id) {
			emit(st)
		}
	}

	b.WriteString(`    </configuration>`)
	b.WriteString("\n")
	b.WriteString(`  </section>`)
	b.WriteString("\n")
	b.WriteString(`</document>`)

	return b.String()
}

// buildCallcenterConfig generates callcenter.conf XML for mod_callcenter
// This is critical — queues, agents, and tiers are all served dynamically from the DB
func (h *FSHandler) buildCallcenterConfig() string {
	var b strings.Builder

	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="no"?>`)
	b.WriteString("\n")
	b.WriteString(`<document type="freeswitch/xml">`)
	b.WriteString("\n")
	b.WriteString(`  <section name="configuration">`)
	b.WriteString("\n")
	b.WriteString(`    <configuration name="callcenter.conf" description="Call Center">`)
	b.WriteString("\n")

	// Global settings
	b.WriteString(`      <settings>`)
	b.WriteString("\n")
	b.WriteString(`        <param name="truncate-tiers-on-load" value="true"/>`)
	b.WriteString("\n")
	b.WriteString(`        <param name="truncate-agents-on-load" value="true"/>`)
	b.WriteString("\n")
	b.WriteString(`        <param name="odbc-dsn" value=""/>`)
	b.WriteString("\n")
	b.WriteString(`      </settings>`)
	b.WriteString("\n")

	// Queues
	b.WriteString(`      <queues>`)
	b.WriteString("\n")

	// Tenants with the call center module off have their queues and agents
	// left out, which unloads them.
	callCenterOff := map[uint]bool{}
	var tenantIDs []uint
	h.DB.Model(&models.Queue{}).Distinct("tenant_id").Pluck("tenant_id", &tenantIDs)
	for _, id := range tenantIDs {
		if !models.ModuleEnabled(h.DB, id, models.ModuleCallCenter) {
			callCenterOff[id] = true
		}
	}

	var allQueues, queues []models.Queue
	models.Here(h.DB, "tenant_id").Where("enabled = ?", true).Preload("Agents").Find(&allQueues)
	for _, q := range allQueues {
		if !callCenterOff[q.TenantID] {
			queues = append(queues, q)
		}
	}

	// Also get tenant domains for building queue names
	tenantDomains := make(map[uint]string)
	var tenants []models.Tenant
	h.DB.Where("enabled = ?", true).Find(&tenants)
	for _, t := range tenants {
		tenantDomains[t.ID] = t.Domain
	}

	// What each queue is on the switch: itself, and one for each skill its
	// agents have.
	skills := map[uint][]models.QueueSkill{}
	type switchQueue struct {
		models.SwitchQueue
		q *models.Queue
	}
	var switchQueues []switchQueue
	for i := range queues {
		q := &queues[i]
		if _, ok := skills[q.TenantID]; !ok {
			list, err := models.QueueSkills(h.DB, q.TenantID)
			if err != nil {
				log.WithError(err).WithField("tenant_id", q.TenantID).Warn("callcenter.conf: couldn't read the skills")
			}
			skills[q.TenantID] = list
		}
		for _, sq := range q.SwitchQueues(skills[q.TenantID], tenantDomains[q.TenantID]) {
			if domain := tenantDomains[q.TenantID]; domain != "" {
				sq.Name += "@" + domain // matches FusionPBX convention
			}
			switchQueues = append(switchQueues, switchQueue{sq, q})
		}
	}

	for _, sq := range switchQueues {
		q := sq.q
		b.WriteString(fmt.Sprintf(`        <queue name="%s">`, xmlEscape(sq.Name)))
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`          <param name="strategy" value="%s"/>`, xmlEscape(string(q.Strategy))))
		b.WriteString("\n")

		// Music on hold
		moh := "local_stream://default"
		if q.MohSound != "" {
			moh = q.MohSound
		} else if t := models.HoldMusic(h.DB, q.TenantID, nil); t != "" {
			moh = t
		}
		b.WriteString(fmt.Sprintf(`          <param name="moh-sound" value="%s"/>`, xmlEscape(moh)))
		b.WriteString("\n")

		// Time-based score
		tbs := "queue"
		if q.TimeBasedScore != "" {
			tbs = q.TimeBasedScore
		}
		b.WriteString(fmt.Sprintf(`          <param name="time-base-score" value="%s"/>`, xmlEscape(tbs)))
		b.WriteString("\n")

		// Tier settings
		if sq.TierRules {
			b.WriteString(`          <param name="tier-rules-apply" value="true"/>`)
		} else {
			b.WriteString(`          <param name="tier-rules-apply" value="false"/>`)
		}
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`          <param name="tier-rule-wait-second" value="%d"/>`, sq.TierWait))
		b.WriteString("\n")
		b.WriteString(`          <param name="tier-rule-wait-multiply-level" value="true"/>`)
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`          <param name="tier-rule-no-agent-no-wait" value="%t"/>`, sq.SkipEmpty))
		b.WriteString("\n")

		// Timeouts
		if q.MaxWaitTime > 0 {
			b.WriteString(fmt.Sprintf(`          <param name="max-wait-time" value="%d"/>`, q.MaxWaitTime))
			b.WriteString("\n")
		}
		if q.MaxWaitTimeNoAgent > 0 {
			b.WriteString(fmt.Sprintf(`          <param name="max-wait-time-with-no-agent" value="%d"/>`, q.MaxWaitTimeNoAgent))
			b.WriteString("\n")
		}
		if q.MaxWaitTimeNoAgentTimeReached > 0 {
			b.WriteString(fmt.Sprintf(`          <param name="max-wait-time-with-no-agent-time-reached" value="%d"/>`, q.MaxWaitTimeNoAgentTimeReached))
			b.WriteString("\n")
		}

		// Announcements
		if q.AnnounceSound != "" {
			b.WriteString(fmt.Sprintf(`          <param name="announce-sound" value="%s"/>`, xmlEscape(q.AnnounceSound)))
			b.WriteString("\n")
		}
		if q.AnnounceFrequency > 0 {
			b.WriteString(fmt.Sprintf(`          <param name="announce-frequency" value="%d"/>`, q.AnnounceFrequency))
			b.WriteString("\n")
		}
		if q.AnnouncePosition {
			b.WriteString(`          <param name="announce-position" value="true"/>`)
			b.WriteString("\n")
		}

		b.WriteString(`        </queue>`)
		b.WriteString("\n")
	}

	b.WriteString(`      </queues>`)
	b.WriteString("\n")

	// Agents
	b.WriteString(`      <agents>`)
	b.WriteString("\n")

	// One <agent> per agent name: an extension in several queues has a row
	// per queue, but mod_callcenter has one agent (one status) linked to each
	// queue by a tier. The most recently updated row describes the agent.
	var allAgents []models.QueueAgent
	h.DB.Order("updated_at DESC, id DESC").Find(&allAgents)
	seenAgent := map[string]bool{}
	timings := models.TimingsByAgent(queues)

	for _, agent := range allAgents {
		if seenAgent[agent.AgentName] || callCenterOff[agent.TenantID] {
			continue
		}
		// An agent is always one of its own tenant's extensions; anything
		// else in the row could redirect another tenant's calls.
		contact, ok := agent.LiveContact(tenantDomains[agent.TenantID])
		if !ok {
			continue
		}
		seenAgent[agent.AgentName] = true
		t := timings[agent.AgentName]

		b.WriteString(fmt.Sprintf(`        <agent name="%s" type="callback" contact="%s" status="%s" max-no-answer="%d" wrap-up-time="%d" reject-delay-time="%d" busy-delay-time="%d" no-answer-delay-time="%d"/>`,
			xmlEscape(agent.AgentName),
			xmlEscape(contact),
			xmlEscape(string(agent.LiveStatus())),
			t.MaxNoAnswer, t.WrapUp, t.Reject, t.Busy, t.NoAnswer))
		b.WriteString("\n")
	}

	b.WriteString(`      </agents>`)
	b.WriteString("\n")

	// Tiers (agent-to-queue mappings)
	b.WriteString(`      <tiers>`)
	b.WriteString("\n")

	for _, sq := range switchQueues {
		for _, t := range sq.Tiers {
			b.WriteString(fmt.Sprintf(`        <tier agent="%s" queue="%s" level="%d" position="%d"/>`,
				xmlEscape(t.Agent), xmlEscape(sq.Name), t.Level, t.Position))
			b.WriteString("\n")
		}
	}

	b.WriteString(`      </tiers>`)
	b.WriteString("\n")

	b.WriteString(`    </configuration>`)
	b.WriteString("\n")
	b.WriteString(`  </section>`)
	b.WriteString("\n")
	b.WriteString(`</document>`)

	log.WithField("queues", len(queues)).Debug("Generated callcenter.conf from database")

	return b.String()
}

// buildVoicemailConfig generates voicemail.conf XML. It only matters if
// mod_voicemail is loaded, which the CallSign image doesn't do: voicemail
// is handled by the voicemail ESL module (see esl.VoicemailRoot).
func (h *FSHandler) buildVoicemailConfig() string {
	var b strings.Builder

	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="no"?>`)
	b.WriteString("\n")
	b.WriteString(`<document type="freeswitch/xml">`)
	b.WriteString("\n")
	b.WriteString(`  <section name="configuration">`)
	b.WriteString("\n")
	b.WriteString(`    <configuration name="voicemail.conf" description="Voicemail">`)
	b.WriteString("\n")

	// Global settings
	b.WriteString(`      <settings>`)
	b.WriteString("\n")
	b.WriteString(`        <param name="file-extension" value="wav"/>`)
	b.WriteString("\n")
	b.WriteString(`        <param name="record-threshold" value="200"/>`)
	b.WriteString("\n")
	b.WriteString(`        <param name="record-silence-hits" value="5"/>`)
	b.WriteString("\n")
	b.WriteString(`        <param name="record-silence-threshold" value="200"/>`)
	b.WriteString("\n")
	b.WriteString(`      </settings>`)
	b.WriteString("\n")

	// Generate a profile per tenant domain
	var tenants []models.Tenant
	h.DB.Where("enabled = ?", true).Find(&tenants)

	b.WriteString(`      <profiles>`)
	b.WriteString("\n")

	// Default profile (fallback)
	b.WriteString(`        <profile name="default">`)
	b.WriteString("\n")
	b.WriteString(`          <param name="file-extension" value="wav"/>`)
	b.WriteString("\n")
	b.WriteString(`          <param name="terminator-key" value="#"/>`)
	b.WriteString("\n")
	b.WriteString(`          <param name="max-login-attempts" value="3"/>`)
	b.WriteString("\n")
	b.WriteString(`          <param name="digit-timeout" value="10000"/>`)
	b.WriteString("\n")
	b.WriteString(`          <param name="max-record-len" value="180"/>`)
	b.WriteString("\n")
	b.WriteString(`          <param name="max-retries" value="3"/>`)
	b.WriteString("\n")
	b.WriteString(`          <param name="tone-spec" value="%(1000, 0, 640)"/>`)
	b.WriteString("\n")
	b.WriteString(`          <param name="callback-dialplan" value="XML"/>`)
	b.WriteString("\n")
	b.WriteString(`          <param name="callback-context" value="default"/>`)
	b.WriteString("\n")
	b.WriteString(`          <param name="play-new-messages-key" value="1"/>`)
	b.WriteString("\n")
	b.WriteString(`          <param name="play-saved-messages-key" value="2"/>`)
	b.WriteString("\n")
	b.WriteString(`          <param name="login-keys" value="0"/>`)
	b.WriteString("\n")
	b.WriteString(`          <param name="operator-extension" value="operator XML default"/>`)
	b.WriteString("\n")
	b.WriteString(`          <param name="record-title" value="name_and_number"/>`)
	b.WriteString("\n")
	b.WriteString(`          <param name="storage-dir" value="/var/lib/callsign/voicemail"/>`)
	b.WriteString("\n")
	b.WriteString(`        </profile>`)
	b.WriteString("\n")

	// Per-tenant profiles (named by domain)
	for _, tenant := range tenants {
		if tenant.Domain == "" {
			continue
		}
		b.WriteString(fmt.Sprintf(`        <profile name="%s">`, xmlEscape(tenant.Domain)))
		b.WriteString("\n")
		b.WriteString(`          <param name="file-extension" value="wav"/>`)
		b.WriteString("\n")
		b.WriteString(`          <param name="terminator-key" value="#"/>`)
		b.WriteString("\n")
		b.WriteString(`          <param name="max-login-attempts" value="3"/>`)
		b.WriteString("\n")
		b.WriteString(`          <param name="digit-timeout" value="10000"/>`)
		b.WriteString("\n")
		b.WriteString(`          <param name="max-record-len" value="180"/>`)
		b.WriteString("\n")
		b.WriteString(`          <param name="max-retries" value="3"/>`)
		b.WriteString("\n")
		b.WriteString(`          <param name="tone-spec" value="%(1000, 0, 640)"/>`)
		b.WriteString("\n")
		b.WriteString(`          <param name="callback-dialplan" value="XML"/>`)
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`          <param name="callback-context" value="%s"/>`, xmlEscape(tenant.Domain)))
		b.WriteString("\n")
		b.WriteString(`          <param name="play-new-messages-key" value="1"/>`)
		b.WriteString("\n")
		b.WriteString(`          <param name="play-saved-messages-key" value="2"/>`)
		b.WriteString("\n")
		b.WriteString(`          <param name="login-keys" value="0"/>`)
		b.WriteString("\n")
		b.WriteString(`          <param name="record-title" value="name_and_number"/>`)
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`          <param name="storage-dir" value="/var/lib/callsign/voicemail/%d"/>`, tenant.ID))
		b.WriteString("\n")
		b.WriteString(`        </profile>`)
		b.WriteString("\n")
	}

	b.WriteString(`      </profiles>`)
	b.WriteString("\n")

	b.WriteString(`    </configuration>`)
	b.WriteString("\n")
	b.WriteString(`  </section>`)
	b.WriteString("\n")
	b.WriteString(`</document>`)

	log.WithField("tenants", len(tenants)).Debug("Generated voicemail.conf from database")

	return b.String()
}
