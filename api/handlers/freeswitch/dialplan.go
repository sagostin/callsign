package freeswitch

import (
	"callsign/models"
	"encoding/json"
	"sort"
	"time"

	"callsign/services/esl/route"
	"callsign/services/xmlcache"
	"fmt"
	"gorm.io/gorm"
	"regexp"
	"slices"
	"strconv"
	"strings"

	log "github.com/sirupsen/logrus"
)

// handleDialplan processes dialplan section requests for call routing
func (h *FSHandler) handleDialplan(req *XMLCurlRequest) string {
	context := req.Context
	if context == "" {
		context = "default"
	}

	pass, passed := models.CallPass{}, false
	if req.Pass != "" && req.CameIn && context == "public" && req.InTenant == "" {
		var err error
		if pass, err = models.ReadPass(req.Pass, req.DestinationNumber); err != nil {
			log.WithField("from", req.SourceIP).Warnf("Call to %s: %v. Do the servers' clocks agree?", req.DestinationNumber, err)
			return refuseXML(context)
		}
		if pass.Out {
			return h.passOut(req, pass)
		}
		passed = true
	}

	if h.wrongTenant(req, context) {
		return refuseXML(context)
	}

	if context != "public" && models.DomainElsewhere(h.DB, context) {
		return elsewhereXML(context)
	}

	// Determine dialplan mode
	// "single" mode: lookup specific destination (inbound routes)
	// "multiple" mode: get all dialplans for context (internal calls)
	mode := "multiple"
	if context == "public" && req.DestinationNumber != "" {
		mode = "single"
	}

	var cacheKey string
	if mode == "single" {
		cacheKey = xmlcache.DialplanSingleKey(context, req.DestinationNumber)
	} else {
		cacheKey = xmlcache.DialplanKey(context)
	}

	// Check cache
	if cached, ok := h.Cache.Get(cacheKey); ok {
		log.Debugf("Dialplan cache hit for context=%s", context)
		if mode == "single" {
			return h.passOn(req, pass, passed, h.withCaller(req, cached))
		}
		return h.withRoute(req, cached)
	}

	var xml string
	if mode == "single" {
		xml = h.buildSingleDialplan(req)
	} else {
		xml = h.buildMultiDialplan(req)
	}

	if xml != "" {
		h.Cache.Set(cacheKey, xml, CacheTTL.Dialplan)
	}
	if mode == "single" {
		return h.passOn(req, pass, passed, h.withCaller(req, xml))
	}
	return h.withRoute(req, xml)
}

// buildSingleDialplan routes an inbound call to one of the tenants' numbers.
// It finds the number's tenant, sets the tenant's variables and sends the
// call into that tenant's own context, so a number can only reach things
// inside its tenant. The XML depends only on the dialed number, so it is safe
// to cache per number: call blocks are conditions inside it, not a lookup of
// the current caller. The provider's are looked up, after (withCaller).
func (h *FSHandler) buildSingleDialplan(req *XMLCurlRequest) string {
	dest := h.lookupInboundNumber(req.DestinationNumber)
	if dest == nil {
		return h.findDialplanByPattern(req)
	}
	var tenant models.Tenant
	if err := h.DB.First(&tenant, dest.TenantID).Error; err != nil {
		log.Warnf("Inbound %s: tenant %d missing", req.DestinationNumber, dest.TenantID)
		return ""
	}
	if home := models.Elsewhere(h.DB, tenant.ID); home != "" {
		return elsewhereXML(req.Context) + fmt.Sprintf(passMark, home)
	}
	// Turned off, its emergency calls still go out, so for a while after one
	// emergency services can call back.
	if !tenant.Enabled && !models.RecentEmergency(h.DB, tenant.ID, time.Now()) {
		log.Warnf("Inbound %s: tenant %d is turned off", req.DestinationNumber, dest.TenantID)
		return ""
	}
	return h.buildDestinationXML(dest, &tenant, req)
}

// wrongTenant reports whether a call that just came in by a tenant's own
// trunk is for something other than one of that tenant's numbers.
func (h *FSHandler) wrongTenant(req *XMLCurlRequest, context string) bool {
	if !req.CameIn || req.InTenant != "" || req.Authorized == "true" {
		return false
	}
	tenants, limited := h.Trunks.Caller(req.SourceIP, req.Gateway)
	if !limited {
		return false
	}
	if context == "public" {
		if dest := h.lookupInboundNumber(req.DestinationNumber); dest != nil && slices.Contains(tenants, dest.TenantID) {
			return false
		}
	}
	log.WithFields(log.Fields{"from": req.SourceIP, "trunk": req.Gateway, "number": req.DestinationNumber, "context": context}).
		Warn("Call by a tenant's trunk refused: not one of its numbers")
	return true
}

// refuseXML answers a call as for a number that doesn't exist.
func refuseXML(context string) string { return respondXML(context, "404 Not Found") }

// elsewhereXML answers a call for a tenant on another server so that a carrier
// with several addresses tries the next one.
func elsewhereXML(context string) string { return respondXML(context, "503 Service Unavailable") }

func respondXML(context, answer string) string {
	return `<?xml version="1.0" encoding="UTF-8" standalone="no"?>
<document type="freeswitch/xml">
  <section name="dialplan" description="Dialplan">
    <context name="` + xmlEscape(context) + `">
      <extension name="not_a_number_here">
        <condition>
          <action application="respond" data="` + answer + `"/>
        </condition>
      </extension>
    </context>
  </section>
</document>`
}

// inboundNumberVariants lists the forms a carrier may send a number in:
// with or without "+", North American numbers with or without the 1, and
// national format in any country a tenant is in (020… for +4420…).
func inboundNumberVariants(n string, countries []models.Country) []string {
	n = strings.TrimSpace(n)
	bare := strings.TrimPrefix(n, "+")
	out := []string{n, bare, "+" + bare}
	if len(bare) == 11 && strings.HasPrefix(bare, "1") {
		out = append(out, bare[1:])
	}
	if len(bare) == 10 {
		out = append(out, "1"+bare, "+1"+bare)
	}
	if !strings.HasPrefix(n, "+") {
		for _, c := range countries {
			if e := c.ToE164(n); e != n && !slices.Contains(out, e) {
				out = append(out, e)
			}
		}
	}
	return out
}

// lookupInboundNumber finds the enabled number a call was sent to: an exact
// match in any of the number's forms first, then numbers defined by regex.
// The provider's numbers come before what a tenant says is on its own trunk:
// both may use one carrier, so the caller's address doesn't tell them apart.
func (h *FSHandler) lookupInboundNumber(number string) *models.Destination {
	if number == "" {
		return nil
	}
	variants := inboundNumberVariants(number, models.CountriesInUse(h.DB))
	var dest models.Destination
	if err := h.DB.Where("destination_number IN ? AND enabled = ?", variants, true).
		Order(models.NumberOrder).First(&dest).Error; err == nil {
		return &dest
	}
	var withRegex []models.Destination
	h.DB.Where("destination_number_regex <> '' AND enabled = ?", true).
		Order("destination_order ASC, id ASC").Find(&withRegex)
	for i := range withRegex {
		re, err := regexp.Compile(withRegex[i].DestinationNumberRegex)
		if err != nil {
			continue
		}
		for _, v := range variants {
			if re.MatchString(v) {
				return &withRegex[i]
			}
		}
	}
	return nil
}

// callBlockResponse is how a blocked call is refused.
func callBlockResponse(block *models.CallBlock) (string, string) {
	switch block.Action {
	case "busy":
		return "respond", "486 Busy Here"
	case "hangup":
		return "hangup", "CALL_REJECTED"
	default: // reject
		return "respond", "603 Decline"
	}
}

// outboundCallBlocks refuses calls to numbers the tenant has blocked,
// whatever route would carry them. Numbers are E.164 by now
// (numberTranslation). Call control checks the calls it places itself
// (models.PickOutboundRoute).
func (h *FSHandler) outboundCallBlocks(domain string) string {
	var tenant models.Tenant
	if domain == "" || h.DB.Select("id").Where("domain = ?", domain).First(&tenant).Error != nil {
		return ""
	}
	var b strings.Builder
	for _, block := range models.CallBlocks(h.DB, tenant.ID, models.BlockOutbound) {
		expr := block.CalledExpression()
		if expr == "" {
			continue
		}
		b.WriteString(outboundBlockXML(&block, expr))
	}
	return b.String()
}

func outboundBlockXML(block *models.CallBlock, expr string) string {
	app, data := callBlockResponse(block)
	return fmt.Sprintf(`      <extension name="call_block_out_%s">
        <condition field="destination_number" expression="%s"/>
        <condition field="destination_number" expression="%s">
          <action application="set" data="%s=%s"/>
          <action application="%s" data="%s"/>
        </condition>
      </extension>
`, block.Ref(), xmlEscape(models.OutsideNumberExpression), xmlEscape(expr), models.CallBlockVar, block.Ref(), app, xmlEscape(data))
}

