package freeswitch

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"callsign/models"
	"callsign/services/esl/route"
	"callsign/services/xmlcache"

	log "github.com/sirupsen/logrus"
)

// The outside route of a call dialled on a phone. The switch asks for the
// dialplan for every call, with the number and the channel's variables, so
// the rule is chosen here by the same code that routes every other kind of
// call (models.PickRule), and the switch is given that one rule.

// routeMark is where the call's rule goes in the tenant's cached dialplan.
const routeMark = "      <!-- callsign: outbound rule -->"

// outboundRules is what choosing a rule needs, cached with the tenant's
// dialplan and flushed with it, so routing a call costs no more than before
// and goes on for as long if the database can't be reached.
type outboundRules struct {
	TenantID uint                 `json:"tenant_id"`
	Domain   string               `json:"domain"`
	Country  string               `json:"country"`
	Record   bool                 `json:"record"`
	Lines    string               `json:"lines"`           // models.LineVars
	LinesSOS string               `json:"lines_emergency"` // the same without a limit
	Rules    []models.RoutingRule `json:"rules"`
}

func (h *FSHandler) outboundRules(req *XMLCurlRequest) outboundRules {
	key := xmlcache.DialplanKey(req.Context) + ":rules"
	var set outboundRules
	if h.Cache != nil {
		if cached, ok := h.Cache.Get(key); ok && json.Unmarshal([]byte(cached), &set) == nil {
			return set
		}
	}
	set = outboundRules{Domain: req.Context}
	if set.Domain == "default" || set.Domain == "" {
		set.Domain = req.Domain
	}
	set.Country = models.TenantCountryByDomain(h.DB, set.Domain).Code
	var tenant models.Tenant
	if h.DB.Select("id", "domain").Where("domain = ?", set.Domain).First(&tenant).Error == nil {
		set.TenantID = tenant.ID
		set.Record = models.CanRecord(h.DB, tenant.ID)
		set.Lines = models.LineVars(h.DB, tenant.ID, false)
		set.LinesSOS = models.LineVars(h.DB, tenant.ID, true)
	}
	rules, err := models.RoutingRules(h.DB, set.TenantID)
	if err != nil {
		log.WithError(err).Error("Dialplan: outbound rules not loaded")
		return set // not cached: the next call tries again
	}
	set.Rules = rules
	if data, err := json.Marshal(set); err == nil && h.Cache != nil {
		h.Cache.Set(key, string(data), CacheTTL.Dialplan)
	}
	return set
}

// blockMark is where the provider's call block goes, if one stops the call.
const blockMark = "      <!-- callsign: provider's call blocks -->"

// withRoute puts what depends on the call into the tenant's dialplan: the
// provider's call block, and its outside route, if it has them.
func (h *FSHandler) withRoute(req *XMLCurlRequest, xml string) string {
	if strings.Contains(xml, blockMark) {
		xml = strings.Replace(xml, blockMark+"\n", h.providerBlockTo(req.DestinationNumber), 1)
	}
	if !strings.Contains(xml, routeMark) {
		return xml
	}
	return strings.Replace(xml, routeMark, h.buildOutboundRoute(req), 1)
}

// buildOutboundRoute is the dialplan entry that sends this call out, or
// refuses it. It is empty when no rule takes the number.
func (h *FSHandler) buildOutboundRoute(req *XMLCurlRequest) string {
	if req.DestinationNumber == "" {
		return ""
	}
	set := h.outboundRules(req)
	pick, err := models.PickRule(h.DB, set.TenantID, models.CountryByCode(set.Country), h.rulesFor(set, req.DestinationNumber), req.routeCall())
	if errors.Is(err, models.ErrCallLimit) || errors.Is(err, models.ErrCountryOff) {
		models.LogCallStep(h.DB, set.TenantID, req.ChannelUUID, models.StepBlocked, pick.Refusal(err), pick.Number)
	}
	return h.outboundRouteXML(req, set, pick, err)
}

// rulesFor leaves out the rules that aren't tried for this number because
// the tenant has it itself.
func (h *FSHandler) rulesFor(set outboundRules, number string) []models.RoutingRule {
	return models.WithoutEmergencyFor(h.DB, set.TenantID, models.CountryByCode(set.Country), h.withoutOwnNumbers(set, number), number)
}

