package freeswitch

import (
	"callsign/models"
	"encoding/xml"
	"fmt"
	"regexp"
	"strings"

	log "github.com/sirupsen/logrus"
)

// Calls between servers that share the load; see models/peer_calls.go.

// passMark follows the refusal kept for a number whose tenant is on another
// server: a call is passed on to it when that works. The leg is made for each
// call, as it is signed.
const passMark = "\n<!-- callsign: tenant on %q -->"

var passMarkRE = regexp.MustCompile(`\n<!-- callsign: tenant on ("(?:[^"\\]|\\.)*") -->$`)

// passOn turns the dialplan of a number into what this call gets: the way to
// its tenant's server, or the number's own with the trunk another server had
// it from.
func (h *FSHandler) passOn(req *XMLCurlRequest, pass models.CallPass, passed bool, plan string) string {
	m := passMarkRE.FindStringSubmatchIndex(plan)
	if m == nil {
		if passed {
			return withTrunk(plan, pass.Trunk)
		}
		return plan
	}
	var home string
	fmt.Sscanf(plan[m[2]:m[3]], "%q", &home)
	plan = plan[:m[0]]
	if !req.Live {
		return plan
	}
	if passed { // the tenant is moving, or the servers don't agree yet
		log.Warnf("Inbound %s: passed on here, but its tenant is on %s", req.DestinationNumber, home)
		return plan
	}
	leg, ok := models.PassIn(home, req.DestinationNumber, req.Gateway)
	if !ok {
		log.Warnf("Inbound %s: its tenant is on %s, which can't be reached. The carrier may try there", req.DestinationNumber, home)
		return plan
	}
	return actionsXML(req.Context, "on_another_server", [][2]string{
		{"set", "process_cdr=false"}, // its tenant's server keeps the record
		{"set", "hangup_after_bridge=true"},
		{"set", "inherit_codec=true"},
		{"export", "sip_cid_type=pid"},
		{"export", "t38_passthru=true"},
		{"bridge", leg},
	})
}

// passOut sends a call of another server's tenant out by a trunk that this
// one is signed in to.
func (h *FSHandler) passOut(req *XMLCurlRequest, pass models.CallPass) string {
	var g models.Gateway
	if err := models.LiveTrunks(h.DB).Where("gateway_name = ? AND by_tenant = ?", pass.Trunk, false).First(&g).Error; err != nil {
		log.Warnf("Another server's call for trunk %s, which isn't on here", pass.Trunk)
		return elsewhereXML(req.Context)
	}
	acts := [][2]string{
		{"unset", models.PassVar}, // not for the carrier
		{"unset", models.PassHiddenVar},
		{"set", "process_cdr=false"},
		{"set", "hangup_after_bridge=true"},
		{"set", "inherit_codec=true"},
		{"export", "t38_passthru=true"},
	}
	if req.PassHidden {
		acts = append(acts, [2]string{"privacy", "full"}, [2]string{"export", "sip_cid_type=pid"},
			[2]string{"set", models.HiddenFromVar + "=" + models.HiddenFrom})
	}
	acts = append(acts, [2]string{"bridge", models.WithLegVars("process_cdr=false", g.DialString(pass.Number))})
	return actionsXML(req.Context, "for_another_server", acts)
}

// withTrunk notes, for the call record, the trunk a call came by at another
// server, and drops the pass.
func withTrunk(plan, trunk string) string {
	var b strings.Builder
	b.WriteString(`      <extension name="from_another_server" continue="true">` + "\n        <condition>\n")
	for _, a := range [][2]string{{"unset", models.PassVar}, {"unset", models.PassHiddenVar}, {"set", "callsign_gateway=" + trunk}} {
		fmt.Fprintf(&b, "          <action application=%q data=\"%s\"/>\n", a[0], xmlEscape(a[1]))
	}
	b.WriteString("        </condition>\n      </extension>\n")
	i := strings.Index(plan, "<extension ")
	if i < 0 {
		return plan
	}
	i = strings.LastIndex(plan[:i], "\n") + 1
	return plan[:i] + b.String() + plan[i:]
}

func actionsXML(context, name string, actions [][2]string) string {
	type action struct {
		App  string `xml:"application,attr"`
		Data string `xml:"data,attr"`
	}
	type extension struct {
		XMLName xml.Name `xml:"extension"`
		Name    string   `xml:"name,attr"`
		Actions []action `xml:"condition>action"`
	}
	e := extension{Name: name}
	for _, a := range actions {
		e.Actions = append(e.Actions, action{a[0], a[1]})
	}
	body, _ := xml.Marshal(e)
	return `<?xml version="1.0" encoding="UTF-8" standalone="no"?>
<document type="freeswitch/xml">
  <section name="dialplan" description="Dialplan">
    <context name="` + xmlEscape(context) + `">
      ` + string(body) + `
    </context>
  </section>
</document>`
}