// providerBlockTo refuses a call to number if the provider blocks it for
// everyone. The one rule that does goes in, or nothing.
func (h *FSHandler) providerBlockTo(number string) string {
	block := models.ProviderBlockTo(h.DB, number)
	if block == nil {
		return ""
	}
	return outboundBlockXML(block, "^"+regexp.QuoteMeta(number)+"$")
}

// planPart is a piece of a context's dialplan and where it comes from.
type planPart struct {
	Kind string // see planKinds in plan_view.go
	ID   uint   // the stored dial plan it is, for those
	XML  string
}

// dialplanParts is a context's dialplan, in the order calls go through it.
// The switch gets it as one document (buildMultiDialplan); the dial plan
// page shows the parts.
func (h *FSHandler) dialplanParts(req *XMLCurlRequest) []planPart {
	var parts []planPart
	add := func(kind string, id uint, xml string) {
		if xml != "" {
			parts = append(parts, planPart{kind, id, xml})
		}
	}
	stored := func(kind string, rows []models.Dialplan) {
		for i := range rows {
			if rows[i].DialplanXML != "" {
				add(kind, rows[i].ID, rows[i].DialplanXML+"\n")
			} else {
				add(kind, rows[i].ID, h.buildDialplanFromDetails(&rows[i]))
			}
		}
	}

	// 0. Callers barred from outbound or international calls are stopped
	// here, before any route (system, tenant or raw dialplan) can bridge.
	if req.Context != "public" {
		domain := req.Context
		if domain == "default" || domain == "" {
			domain = req.Domain
		}
		country := models.TenantCountryByDomain(h.DB, domain)
		add(planNumberFormat, 0, numberTranslation(country, req.Context))
		add(planProviderBlock, 0, blockMark+"\n")
		add(planPermission, 0, h.tenantOffGuard(domain))
		add(planBlock, 0, h.outboundCallBlocks(domain))
		add(planPermission, 0, callClassGuard(country))
		add(planPermission, 0, models.CallLimitGuard(country))
		add(planCallerID, 0, callerIDStep(country))
		add(planLanguage, 0, h.languageStep(domain))
	}

	// 1. First, add global dialplans (lowest order, highest priority)
	// Only system-owned rows (tenant_id IS NULL) may be global: these are
	// loaded into every tenant's calls.
	var globalDialplans []models.Dialplan
	h.DB.Where(
		"dialplan_context = ? AND enabled = ? AND tenant_id IS NULL",
		"global",
		true,
	).Order("dialplan_order ASC, id ASC").Find(&globalDialplans)
	stored(planGlobal, globalDialplans)

	// 2. Everything the tenant's own context can dial
	if req.Context != "public" {
		add(planFeatureCode, 0, h.buildFeatureCodeDialplans(req))
		// Voicemail deposit: vmdeposit-<mailbox> (internal)
		add(planVoicemail, 0, h.buildVoicemailDialplans(req))
		// Fax receive: faxbox-<box id> (internal)
		add(planFax, 0, h.buildFaxDialplans(req))
		// Time conditions and call flows
		add(planTimeCondition, 0, h.buildTimeConditionDialplans(req))
		add(planRingGroup, 0, h.buildRingGroupDialplans(req))
		// Paging groups dialled by their own number
		add(planPage, 0, h.buildPageGroupDialplans(req))
		// Bridges to outside SIP addresses
		add(planBridge, 0, h.buildBridgeDialplans(req))
		add(planConference, 0, h.buildConferenceDialplans(req))
		add(planQueue, 0, h.buildQueueDialplans(req))
		// IVR menus (flow graphs and flat menus, both run by the ESL IVR
		// module)
		add(planIVR, 0, h.buildIVRDialplans(req))
		// The context is the same for every call and cached; the rule a call
		// takes is decided for each one and goes here (withRoute).
		add(planRule, 0, routeMark+"\n")
		// Per-extension routing (rings all registered endpoints)
		add(planExtension, 0, h.buildExtensionDialplans(req))
	}

	// 3. Add context-specific and domain dialplans
	var dialplans []models.Dialplan
	h.scopeDialplans(h.DB.Where("enabled = ?", true), req.Context).
		Order("dialplan_order ASC, id ASC").Find(&dialplans)
	stored(planStored, dialplans)
	return parts
}