// routeCall is the call as the routing rules see it.
func (req *XMLCurlRequest) routeCall() models.RouteCall {
	number := req.DestinationNumber
	return models.RouteCall{
		Number: number, Dialled: models.DialledNumber(number, req.Dialled, req.DialledAs), TollAllow: req.TollAllow,
		Extension: cmp.Or(req.LinkedExtension, req.UserName), Tags: models.SplitTags(req.Tags), Inside: models.MaySendInside(req.ChannelName, req.ByPerson, req.SentIn),
		Location: models.LocationOf(req.Location), At: req.At, Code: models.CodeOfPass(req.CodePass, req.ChannelUUID, number),
	}
}

func (h *FSHandler) outboundRouteXML(req *XMLCurlRequest, set outboundRules, pick models.OutboundPick, err error) string {
	number := req.DestinationNumber
	is := `^` + regexp.QuoteMeta(number) + `$`
	var b strings.Builder
	action := func(app, data string) {
		b.WriteString(fmt.Sprintf(`          <action application="%s" data="%s"/>`, app, xmlEscape(data)) + "\n")
	}
	condition := func() {
		b.WriteString(fmt.Sprintf(`        <condition field="destination_number" expression="%s">`, xmlEscape(is)) + "\n")
	}
	end := func() { b.WriteString("        </condition>\n") }
	only := func(name string, actions func()) string {
		b.WriteString(fmt.Sprintf(`      <extension name="outbound_%s">`, name) + "\n")
		condition()
		action("set", models.CalledVar+"="+pick.Called)
		actions()
		end()
		b.WriteString("      </extension>\n")
		return b.String()
	}
	switch {
	case models.EmergencyBehindPrefix(err):
		return only("emergency", func() { action("transfer", pick.Number+" XML "+req.Context) })
	case errors.Is(err, models.ErrNumberBlocked):
		app, data := callBlockResponse(pick.Block)
		return only("blocked", func() {
			action("set", models.CallBlockVar+"="+pick.Block.Ref())
			action(app, data)
		})
	case errors.Is(err, models.ErrNeedsCode) && models.MayAskForCode(req.ChannelName, req.ByPerson, req.Inbound):
		// The module starts the dialplan again once it has a code. If it
		// can't be reached, the call ends here.
		b.WriteString(`      <extension name="outbound_code">` + "\n")
		b.WriteString(faxLineCondition(set.Domain)) // no one to ask on a fax line
		condition()
		action("set", models.CodeAskedVar+"=true")
		action("set", models.CalledVar+"="+pick.Called)
		action("set", fmt.Sprintf("tenant_id=%d", set.TenantID))
		action("set", route.CodeTagsVar+"="+route.JoinCodeTags(pick.CodeTags))
		anyCode := "" // clears an earlier rule's
		if a := pick.AnyCode; a != nil {
			anyCode = fmt.Sprintf("%d-%d", a.Min, a.Max)
		}
		action("set", route.CodeAnyVar+"="+anyCode)
		b.WriteString(route.SocketActions(route.AccountCode, "          "))
		action("hangup", "OUTGOING_CALL_BARRED")
		end()
		b.WriteString("      </extension>\n")
		return b.String()
	case errors.Is(err, models.ErrNumberBarred):
		return only("barred", func() { action("hangup", "OUTGOING_CALL_BARRED") })
	case err != nil:
		return ""
	case pick.Inside != nil:
		return only("inside", func() {
			action("set", models.InsideVar+"="+models.InsideCount(req.SentIn))
			action(pick.Inside.App, pick.Inside.Data)
		})
	}

	b.WriteString(fmt.Sprintf(`      <extension name="outbound_%s" continue="true">`, xmlEscape(pick.Route.Name)) + "\n")
	// A caller whose toll_allow (from the directory) lacks the rule's class
	// is refused. PickRule has checked it; this holds if the switch didn't
	// send the variable.
	if re := models.TollAllowCondition(pick.Route.TollAllow, pick.Emergency); re != "" {
		b.WriteString(fmt.Sprintf(`        <condition field="destination_number" expression="%s"/>`, xmlEscape(is)) + "\n")
		b.WriteString(fmt.Sprintf(`        <condition field="${toll_allow}" expression="%s">`, xmlEscape(re)) + "\n")
		b.WriteString(`          <anti-action application="hangup" data="OUTGOING_CALL_BARRED"/>` + "\n")
		end()
	}
	condition()
	action("set", "hangup_after_bridge=true")
	action("set", "continue_on_fail=true")
	action("set", models.CalledVar+"="+pick.Called) // empty clears an earlier rule's
	// The number the rule shows, unless the caller picked one for this call.
	// Someone calling in who is sent back out keeps their own.
	if id := pick.CallerID; id.Number != "" && !req.CIDChosen && !req.Inbound {
		action("set", "effective_caller_id_number="+id.Number)
		if id.Name != "" && !req.CIDHidden {
			action("set", "effective_caller_id_name="+id.Name)
		}
	}
	// A caller who entered a code was answered to be asked. They hear our
	// ringing until the far end answers, so that being connected is its
	// answer: what the call record counts from.
	coded := len(pick.CodeTags) > 0 || pick.AnyCode != nil
	if coded {
		action("set", "ignore_early_media=true")
		ring := models.TenantCountry(h.DB, set.TenantID).Ring
		action("set", "ringback="+ring)
		action("set", "transfer_ringback="+ring)
	}
	end()

	// Extensions with record_outbound are recorded here: these calls are
	// bridged by this XML and never reach call control. The CDR adds the
	// recording row afterwards (see completeCallRecordings).
	if set.Record {
		b.WriteString(`        <condition field="${record_outbound}" expression="^true$" break="never">` + "\n")
		action("set", "RECORD_STEREO=true")
		action("set", "record_path="+models.CallRecordingsRoot+"/"+set.Domain+"/${strftime(%Y/%m/%d)}/${uuid}.wav")
		// Starts when the far end answers; record_session now would
		// pre-answer the phone.
		if coded {
			action("set", "bridge_pre_execute_aleg_app=record_session")
			action("set", "bridge_pre_execute_aleg_data=${record_path}")
		} else {
			action("set", "execute_on_answer=record_session ${record_path}")
		}
		end()
	}

	// A fax line's call goes to the fax module, which picks the same route
	// and bridges with T.38 gatewaying toward the carrier.
	b.WriteString(faxLineCondition(set.Domain))

	condition()
	// For the call record and its journey: the A leg doesn't learn the
	// gateway when the carrier refuses the call.
	action("set", "callsign_route="+pick.Route.Name)
	action("set", "callsign_gateway="+pick.Gateways[0].GatewayName)
	action("set", "callsign_route_dest="+pick.Sent)
	if c := models.RouteOwnClass(pick.Route.TollAllow); c != "" {
		action("set", "callsign_route_class="+c)
	}
	// Each leg to the carrier takes one of the tenant's lines; an emergency
	// call is never refused for want of one.
	lines := set.Lines
	if pick.Emergency {
		lines = set.LinesSOS
	}
	lines = pick.CarrierVars(lines, set.TenantID, req.routeCall().Extension)
	legs := make([]string, len(pick.Gateways))
	for i := range pick.Gateways {
		legs[i] = pick.Gateways[i].DialString(pick.Sent)
		if !req.Live { // to look at: without what lets it into another server
			legs[i] = pick.Gateways[i].ShownDialString(pick.Sent)
		}
		if lines != "" {
			legs[i] = models.WithLegVars(lines, legs[i])
		}
	}
	action("bridge", strings.Join(legs, "|"))
	// The rule's trunks are all that is tried: a carrier refusing a +1
	// number must not send it on to the next matching rule. A bridge that
	// connected has already hung up (hangup_after_bridge).
	action("hangup", "${originate_disposition}")
	end()
	b.WriteString("      </extension>\n")
	return b.String()
}

// withoutOwnNumbers leaves out the tenant's rules, and those on what was
// dialled, when the number is one of the tenant's own extensions: 1002
// rings 1002, even if a rule sends 1xxx to a branch.
func (h *FSHandler) withoutOwnNumbers(set outboundRules, number string) []models.RoutingRule {
	var kept []models.RoutingRule
	for _, r := range set.Rules {
		if r.Route.MatchOn != models.MatchDialled && r.Route.TenantID == nil {
			kept = append(kept, r)
		}
	}
	if len(kept) == len(set.Rules) {
		return set.Rules
	}
	var n int64
	h.DB.Model(&models.Extension{}).Where("tenant_id = ? AND extension = ? AND enabled = ?", set.TenantID, number, true).Count(&n)
	if n > 0 {
		return kept
	}
	return set.Rules
}