// buildMultiDialplan gets all dialplans for a context including feature codes
func (h *FSHandler) buildMultiDialplan(req *XMLCurlRequest) string {
	var b strings.Builder
	hasContent := false
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="no"?>` + "\n")
	b.WriteString(`<document type="freeswitch/xml">` + "\n")
	b.WriteString(`  <section name="dialplan" description="Dialplan">` + "\n")
	b.WriteString(fmt.Sprintf(`    <context name="%s">`, xmlEscape(req.Context)) + "\n")
	for _, p := range h.dialplanParts(req) {
		b.WriteString(p.XML)
		switch p.Kind {
		case planNumberFormat, planProviderBlock, planBlock, planPermission, planCallerID, planLanguage: // in every context
		case planRule:
			hasContent = hasContent || len(h.outboundRules(req).Rules) > 0
		default:
			hasContent = true
		}
	}
	// If nothing was added anywhere, return empty for fallback
	if !hasContent {
		return ""
	}
	b.WriteString("    </context>\n  </section>\n</document>")
	return b.String()
}

// buildDestinationXML generates the public-context entry for one inbound
// number: the tenant's call blocks first, then the route into the tenant.
func (h *FSHandler) buildDestinationXML(dest *models.Destination, tenant *models.Tenant, req *XMLCurlRequest) string {
	var b strings.Builder
	w := func(format string, args ...interface{}) {
		b.WriteString(fmt.Sprintf(format, args...))
		b.WriteString("\n")
	}
	w(`<?xml version="1.0" encoding="UTF-8" standalone="no"?>`)
	w(`<document type="freeswitch/xml">`)
	w(`  <section name="dialplan" description="Dialplan">`)
	w(`    <context name="%s">`, xmlEscape(req.Context))

	dialed := regexp.QuoteMeta(req.DestinationNumber)

	// Call blocks: one extension each, matched on the caller. FreeSWITCH
	// stops at the first extension whose conditions all match.
	country := models.TenantCountry(h.DB, tenant.ID)
	w(callerMark, tenant.ID, dest.ID)
	var blocks []models.CallBlock
	if !models.RecentEmergency(h.DB, tenant.ID, time.Now()) { // they may be calling back
		blocks = models.CallBlocks(h.DB, tenant.ID, models.BlockInbound)
	}
	for i := range blocks {
		expr := blocks[i].CallerExpression(country)
		if expr == "" {
			continue
		}
		b.WriteString(inboundBlockXML(&blocks[i], dialed, expr, dest.DestinationNumber, tenant))
	}

	// The caller rules come next, each with its own destination, then the
	// route for everyone else.
	for i, r := range dest.CallerRules {
		expr := r.CallerExpression(country)
		if expr == "" {
			continue
		}
		d := *dest
		d.DestinationType, d.DestinationTarget, d.DestinationAction = r.DestinationType, r.DestinationTarget, ""
		if r.AlertInfo != "" {
			d.AlertInfo = r.AlertInfo
		}
		if r.QueuePriority != "" {
			d.QueuePriority = r.QueuePriority
		}
		if r.QueueSkillID != nil {
			d.QueueSkillID = r.QueueSkillID
		}
		b.WriteString(h.inboundRouteXML(fmt.Sprintf("caller_rule_%d_%s", i+1, dest.DestinationNumber), dialed, expr, r.Name, &d, tenant))
	}
	b.WriteString(h.inboundRouteXML("inbound_"+dest.DestinationNumber, dialed, "", "", dest, tenant))
	w(`    </context>`)
	w(`  </section>`)
	b.WriteString(`</document>`)
	return b.String()
}

// inboundBlockXML refuses the callers expr matches on one of the tenant's
// numbers.
func inboundBlockXML(block *models.CallBlock, dialed, expr, number string, tenant *models.Tenant) string {
	app, data := callBlockResponse(block)
	var b strings.Builder
	w := func(format string, args ...interface{}) { fmt.Fprintf(&b, format+"\n", args...) }
	w(`      <extension name="call_block_%s">`, block.Ref())
	w(`        <condition field="destination_number" expression="^%s$"/>`, xmlEscape(dialed))
	w(`        <condition field="caller_id_number" expression="%s">`, xmlEscape(expr))
	// So the call record is the tenant's and names the rule.
	w(`          <action application="set" data="domain_name=%s"/>`, xmlEscape(tenant.Domain))
	w(`          <action application="set" data="tenant_id=%d"/>`, tenant.ID)
	w(`          <action application="set" data="call_direction=inbound"/>`)
	w(`          <action application="set" data="inbound_number=%s"/>`, xmlEscape(number))
	w(`          <action application="set" data="%s=%s"/>`, models.CallBlockVar, block.Ref())
	w(`          <action application="%s" data="%s"/>`, app, xmlEscape(data))
	w(`        </condition>`)
	w(`      </extension>`)
	return b.String()
}

// callerMark is where the provider's block for the caller goes in the cached
// dialplan of a number: the tenant and the number.
const callerMark = "      <!-- callsign: provider's call blocks %d %d -->"

var callerMarkRE = regexp.MustCompile(`      <!-- callsign: provider's call blocks (\d+) (\d+) -->\n`)

// contactMark is where the caller's name goes, if they're one of the tenant's
// shared contacts.
const contactMark = "          <!-- callsign: contact's name %d -->"

var contactMarkRE = regexp.MustCompile(`          <!-- callsign: contact's name (\d+) -->\n`)

// withContact gives the caller the name they have in the tenant's contacts.
// It goes in before anything uses the name: prefixes, queues, voicemail, the
// phones and the call record.
func (h *FSHandler) withContact(req *XMLCurlRequest, xml string) string {
	line, looked := "", false
	return contactMarkRE.ReplaceAllStringFunc(xml, func(mark string) string {
		if looked || req.AnyCaller {
			return line
		}
		looked = true
		tenantID, _ := strconv.ParseUint(contactMarkRE.FindStringSubmatch(mark)[1], 10, 64)
		name, err := models.ContactName(h.DB, uint(tenantID), nil, req.CallerIDNumber)
		if err != nil {
			log.Errorf("Contact lookup failed: %v", err)
		}
		if r := []rune(models.CallerNameText(name)); len(r) > 0 {
			line = `          <action application="set_profile_var" data="caller_id_name=` + xmlEscape(string(r[:min(len(r), 80)])) + `"/>` + "\n"
		}
		return line
	})
}

// withCaller puts what depends on the caller into a number's dialplan: the
// provider's call block, if one stops them, and their name.
func (h *FSHandler) withCaller(req *XMLCurlRequest, xml string) string {
	return callerMarkRE.ReplaceAllStringFunc(h.withContact(req, xml), func(mark string) string {
		if req.AnyCaller {
			return ""
		}
		ids := callerMarkRE.FindStringSubmatch(mark)
		tenantID, _ := strconv.ParseUint(ids[1], 10, 64)
		block := models.ProviderBlockFrom(h.DB, models.TenantCountry(h.DB, uint(tenantID)), req.CallerIDNumber)
		if block == nil || models.RecentEmergency(h.DB, uint(tenantID), time.Now()) { // they may be calling back
			return ""
		}
		var tenant models.Tenant
		var dest models.Destination
		if h.DB.First(&tenant, tenantID).Error != nil || h.DB.First(&dest, ids[2]).Error != nil {
			return ""
		}
		return inboundBlockXML(block, regexp.QuoteMeta(req.DestinationNumber), "^"+regexp.QuoteMeta(req.CallerIDNumber)+"$", dest.DestinationNumber, &tenant)
	})
}

// inboundRouteXML is one way into the tenant from a number: for the
// callers the expression matches (a caller rule), or for everyone if it is
// empty.
func (h *FSHandler) inboundRouteXML(name, dialed, caller, rule string, dest *models.Destination, tenant *models.Tenant) string {
	var b strings.Builder
	w := func(format string, args ...interface{}) {
		b.WriteString(fmt.Sprintf(format, args...))
		b.WriteString("\n")
	}
	w(`      <extension name="%s">`, xmlEscape(name))
	if caller == "" {
		w(`        <condition field="destination_number" expression="^%s$">`, xmlEscape(dialed))
	} else {
		w(`        <condition field="destination_number" expression="^%s$"/>`, xmlEscape(dialed))
		w(`        <condition field="caller_id_number" expression="%s">`, xmlEscape(caller))
		w(`          <action application="set" data="%s=%s"/>`, models.CallerRuleVar, xmlEscape(rule))
	}
	// Tenant context for everything that runs after this: call control,
	// the ESL modules, CDRs.
	w(`          <action application="set" data="domain_name=%s"/>`, xmlEscape(tenant.Domain))
	w(`          <action application="set" data="domain_uuid=%s"/>`, tenant.UUID.String())
	w(`          <action application="set" data="tenant_id=%d"/>`, tenant.ID)
	w(`          <action application="set" data="call_direction=inbound"/>`)
	w(`          <action application="set" data="inbound_number=%s"/>`, xmlEscape(dest.DestinationNumber))
	w(contactMark, tenant.ID)
	w(`          <action application="set" data="limit_ignore_transfer=true"/>`)
	w(`          <action application="limit" data="%s"/>`, xmlEscape(models.InboundLineLimit(h.DB, tenant.ID, time.Now())))
	for _, v := range models.LanguageVars(tenant.ID, models.Language(h.DB, tenant.ID, nil)) {
		w(`          <action application="set" data="%s=%s"/>`, v[0], xmlEscape(v[1]))
	}
	if dest.CallerIDNamePrefix != "" {
		w(`          <action application="set" data="effective_caller_id_name=%s${caller_id_name}"/>`, xmlEscape(models.CallerNameText(dest.CallerIDNamePrefix)))
	}
	if dest.CallerIDNumberPrefix != "" {
		w(`          <action application="set" data="effective_caller_id_number=%s${caller_id_number}"/>`, xmlEscape(dest.CallerIDNumberPrefix))
	}
	if a := models.AlertInfoHeader(dest.AlertInfo); a != "" {
		w(`          <action application="set" data="%s=%s"/>`, models.NumberAlertInfoVar, xmlEscape(a))
		w(`          <action application="set" data="sip_h_Alert-Info=%s"/>`, xmlEscape(a))
	}
	for _, v := range dest.QueueWants.Vars() {
		w(`          <action application="set" data="%s=%s"/>`, v[0], xmlEscape(v[1]))
	}
	if dest.RecordEnabled {
		w(`          <action application="set" data="record_session=true"/>`)
	}
	if dest.AccountCode != "" {
		w(`          <action application="set" data="accountcode=%s"/>`, xmlEscape(dest.AccountCode))
	}
	b.WriteString(h.faxDetectActions(dest, tenant))
	if caller == "" && dest.ReturnHours > 0 {
		// Comes back here when they can't be put through to anyone.
		w(`          <action application="set" data="%s=%d"/>`, models.ReturningVar, dest.ID)
		b.WriteString(route.SocketActions(route.CallControl, "          "))
	}

	var action destinationAction
	if dest.DestinationType == models.DestCustom {
		// Checked by the dialplan guard when it was saved.
		app, data, _ := strings.Cut(strings.TrimSpace(dest.DestinationAction), " ")
		action = destinationAction{App: app, Data: data}
		if app == "" {
			action = destinationAction{App: "hangup", Data: "UNALLOCATED_NUMBER"}
		}
	} else {
		typ, target := dest.DestinationType, dest.DestinationTarget
		if target == "" && dest.DestinationAction != "" { // not yet migrated
			typ, target = models.ParseLegacyDestinationAction(typ, dest.DestinationAction)
		}
		action = h.buildDestinationAction(typ, target, tenant.Domain)
	}
	if action.Data != "" {
		escape := xmlEscape
		if dest.DestinationType == models.DestCustom {
			escape = xmlEscapeRaw
		}
		w(`          <action application="%s" data="%s"/>`, xmlEscape(action.App), escape(action.Data))
	} else {
		w(`          <action application="%s"/>`, xmlEscape(action.App))
	}
	w(`        </condition>`)
	w(`      </extension>`)
	return b.String()
}

// faxDetectActions answers the call and listens for fax tones for a few
// seconds: a fax goes to the number's fax detection box, any other call
// carries on to the destination.
func (h *FSHandler) faxDetectActions(dest *models.Destination, tenant *models.Tenant) string {
	if dest.FaxDetectBoxID == nil || dest.DestinationType == models.DestFaxBox ||
		!models.ModuleEnabled(h.DB, tenant.ID, models.ModuleFax) {
		return ""
	}
	box, ok := models.FaxBoxByID(h.DB, tenant.ID, *dest.FaxDetectBoxID)
	if !ok {
		return ""
	}
	target := route.FaxReceiveExtension(box.ID) + " XML " + tenant.Domain
	var b strings.Builder
	a := func(app, data string) {
		if data == "" {
			b.WriteString(`          <action application="` + app + `"/>` + "\n")
			return
		}
		b.WriteString(`          <action application="` + app + `" data="` + xmlEscape(data) + `"/>` + "\n")
	}
	a("set", "fax_detect_box_id="+strconv.Itoa(int(box.ID)))
	a("answer", "")
	// Detection stops on its own a second after the window, should the
	// stop below be skipped.
	a("spandsp_start_fax_detect", fmt.Sprintf("transfer '%s' %d", target, route.FaxDetectSeconds+1))
	a("sleep", strconv.Itoa(route.FaxDetectSeconds*1000))
	a("spandsp_stop_fax_detect", "")
	return b.String()
}

// sharedContexts hold rows from every tenant by design: inbound routes all
// live in "public".
var sharedContexts = map[string]bool{"public": true, "default": true}

// scopeDialplans limits stored dialplans to the ones that belong in ctx:
// rows saved in ctx itself, plus "${domain_name}" rows that are system-owned
// or owned by the tenant whose domain ctx is. A tenant's rows never reach
// another tenant's context.
func (h *FSHandler) scopeDialplans(q *gorm.DB, ctx string) *gorm.DB {
	var tenantID uint
	h.DB.Model(&models.Tenant{}).Select("id").Where("domain = ?", ctx).Limit(1).Scan(&tenantID)
	if sharedContexts[ctx] {
		return q.Where("(dialplan_context = ? OR (dialplan_context = ? AND (tenant_id IS NULL OR tenant_id = ?)))",
			ctx, "${domain_name}", tenantID)
	}
	return q.Where("dialplan_context IN ? AND (tenant_id IS NULL OR tenant_id = ?)",
		[]string{ctx, "${domain_name}"}, tenantID)
}

// findDialplanByPattern routes a call in to a number no tenant has: by a
// plan of hand-written XML that matches the number, else by the provider's
// own plans for these calls.
func (h *FSHandler) findDialplanByPattern(req *XMLCurlRequest) string {
	// Search existing dialplans for matching conditions
	var dialplans []models.Dialplan
	h.scopeDialplans(h.DB.Where("enabled = ?", true), req.Context).
		Preload("Details", "enabled = ? AND detail_type = 'condition'", true).Find(&dialplans)

	for _, dp := range dialplans {
		for _, detail := range dp.Details {
			if detail.ConditionField == "destination_number" && detail.ConditionExpression != "" {
				// Actually test the regex against the destination number
				re, err := regexp.Compile(detail.ConditionExpression)
				if err != nil {
					continue // Invalid regex, skip
				}
				if !re.MatchString(req.DestinationNumber) {
					continue // Doesn't match
				}
				if dp.DialplanXML != "" {
					// Return the pre-generated XML wrapped in document
					var b strings.Builder
					b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="no"?>`)
					b.WriteString("\n")
					b.WriteString(`<document type="freeswitch/xml">`)
					b.WriteString("\n")
					b.WriteString(`  <section name="dialplan" description="Dialplan">`)
					b.WriteString("\n")
					b.WriteString(fmt.Sprintf(`    <context name="%s">`, xmlEscape(req.Context)))
					b.WriteString("\n")
					b.WriteString(dp.DialplanXML)
					b.WriteString("\n")
					b.WriteString(`    </context>`)
					b.WriteString("\n")
					b.WriteString(`  </section>`)
					b.WriteString("\n")
					b.WriteString(`</document>`)
					return b.String()
				}
			}
		}
	}
	return h.unknownNumberPlans(req)
}

// unknownNumberPlans is the provider's plans for calls in to numbers no
// tenant has, in order. Tenants' old inbound routes and the plans for calls
// tenants make are not for these.
func (h *FSHandler) unknownNumberPlans(req *XMLCurlRequest) string {
	if req.Context != "public" {
		return ""
	}
	var plans []models.Dialplan
	h.DB.Where("tenant_id IS NULL AND enabled = ? AND dialplan_context = ? AND COALESCE(dialplan_xml, '') = ''", true, "public").
		Order("dialplan_order ASC, id ASC").Find(&plans)
	var b strings.Builder
	for i := range plans {
		b.WriteString(h.buildDialplanFromDetails(&plans[i]))
	}
	if b.Len() == 0 {
		return ""
	}
	return `<?xml version="1.0" encoding="UTF-8" standalone="no"?>
<document type="freeswitch/xml">
  <section name="dialplan" description="Dialplan">
    <context name="public">
` + b.String() + `    </context>
  </section>
</document>`
}

// buildDialplanFromDetails generates XML from dialplan details (conditions/actions)
func (h *FSHandler) buildDialplanFromDetails(dp *models.Dialplan) string {
	// Load details
	var details []models.DialplanDetail
	h.DB.Where("dialplan_uuid = ? AND enabled = ?", dp.UUID, true).
		Order("detail_group ASC, detail_order ASC").
		Find(&details)

	if len(details) == 0 {
		return ""
	}

	var b strings.Builder

	continueStr := ""
	if dp.Continue {
		continueStr = ` continue="true"`
	}

	b.WriteString(fmt.Sprintf(`      <extension name="%s"%s>`, xmlEscape(dp.DialplanName), continueStr))
	b.WriteString("\n")

	// Group details by condition groups
	currentGroup := -1
	inCondition := false

	for _, detail := range details {
		// Start new condition group
		if detail.DetailGroup != currentGroup {
			if inCondition {
				b.WriteString(`        </condition>`)
				b.WriteString("\n")
			}
			currentGroup = detail.DetailGroup
			inCondition = false
		}

		switch detail.DetailType {
		case "condition":
			if inCondition {
				b.WriteString(`        </condition>`)
				b.WriteString("\n")
			}
			breakStr := ""
			if detail.ConditionBreak != "" {
				breakStr = fmt.Sprintf(` break="%s"`, xmlEscape(detail.ConditionBreak))
			}
			b.WriteString(fmt.Sprintf(`        <condition field="%s" expression="%s"%s>`,
				xmlEscape(detail.ConditionField),
				xmlEscape(detail.ConditionExpression),
				breakStr))
			b.WriteString("\n")
			inCondition = true

		case "action":
			b.WriteString(fmt.Sprintf(`          <action application="%s" data="%s"/>`,
				xmlEscape(detail.ActionApplication),
				xmlEscapeRaw(detail.ActionData)))
			b.WriteString("\n")

		case "anti-action":
			b.WriteString(fmt.Sprintf(`          <anti-action application="%s" data="%s"/>`,
				xmlEscape(detail.ActionApplication),
				xmlEscapeRaw(detail.ActionData)))
			b.WriteString("\n")
		}
	}

	if inCondition {
		b.WriteString(`        </condition>`)
		b.WriteString("\n")
	}

	b.WriteString(`      </extension>`)
	b.WriteString("\n")

	return b.String()
}

// buildFeatureCodeDialplans generates dialplan XML for all feature codes
func (h *FSHandler) buildFeatureCodeDialplans(req *XMLCurlRequest) string {
	// Get domain from context (context is often the domain name)
	domain := req.Context
	if domain == "default" || domain == "" {
		domain = req.Domain
	}

	// Find tenant by domain
	var tenant models.Tenant
	if err := h.DB.Where("domain = ?", domain).First(&tenant).Error; err != nil {
		// No tenant found — no feature codes to generate
		return ""
	}

	// Get feature codes (strictly per-tenant, no global fallback)
	var featureCodes []models.FeatureCode
	h.DB.Where(
		"tenant_id = ? AND enabled = ?",
		tenant.ID, true,
	).Order(`"order" ASC`).Find(&featureCodes)

	// Leave out codes whose capability module is off for this tenant.
	kept := featureCodes[:0]
	moduleOn := map[models.ModuleKey]bool{}
	for _, fc := range featureCodes {
		if mod, ok := models.ModuleForFeatureCodeAction(fc.Action); ok {
			on, seen := moduleOn[mod]
			if !seen {
				on = models.ModuleEnabled(h.DB, tenant.ID, mod)
				moduleOn[mod] = on
			}
			if !on {
				continue
			}
		}
		kept = append(kept, fc)
	}
	featureCodes = kept

	speedDials := models.ActiveSpeedDials(h.DB, tenant.ID)
	if len(featureCodes) == 0 && len(speedDials) == 0 {
		return ""
	}

	var b strings.Builder
	// Speed dial lists answer their own codes, whatever the prefix.
	for _, g := range speedDials {
		fmt.Fprintf(&b, `      <extension name="speed_dial_%d" continue="false">
        <condition field="destination_number" expression="%s">
`, g.ID, xmlEscape(g.DialplanExpression()))
		b.WriteString(route.SocketActions(route.FeatureCodes, "          "))
		b.WriteString("        </condition>\n      </extension>\n")
	}

	// A phone key with a feature's lamp dials the lamp's name.
	fmt.Fprintf(&b, `      <extension name="lamp_keys" continue="false">
        <condition field="destination_number" expression="%s">
`, xmlEscape(models.LampKeyExpression))
	b.WriteString(route.SocketActions(route.FeatureCodes, "          "))
	b.WriteString("        </condition>\n      </extension>\n")

	// Add comment for clarity
	b.WriteString(`      <!-- Feature Codes -->`)
	b.WriteString("\n")

	for _, fc := range featureCodes {
		condition := fc.DialplanExpression()

		b.WriteString(fmt.Sprintf(`      <extension name="fc_%s" continue="false">`, xmlEscape(fc.Name)))
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`        <condition field="destination_number" expression="%s">`, xmlEscape(condition)))
		b.WriteString("\n")

		// Set feature code info as channel variables
		b.WriteString(fmt.Sprintf(`          <action application="set" data="feature_code_uuid=%s"/>`, fc.UUID.String()))
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`          <action application="set" data="feature_code_action=%s"/>`, string(fc.Action)))
		b.WriteString("\n")

		// Route to featurecodes ESL socket for processing
		if models.IsInCallFunction(fc.Function) {
			b.WriteString(route.InCallSocketActions(route.FeatureCodes, "          "))
			if fc.Function == models.FnTransferAttended {
				b.WriteString(consultActions)
			}
		} else {
			b.WriteString(route.SocketActions(route.FeatureCodes, "          "))
		}

		b.WriteString(`        </condition>`)
		b.WriteString("\n")
		b.WriteString(`      </extension>`)
		b.WriteString("\n")
	}

	return b.String()
}

// consultActions place an attended transfer's second call, after the
// feature code module has set who to call. It can't run from the module:
// going back to the first call rebuilds its bridge, which FreeSWITCH only
// finishes once the module's socket is out of the way. When the extension
// hangs up, att_xfer joins the other two. When the second call never
// connected, the line after it clears up; otherwise the end of that call has.
var consultActions = fmt.Sprintf(`          <action application="att_xfer" data="${%s}"/>
          <action application="execute_extension" data="%s"/>
`, models.InCallConsultVar, models.InCallForget)

// buildVoicemailDialplans adds the internal deposit extension
// vmdeposit-<mailbox> to a tenant's context. Inbound routes, IVRs and time
// conditions with a "voicemail" destination transfer here, and it sends the
// caller to CallSign's voicemail module to leave a message. The dialable
// code (*99<mailbox> by default) is a normal feature code, so tenants can
// renumber or remove it. Call control's own no-answer/busy fallback hands
// calls to the module directly.
//
// When voicemail is turned off for the tenant, the extension still exists
// but only says "not available", so a destination that still points at
// voicemail ends cleanly instead of failing to route.
func (h *FSHandler) buildVoicemailDialplans(req *XMLCurlRequest) string {
	domain := req.Context
	if domain == "default" || domain == "" {
		domain = req.Domain
	}
	var tenant models.Tenant
	if err := h.DB.Where("domain = ?", domain).First(&tenant).Error; err != nil {
		return ""
	}
	expr := "^" + regexp.QuoteMeta(route.VoicemailDepositPrefix) + `(\d+)$`
	var b strings.Builder
	b.WriteString("      <!-- Voicemail deposit (internal) -->\n")
	b.WriteString(`      <extension name="voicemail_deposit" continue="false">` + "\n")
	b.WriteString(`        <condition field="destination_number" expression="` + xmlEscape(expr) + `">` + "\n")
	if !models.ModuleEnabled(h.DB, tenant.ID, models.ModuleVoicemail) {
		b.WriteString(`          <action application="answer"/>` + "\n")
		b.WriteString(`          <action application="playback" data="voicemail/vm-not_available_no_voicemail.wav"/>` + "\n")
		b.WriteString(`          <action application="hangup"/>` + "\n")
	} else {
		b.WriteString(`          <action application="set" data="voicemail_action=deposit"/>` + "\n")
		b.WriteString(`          <action application="set" data="voicemail_id=$1"/>` + "\n")
		b.WriteString(fmt.Sprintf(`          <action application="set" data="domain_name=%s"/>`, xmlEscape(tenant.Domain)) + "\n")
		b.WriteString(route.SocketActions(route.Voicemail, "          "))
	}
	b.WriteString("        </condition>\n")
	b.WriteString("      </extension>\n")
	return b.String()
}

// buildFaxDialplans adds the internal fax receive extension faxbox-<box id>
// to a tenant's context. Inbound numbers and other destinations of type
// fax_box transfer here, and it hands the call to CallSign's fax module,
// which answers and receives the fax into the box. With fax turned off
// for the tenant the call is refused instead.
func (h *FSHandler) buildFaxDialplans(req *XMLCurlRequest) string {
	domain := req.Context
	if domain == "default" || domain == "" {
		domain = req.Domain
	}
	var tenant models.Tenant
	if err := h.DB.Where("domain = ?", domain).First(&tenant).Error; err != nil {
		return ""
	}
	expr := "^" + regexp.QuoteMeta(route.FaxReceivePrefix) + `(\d+)$`
	var b strings.Builder
	b.WriteString("      <!-- Fax receive (internal) -->\n")
	b.WriteString(`      <extension name="fax_receive" continue="false">` + "\n")
	b.WriteString(`        <condition field="destination_number" expression="` + xmlEscape(expr) + `">` + "\n")
	if !models.ModuleEnabled(h.DB, tenant.ID, models.ModuleFax) {
		b.WriteString(`          <action application="hangup" data="FACILITY_NOT_SUBSCRIBED"/>` + "\n")
	} else {
		b.WriteString(`          <action application="set" data="fax_box_id=$1"/>` + "\n")
		b.WriteString(fmt.Sprintf(`          <action application="set" data="domain_name=%s"/>`, xmlEscape(tenant.Domain)) + "\n")
		b.WriteString(route.SocketActions(route.Fax, "          "))
	}
	b.WriteString("        </condition>\n")
	b.WriteString("      </extension>\n")
	return b.String()
}

// buildTimeConditionDialplans generates dialplan XML for time conditions and call flows
func (h *FSHandler) buildTimeConditionDialplans(req *XMLCurlRequest) string {
	// Get domain from context
	domain := req.Context
	if domain == "default" || domain == "" {
		domain = req.Domain
	}

	// Find tenant by domain
	var tenant models.Tenant
	if err := h.DB.Where("domain = ?", domain).First(&tenant).Error; err != nil {
		return ""
	}

	var b strings.Builder

	// 1. Time conditions
	var timeConditions []models.TimeCondition
	h.DB.Where("tenant_id = ? AND enabled = ?", tenant.ID, true).Order("extension").Find(&timeConditions)
	for i := range timeConditions {
		if timeConditions[i].Extension != "" {
			b.WriteString(h.buildTimeConditionXML(&timeConditions[i], &tenant, domain))
		}
	}

	// 2. Generate Call Flows (Day/Night toggles)
	var callFlows []models.CallFlow
	h.DB.Where("tenant_id = ? AND enabled = ?", tenant.ID, true).Find(&callFlows)

	for _, cf := range callFlows {
		if cf.Extension == "" {
			continue
		}

		b.WriteString(fmt.Sprintf(`      <!-- Call Flow: %s -->`, xmlEscape(cf.Name)))
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`      <extension name="cf_%s" continue="false">`, cf.UUID.String()))
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`        <condition field="destination_number" expression="^%s$">`, xmlEscape(cf.Extension)))
		b.WriteString("\n")

		// Route based on current state index
		var destType, destValue string
		if len(cf.Destinations) > 0 && cf.CurrentState < len(cf.Destinations) {
			dest := cf.Destinations[cf.CurrentState]
			destType = dest.DestType
			destValue = dest.DestValue
		}

		action := h.buildDestinationAction(destType, destValue, domain)
		b.WriteString(fmt.Sprintf(`          <action application="set" data="call_flow_uuid=%s"/>`, cf.UUID.String()))
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`          <action application="set" data="call_flow_state=%d"/>`, cf.CurrentState))
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`          <action application="%s" data="%s"/>`,
			action.App, xmlEscape(action.Data)))

		b.WriteString("\n")

		b.WriteString(`        </condition>`)
		b.WriteString("\n")
		b.WriteString(`      </extension>`)
		b.WriteString("\n")
	}

	return b.String()
}

// buildTimeConditionXML generates a time condition as a run of extensions
// that all match the condition's extension number, tried in order:
//
//  1. one per holiday date (from its holiday list), to the holiday destination
//  2. one per time window, to the match destination (windows are OR'd)
//  3. a last one, to the no-match destination
//
// Each extension's first condition matches the dialed number with the default
// break="on-false", so a call to any other number skips the whole run. The
// first condition also sets the condition's timezone inline, which FreeSWITCH
// uses for the time checks that follow.
func (h *FSHandler) buildTimeConditionXML(tc *models.TimeCondition, tenant *models.Tenant, domain string) string {
	var b strings.Builder
	w := func(format string, args ...interface{}) {
		b.WriteString(fmt.Sprintf(format, args...))
		b.WriteString("\n")
	}
	numExpr := "^" + regexp.QuoteMeta(tc.Extension) + "$"
	tz := ""
	if tc.Timezone != "" {
		if _, err := time.LoadLocation(tc.Timezone); err == nil {
			tz = tc.Timezone
		}
	}
	action := func(tag string, a destinationAction) {
		if a.Data != "" {
			w(`          <%s application="%s" data="%s"/>`, tag, xmlEscape(a.App), xmlEscape(a.Data))
		} else {
			w(`          <%s application="%s"/>`, tag, xmlEscape(a.App))
		}
	}
	open := func(name string, hasTimeCheck bool) {
		w(`      <extension name="%s" continue="false">`, xmlEscape(name))
		if !hasTimeCheck {
			w(`        <condition field="destination_number" expression="%s">`, xmlEscape(numExpr))
			return
		}
		if tz != "" {
			w(`        <condition field="destination_number" expression="%s">`, xmlEscape(numExpr))
			w(`          <action application="set" data="timezone=%s" inline="true"/>`, xmlEscape(tz))
			w(`        </condition>`)
		} else {
			w(`        <condition field="destination_number" expression="%s"/>`, xmlEscape(numExpr))
		}
	}
	closeExt := func() {
		w(`        </condition>`)
		w(`      </extension>`)
	}
	base := "tc_" + tc.UUID.String()
	w(`      <!-- Time Condition: %s -->`, xmlEscape(tc.Name))

	// 1. Holidays
	holidayAction := h.buildDestinationAction(tc.NoMatchDestType, tc.NoMatchDestValue, domain)
	if tc.HolidayDestType != "" {
		holidayAction = h.buildDestinationAction(tc.HolidayDestType, tc.HolidayDestValue, domain)
	}
	for i, d := range h.timeConditionHolidays(tc) {
		open(fmt.Sprintf("%s_h%d", base, i), true)
		w(`        <condition date-time="%s 00:00:00~%s 23:59:59">`, d, d)
		action("action", holidayAction)
		closeExt()
	}

	// 2. Time windows
	match := h.buildDestinationAction(tc.MatchDestType, tc.MatchDestValue, domain)
	rules := tc.EffectiveRules()
	if len(rules) == 0 {
		open(base, false) // no schedule: always the match destination
		action("action", match)
		closeExt()
		return b.String()
	}
	n := 0
	for _, r := range rules {
		for _, expr := range timeRuleExpressions(r) {
			if expr == "" { // every day, all day
				open(fmt.Sprintf("%s_r%d", base, n), false)
			} else {
				open(fmt.Sprintf("%s_r%d", base, n), true)
				w(`        <condition %s>`, expr)
			}
			action("action", match)
			closeExt()
			n++
		}
	}

	// 3. Outside every window
	open(base+"_nomatch", false)
	action("action", h.buildDestinationAction(tc.NoMatchDestType, tc.NoMatchDestValue, domain))
	closeExt()
	return b.String()
}

var hhmm = regexp.MustCompile(`^([01]?\d|2[0-3]):[0-5]\d$`)

// timeRuleExpressions turns a window into FreeSWITCH condition attributes.
// A window that crosses midnight (22:00-06:00) becomes two. "" means the
// window always matches.
func timeRuleExpressions(r models.TimeRule) []string {
	var wday string
	if len(r.Weekdays) > 0 && len(r.Weekdays) < 7 {
		days := make([]string, 0, len(r.Weekdays))
		for _, d := range r.Weekdays {
			if d >= 0 && d <= 6 {
				days = append(days, fmt.Sprintf("%d", d+1)) // FreeSWITCH: Sunday=1
			}
		}
		wday = fmt.Sprintf(`wday="%s"`, strings.Join(days, ","))
	}
	with := func(tod string) string {
		parts := []string{}
		if wday != "" {
			parts = append(parts, wday)
		}
		if tod != "" {
			parts = append(parts, fmt.Sprintf(`time-of-day="%s"`, tod))
		}
		return strings.Join(parts, " ")
	}
	if !hhmm.MatchString(r.StartTime) || !hhmm.MatchString(r.EndTime) {
		return []string{with("")}
	}
	start, end := clockMinutes(r.StartTime), clockMinutes(r.EndTime)
	switch {
	case start == end || (start == 0 && end >= 23*60+59):
		return []string{with("")} // all day
	case start < end:
		return []string{with(clock(start) + "-" + clock(end))}
	default: // crosses midnight
		return []string{with(clock(start) + "-23:59:59"), with("00:00-" + clock(end))}
	}
}

func clockMinutes(hm string) int {
	var h, m int
	fmt.Sscanf(hm, "%d:%d", &h, &m)
	return h*60 + m
}

func clock(min int) string { return fmt.Sprintf("%02d:%02d", min/60, min%60) }

// timeConditionHolidays returns YYYY-MM-DD dates from the condition's holiday
// list (same tenant, enabled) and its older inline dates.
func (h *FSHandler) timeConditionHolidays(tc *models.TimeCondition) []string {
	seen := map[string]bool{}
	var out []string
	add := func(d string) {
		if _, err := time.Parse("2006-01-02", d); err == nil && !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	if tc.HolidayListID != nil {
		var list models.HolidayList
		if h.DB.Where("id = ? AND tenant_id = ? AND enabled = ?", *tc.HolidayListID, tc.TenantID, true).
			First(&list).Error == nil {
			var dates []models.HolidayDate
			if json.Unmarshal(list.Dates, &dates) == nil {
				for _, d := range dates {
					add(d.Date)
				}
			}
		}
	}
	for _, d := range tc.Holidays {
		add(d)
	}
	sort.Strings(out)
	return out
}

// destinationAction holds parsed destination action
type destinationAction struct {
	App  string
	Data string
}

// dialable is what may be transferred to inside a tenant's context as-is.
var dialable = regexp.MustCompile(`^[0-9*#+]+$`)

// buildDestinationAction converts a destination type and target into an
// action in the tenant's own context. Ring groups, queues, IVRs, time
// conditions, conferences and call flows may be named by id or extension;
// they resolve to their extension, which the tenant's context routes.
func (h *FSHandler) buildDestinationAction(destType, destValue, domain string) destinationAction {
	if destType == "playback" {
		return destinationAction{App: "playback", Data: strings.TrimSpace(destValue)}
	}
	var tenant models.Tenant
	h.DB.Select("id").Where("domain = ?", domain).First(&tenant)
	a, ok := models.ResolveDestination(h.DB, tenant.ID, domain, destType, destValue)
	if !ok {
		log.Warnf("Destination %s %q not found in %s", destType, destValue, domain)
	}
	return destinationAction{App: a.App, Data: a.Data}
}

var pageNumberRe = regexp.MustCompile(`^[0-9*#]{1,16}$`)

// buildPageGroupDialplans sends a call to a paging group's own number to
// the feature code module, which runs the page (featurecodes/paging.go).
// Before this, only the page feature code could reach a group.
func (h *FSHandler) buildPageGroupDialplans(req *XMLCurlRequest) string {
	domain := req.Context
	if domain == "default" || domain == "" {
		domain = req.Domain
	}
	var tenant models.Tenant
	if err := h.DB.Where("domain = ?", domain).First(&tenant).Error; err != nil {
		return ""
	}
	var groups []models.PageGroup
	h.DB.Where("tenant_id = ? AND enabled = ? AND extension != ''", tenant.ID, true).Find(&groups)
	var b strings.Builder
	for _, g := range groups {
		if !pageNumberRe.MatchString(g.Extension) {
			continue
		}
		fmt.Fprintf(&b, "      <extension name=\"page_%d\" continue=\"false\">\n", g.ID)
		fmt.Fprintf(&b, "        <condition field=\"destination_number\" expression=\"^%s$\">\n", regexp.QuoteMeta(g.Extension))
		fmt.Fprintf(&b, "          <action application=\"set\" data=\"page_group_uuid=%s\"/>\n", g.UUID)
		fmt.Fprintf(&b, "          <action application=\"set\" data=\"domain_name=%s\"/>\n", xmlEscape(tenant.Domain))
		b.WriteString(route.SocketActions(route.FeatureCodes, "          "))
		b.WriteString("        </condition>\n      </extension>\n")
	}
	return b.String()
}

// buildRingGroupDialplans generates dialplan entries for ring groups
func (h *FSHandler) buildRingGroupDialplans(req *XMLCurlRequest) string {
	domain := req.Context
	if domain == "default" || domain == "" {
		domain = req.Domain
	}

	var tenant models.Tenant
	if err := h.DB.Where("domain = ?", domain).First(&tenant).Error; err != nil {
		return ""
	}

	var ringGroups []models.RingGroup
	h.DB.Where("tenant_id = ? AND enabled = ? AND extension != ''", tenant.ID, true).Find(&ringGroups)

	if len(ringGroups) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString(`      <!-- Ring Groups -->`)
	b.WriteString("\n")

	for _, rg := range ringGroups {
		b.WriteString(fmt.Sprintf(`      <extension name="rg_%s" continue="false">`, xmlEscape(rg.Name)))
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`        <condition field="destination_number" expression="^%s$">`, xmlEscape(rg.Extension)))
		b.WriteString("\n")

		// Set ring group info as variables
		b.WriteString(fmt.Sprintf(`          <action application="set" data="ring_group_uuid=%s"/>`, rg.UUID.String()))
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`          <action application="set" data="ring_group_name=%s"/>`, xmlEscape(rg.Name)))
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`          <action application="set" data="ring_group_strategy=%s"/>`, xmlEscape(string(rg.Strategy))))
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`          <action application="set" data="domain_name=%s"/>`, xmlEscape(tenant.Domain)))
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`          <action application="set" data="tenant_id=%d"/>`, tenant.ID))
		b.WriteString("\n")

		// Call control adds the caller name prefix and ring tone.
		b.WriteString(`          <action application="set" data="hangup_after_bridge=true"/>`)
		b.WriteString("\n")
		b.WriteString(`          <action application="set" data="continue_on_fail=true"/>`)
		b.WriteString("\n")

		// Route to callcontrol ESL socket for ring group handling
		b.WriteString(route.SocketActions(route.CallControl, "          "))

		b.WriteString(`        </condition>`)
		b.WriteString("\n")
		b.WriteString(`      </extension>`)
		b.WriteString("\n")
	}

	return b.String()
}

// buildBridgeDialplans rings a SIP address outside the system for each of
// the tenant's bridge numbers. If nothing answers, the call ends with the
// far end's reason.
func (h *FSHandler) buildBridgeDialplans(req *XMLCurlRequest) string {
	domain := req.Context
	if domain == "default" || domain == "" {
		domain = req.Domain
	}
	var tenant models.Tenant
	if h.DB.Where("domain = ?", domain).First(&tenant).Error != nil || !tenant.Enabled { // they lead outside
		return ""
	}
	ring := models.CountryOfSettings(tenant.Settings).Ring
	var bridges []models.Bridge
	h.DB.Where("tenant_id = ? AND enabled = ?", tenant.ID, true).Order("id").Find(&bridges)
	var b strings.Builder
	for i := range bridges {
		dial := bridges[i].DialString()
		if dial == "" {
			continue
		}
		fmt.Fprintf(&b, `      <extension name="bridge_%d" continue="false">
        <condition field="destination_number" expression="^%s$">
          <action application="set" data="domain_name=%s"/>
          <action application="set" data="tenant_id=%d"/>
          <action application="set" data="hangup_after_bridge=true"/>
          <action application="set" data="continue_on_fail=false"/>
          <action application="set" data="ringback=%s"/>
          <action application="set" data="transfer_ringback=%s"/>
          <action application="bridge" data="%s"/>
        </condition>
      </extension>
`, bridges[i].ID, bridges[i].Extension, xmlEscape(tenant.Domain), tenant.ID, xmlEscape(ring), xmlEscape(ring), xmlEscape(dial))
	}
	return b.String()
}

// buildConferenceDialplans generates dialplan entries for conference rooms
func (h *FSHandler) buildConferenceDialplans(req *XMLCurlRequest) string {
	domain := req.Context
	if domain == "default" || domain == "" {
		domain = req.Domain
	}

	var tenant models.Tenant
	if err := h.DB.Where("domain = ?", domain).First(&tenant).Error; err != nil {
		return ""
	}

	var conferences []models.Conference
	h.DB.Where("tenant_id = ? AND enabled = ? AND extension != ''", tenant.ID, true).Find(&conferences)
	// With the module off the extensions still answer, with "not available",
	// so a transfer to one never falls through to outbound routing.
	moduleOn := models.ModuleEnabled(h.DB, tenant.ID, models.ModuleConference)

	if len(conferences) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString(`      <!-- Conference Rooms -->`)
	b.WriteString("\n")

	for _, conf := range conferences {
		b.WriteString(fmt.Sprintf(`      <extension name="conf_%s" continue="false">`, xmlEscape(conf.Name)))
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`        <condition field="destination_number" expression="^%s$">`, xmlEscape(conf.Extension)))
		b.WriteString("\n")

		b.WriteString(fmt.Sprintf(`          <action application="set" data="conference_uuid=%s"/>`, conf.UUID.String()))
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`          <action application="set" data="domain_name=%s"/>`, xmlEscape(tenant.Domain)))
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`          <action application="set" data="tenant_id=%d"/>`, tenant.ID))
		b.WriteString("\n")

		// Route to conference ESL socket
		if moduleOn {
			b.WriteString(route.SocketActions(route.Conference, "          "))
		} else {
			b.WriteString(moduleUnavailableActions("          "))
		}

		b.WriteString(`        </condition>`)
		b.WriteString("\n")
		b.WriteString(`      </extension>`)
		b.WriteString("\n")
	}

	return b.String()
}

// moduleUnavailableActions answers, plays "cannot be completed as dialed" and
// hangs up. Used for the extensions of a module the tenant has turned off.
func moduleUnavailableActions(indent string) string {
	return indent + `<action application="answer"/>` + "\n" +
		indent + `<action application="playback" data="ivr/ivr-call_cannot_be_completed_as_dialed.wav"/>` + "\n" +
		indent + `<action application="hangup" data="FACILITY_NOT_SUBSCRIBED"/>` + "\n"
}

// buildQueueDialplans generates dialplan entries for call center queues
func (h *FSHandler) buildQueueDialplans(req *XMLCurlRequest) string {
	domain := req.Context
	if domain == "default" || domain == "" {
		domain = req.Domain
	}

	var tenant models.Tenant
	if err := h.DB.Where("domain = ?", domain).First(&tenant).Error; err != nil {
		return ""
	}

	var queues []models.Queue
	h.DB.Where("tenant_id = ? AND enabled = ? AND extension != ''", tenant.ID, true).Find(&queues)
	moduleOn := models.ModuleEnabled(h.DB, tenant.ID, models.ModuleCallCenter)

	if len(queues) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString(`      <!-- Call Center Queues -->`)
	b.WriteString("\n")
	if moduleOn {
		fmt.Fprintf(&b, `      <extension name="queue_survey" continue="false">
        <condition field="destination_number" expression="^%s$">
          <action application="set" data="domain_name=%s"/>
%s        </condition>
      </extension>
`, route.QueueSurvey, xmlEscape(tenant.Domain), route.SocketActions(route.Queue, "          "))
	}

	for _, q := range queues {
		b.WriteString(fmt.Sprintf(`      <extension name="queue_%s" continue="false">`, xmlEscape(q.Name)))
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`        <condition field="destination_number" expression="^%s$">`, xmlEscape(q.Extension)))
		b.WriteString("\n")

		b.WriteString(fmt.Sprintf(`          <action application="set" data="queue_name=%s"/>`, xmlEscape(q.Name)))
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`          <action application="set" data="domain_name=%s"/>`, xmlEscape(tenant.Domain)))
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`          <action application="set" data="tenant_id=%d"/>`, tenant.ID))
		b.WriteString("\n")

		// Route to queue ESL socket
		if moduleOn {
			b.WriteString(route.SocketActions(route.Queue, "          "))
		} else {
			b.WriteString(moduleUnavailableActions("          "))
		}

		b.WriteString(`        </condition>`)
		b.WriteString("\n")
		b.WriteString(`      </extension>`)
		b.WriteString("\n")
	}

	return b.String()
}

// buildIVRDialplans makes each enabled IVR menu's extension reachable in the
// tenant's context. The ESL IVR module looks the menu up by extension within
// the tenant, and runs its flow graph, or its options for a flat menu.
func (h *FSHandler) buildIVRDialplans(req *XMLCurlRequest) string {
	domain := req.Context
	if domain == "default" || domain == "" {
		domain = req.Domain
	}
	var tenant models.Tenant
	if err := h.DB.Where("domain = ?", domain).First(&tenant).Error; err != nil {
		return ""
	}
	var menus []models.IVRMenu
	h.DB.Where("tenant_id = ? AND enabled = ? AND extension <> ''", tenant.ID, true).Order("extension").Find(&menus)
	if len(menus) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("      <!-- IVR menus -->\n")
	for _, m := range menus {
		b.WriteString(fmt.Sprintf("      <extension name=\"ivr_%s\" continue=\"false\">\n", xmlEscape(m.Extension)))
		b.WriteString(fmt.Sprintf("        <condition field=\"destination_number\" expression=\"^%s$\">\n", regexp.QuoteMeta(xmlEscape(m.Extension))))
		b.WriteString(fmt.Sprintf("          <action application=\"set\" data=\"domain_name=%s\"/>\n", xmlEscape(tenant.Domain)))
		b.WriteString(fmt.Sprintf("          <action application=\"set\" data=\"tenant_id=%d\"/>\n", tenant.ID))
		b.WriteString(fmt.Sprintf("          <action application=\"set\" data=\"ivr_menu_uuid=%s\"/>\n", m.UUID.String()))
		b.WriteString(route.SocketActions(route.IVR, "          "))
		b.WriteString("        </condition>\n")
		b.WriteString("      </extension>\n")
	}
	return b.String()
}

// faxLineCondition is the part of an outbound route that hands a fax
// line's call (FaxLineVar set by the directory) to the fax module.
func faxLineCondition(domain string) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf(`        <condition field="${%s}" expression="^.+$" break="on-true">`, route.FaxLineVar) + "\n")
	b.WriteString(fmt.Sprintf(`          <action application="set" data="%s=%s"/>`, route.FaxModeVar, route.FaxModeBridgeOut) + "\n")
	b.WriteString(fmt.Sprintf(`          <action application="set" data="domain_name=%s"/>`, xmlEscape(domain)) + "\n")
	b.WriteString(route.SocketActions(route.Fax, "          "))
	b.WriteString(`          <action application="hangup" data="NORMAL_CLEARING"/>` + "\n")
	b.WriteString(`        </condition>` + "\n")
	return b.String()
}

// buildExtensionDialplans generates per-extension routing that sends calls
// to the ESL socket for multi-device ringing across all registered endpoints.
// For each extension in the tenant, this creates a dialplan entry that:
//  1. Sets extension metadata (UUID, ring strategy, tenant_id)
//  2. Routes to the ESL call control socket which handles ringing all
//     registered endpoints (devices, apps, web clients) per the extension's
//     ring strategy (simultaneous or sequential)
func (h *FSHandler) buildExtensionDialplans(req *XMLCurlRequest) string {
	domain := req.Context
	if domain == "default" || domain == "" {
		domain = req.Domain
	}

	var tenant models.Tenant
	if err := h.DB.Where("domain = ?", domain).First(&tenant).Error; err != nil {
		return ""
	}

	var extensions []models.Extension
	h.DB.Where("tenant_id = ? AND enabled = ?", tenant.ID, true).Find(&extensions)

	if len(extensions) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString(`      <!-- Extension Routing (multi-device) -->`)
	b.WriteString("\n")

	ringTimeout := models.RingTimeoutResolver(h.DB, tenant.ID)
	for _, ext := range extensions {
		b.WriteString(fmt.Sprintf(`      <extension name="ext_%s" continue="false">`, xmlEscape(ext.Extension)))
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`        <condition field="destination_number" expression="^%s$">`, xmlEscape(ext.Extension)))
		b.WriteString("\n")

		// A caller transferred here out of a ring group still has the
		// group's id, which call control would ring again.
		b.WriteString(`          <action application="unset" data="ring_group_uuid"/>`)
		b.WriteString("\n")

		// Set extension metadata
		b.WriteString(fmt.Sprintf(`          <action application="set" data="extension_uuid=%s"/>`, ext.UUID.String()))
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`          <action application="set" data="dialed_extension=%s"/>`, xmlEscape(ext.Extension)))
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`          <action application="set" data="ring_strategy=%s"/>`, xmlEscape(ext.RingStrategy)))
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`          <action application="set" data="domain_name=%s"/>`, xmlEscape(tenant.Domain)))
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`          <action application="set" data="tenant_id=%d"/>`, tenant.ID))
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`          <action application="set" data="call_timeout=%d"/>`, ringTimeout(&ext)))
		b.WriteString("\n")

		// Caller ID for the extension
		if ext.EffectiveCallerIDName != "" {
			b.WriteString(fmt.Sprintf(`          <action application="set" data="callee_id_name=%s"/>`, xmlEscape(ext.EffectiveCallerIDName)))
			b.WriteString("\n")
		}
		if ext.EffectiveCallerIDNumber != "" {
			b.WriteString(fmt.Sprintf(`          <action application="set" data="callee_id_number=%s"/>`, xmlEscape(ext.EffectiveCallerIDNumber)))
			b.WriteString("\n")
		}

		b.WriteString(`          <action application="set" data="hangup_after_bridge=true"/>`)
		b.WriteString("\n")
		b.WriteString(`          <action application="set" data="continue_on_fail=true"/>`)
		b.WriteString("\n")

		// Route to ESL socket for smart multi-device ringing
		// The ESL handler queries all ClientRegistrations for this extension
		// and builds the appropriate dial string based on ring_strategy
		b.WriteString(route.SocketActions(route.CallControl, "          "))

		b.WriteString(`        </condition>`)
		b.WriteString("\n")
		b.WriteString(`      </extension>`)
		b.WriteString("\n")
	}

	return b.String()
}

// languageStep gives calls that have no language yet the tenant's. A phone
// brings its own from the directory.
func (h *FSHandler) languageStep(domain string) string {
	var tenant models.Tenant
	if h.DB.Select("id").Where("domain = ?", domain).First(&tenant).Error != nil {
		return ""
	}
	vars := models.LanguageVars(tenant.ID, models.Language(h.DB, tenant.ID, nil))
	if len(vars) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(`      <extension name="language" continue="true">` + "\n")
	b.WriteString(`        <condition field="${sound_prefix_enforced}" expression="^true$">` + "\n")
	for _, v := range vars {
		b.WriteString(fmt.Sprintf(`          <anti-action application="set" data="%s=%s"/>`, v[0], xmlEscape(v[1])) + "\n")
	}
	b.WriteString("        </condition>\n      </extension>\n")
	return b.String()
}

// numberTranslation rewrites outside numbers dialled in the tenant's
// country to E.164 and starts the dialplan again with that number, so
// everything after it (the call class guard, caller ID, routes) sees one
// form: 4155550100, 14155550100 and 0114… become +1415… and +4…; a UK
// tenant's 020… becomes +4420…. The rules are models.Country.DialRules,
// which call control applies too. E.164 numbers match no rule, so the
// transfer happens once.
func numberTranslation(c models.Country, context string) string {
	var b strings.Builder
	for i, r := range c.DialRules() {
		b.WriteString(fmt.Sprintf(`      <extension name="number_translation_%d">`+"\n", i+1))
		b.WriteString(fmt.Sprintf(`        <condition field="destination_number" expression="%s">`+"\n", xmlEscape(r.Match)))
		// Routing rules may match what was dialled (models.DialledNumber).
		b.WriteString(fmt.Sprintf(`          <action application="set" data="%s=${destination_number}"/>`+"\n", models.DialledVar))
		b.WriteString(fmt.Sprintf(`          <action application="set" data="%s=%s"/>`+"\n", models.DialledAsVar, xmlEscape(r.Replace)))
		b.WriteString(fmt.Sprintf(`          <action application="transfer" data="%s XML %s"/>`+"\n", xmlEscape(r.Replace), xmlEscape(context)))
		b.WriteString(`        </condition>` + "\n")
		b.WriteString(`      </extension>` + "\n")
	}
	return b.String()
}

// tenantOffGuard refuses outside numbers when the tenant is turned off,
// before a stored dial plan can send them out. The routing rules refuse
// them too, shorter ones included (models.PickRule). Emergency numbers are
// shorter than this, and still go through.
func (h *FSHandler) tenantOffGuard(domain string) string {
	var tenant models.Tenant
	if h.DB.Select("id", "enabled").Where("domain = ?", domain).First(&tenant).Error != nil || tenant.Enabled {
		return ""
	}
	return `      <extension name="tenant_off_guard">
        <condition field="destination_number" expression="^\+?\d{7,}$">
          <action application="hangup" data="OUTGOING_CALL_BARRED"/>
        </condition>
      </extension>
`
}

// callClassGuard refuses numbers an extension's permissions rule out,
// whatever route would carry them. toll_allow comes from the directory
// (models.EffectivePermissionsOf); calls without it are not restricted.
// Numbers are E.164 by now (numberTranslation).
//   - "none" (outbound calls off): any number of 7 or more digits. Emergency
//     numbers are shorter, so they still go through.
//   - a list without "international" or "all": numbers outside the
//     tenant's country (models.Country.IsInternational).
func callClassGuard(c models.Country) string {
	return `      <extension name="call_class_guard_outbound" continue="true">
        <condition field="${toll_allow}" expression="^none$"/>
        <condition field="destination_number" expression="^\+?\d{7,}$">
          <action application="hangup" data="OUTGOING_CALL_BARRED"/>
        </condition>
      </extension>
      <extension name="call_class_guard_international" continue="true">
        <condition field="${toll_allow}" expression="^(?!.*\b(all|international)\b).+$"/>
        <condition field="destination_number" expression="` + xmlEscape(c.InternationalExpression()) + `">
          <action application="hangup" data="OUTGOING_CALL_BARRED"/>
        </condition>
      </extension>
`
}

// callerIDStep presents the caller's outbound caller ID on calls to outside
// numbers (7+ digits, or +), and the emergency callback number on
// emergency calls, instead of the extension number. The directory resolves
// both (models.OutboundCallerIDOf, models.EmergencyCallerIDOf); callers
// without them (calls the PBX forwards) keep their caller ID.
func callerIDStep(country models.Country) string {
	emergency := country.EmergencyExpression()
	var b strings.Builder
	step := func(name, varName, dest, target string) {
		b.WriteString(fmt.Sprintf(`      <extension name="%s" continue="true">`+"\n", name))
		b.WriteString(fmt.Sprintf(`        <condition field="${%s}" expression="^.+$"/>`+"\n", varName))
		b.WriteString(fmt.Sprintf(`        <condition field="destination_number" expression="%s">`+"\n", xmlEscape(dest)))
		b.WriteString(fmt.Sprintf(`          <action application="set" data="%s=${%s}"/>`+"\n", target, varName))
		b.WriteString(`        </condition>` + "\n")
		b.WriteString(`      </extension>` + "\n")
	}
	outside := `^\+?\d{7,}$`
	step("outbound_caller_id_number", "outbound_caller_id_number", outside, "effective_caller_id_number")
	step("outbound_caller_id_name", "outbound_caller_id_name", outside, "effective_caller_id_name")
	// Emergency last, so it wins.
	step("emergency_caller_id_number", "emergency_caller_id_number", emergency, "effective_caller_id_number")
	step("emergency_caller_id_name", "emergency_caller_id_name", emergency, "effective_caller_id_name")
	// *67 (featurecodes.handleCallerIDBlock) hides the name too, after the
	// outbound name above would have set it. The number stays for the
	// carrier, behind "Privacy: id".
	b.WriteString(`      <extension name="caller_id_hidden" continue="true">` + "\n")
	b.WriteString(`        <condition field="${callsign_cid_hidden}" expression="^true$">` + "\n")
	b.WriteString(`          <action application="set" data="effective_caller_id_name=Anonymous"/>` + "\n")
	b.WriteString(`        </condition>` + "\n")
	b.WriteString(`      </extension>` + "\n")
	return b.String()
}
