package freeswitch

import (
	"encoding/xml"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/esl/route"
	"callsign/services/planwalk"

	"github.com/gofiber/fiber/v2"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// The dial plan page: every step the switch is given for a tenant's calls,
// where each comes from, and the way one call goes through them. The steps
// are the generated XML itself, read back (services/planwalk), so the page
// can't drift from what calls get.

// Where a step comes from. The page links each to where it is edited.
const (
	planNumberFormat  = "number_format"
	planBlock         = "block"
	planProviderBlock = "provider_block"
	planPermission    = "permission"
	planCallerID      = "caller_id"
	planLanguage      = "language"
	planGlobal        = "global_plan"
	planFeatureCode   = "feature_code"
	planSpeedDial     = "speed_dial"
	planVoicemail     = "voicemail"
	planFax           = "fax"
	planTimeCondition = "time_condition"
	planCallFlow      = "call_flow"
	planRingGroup     = "ring_group"
	planPage          = "page"
	planBridge        = "bridge"
	planConference    = "conference"
	planQueue         = "queue"
	planIVR           = "ivr"
	planRule          = "rule"
	planEmergency     = "emergency"
	planExtension     = "extension"
	planStored        = "dial_plan"
	planNumber        = "number"
	planCallerRule    = "caller_rule"
)

const (
	maxPlanNumbers = 100 // numbers listed on the incoming side
	maxPlanLegs    = 10  // times a call may start again before we call it a loop
)

type planStep struct {
	Key      int    `json:"key"`
	Kind     string `json:"kind"`
	ID       uint   `json:"id,omitempty"` // of the item it comes from
	Name     string `json:"name"`
	Match    string `json:"match"`
	Does     string `json:"does"`
	Provider bool   `json:"provider,omitempty"`
	CarryOn  bool   `json:"carry_on,omitempty"` // the next steps are tried too
	Problem  string `json:"problem,omitempty"`
	XML      string `json:"xml,omitempty"`

	ext *planwalk.Extension
}

type planList struct {
	Context string     `json:"context"`
	Steps   []planStep `json:"steps"`
	More    int64      `json:"more,omitempty"` // numbers not listed
}

type planResult struct {
	Result string `json:"result"` // yes, no, late, unknown
	Why    string `json:"why,omitempty"`
}

type planHit struct {
	Key  int    `json:"key"` // -1 when it is none of the listed steps
	Name string `json:"name"`
	Text string `json:"text"`
}

// planLeg is one pass through a dialplan. A transfer starts another.
type planLeg struct {
	Plan    int                `json:"plan"`
	Number  string             `json:"number"`
	Results map[int]planResult `json:"results"`
	Path    []planHit          `json:"path"`
}

type planWalk struct {
	Legs []planLeg `json:"legs"`
	// Outcome is answered, out, refused, none or unknown.
	Outcome string `json:"outcome"`
	Text    string `json:"text"`
	// Unsure lists steps that can't be worked out without a real call.
	Unsure []string `json:"unsure,omitempty"`
}

type planView struct {
	h       *FSHandler
	tenant  models.Tenant
	country models.Country
	hidden  []string // the provider's trunks, for a tenant's admin
	rules   []models.RoutingRule
	items   map[string]planItem // by uuid
	plans   []planList
	at      time.Time
}

type planItem struct {
	ID        uint
	UUID      string
	Name      string
	Extension string
}

// ViewDialPlan: POST /api/routing/plan. The tenant's dial plan, and with a
// number, the way a call to it goes. No call is placed.
func (h *FSHandler) ViewDialPlan(c *fiber.Ctx) error {
	var in struct {
		Number    string     `json:"number"`
		Extension string     `json:"extension"` // who dials it
		Incoming  bool       `json:"incoming"`  // from outside instead
		From      string     `json:"from"`      // the outside caller
		At        *time.Time `json:"at"`
	}
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	bad := func(msg string) error { return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg}) }
	number := planPunctuationRE.ReplaceAllString(in.Number, "")
	from := planPunctuationRE.ReplaceAllString(in.From, "")
	if number != "" && !planNumberRE.MatchString(number) {
		return bad("Enter a number as someone would dial it")
	}
	if from != "" && !planNumberRE.MatchString(from) {
		return bad("Enter the caller's number, or leave it out")
	}

	v, err := h.newPlanView(middleware.GetTenantID(c), middleware.GetRole(c) == models.RoleSystemAdmin)
	if err != nil {
		log.WithError(err).Error("Dial plan page")
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't load the dial plan"})
	}
	if in.At != nil {
		v.at = *in.At
	}
	v.addPhones()
	out := fiber.Map{"domain": v.tenant.Domain}

	call := planwalk.Call{Vars: map[string]string{}, At: v.at, Func: v.function, Patterns: v.patterns()}
	context := v.tenant.Domain
	switch {
	case in.Incoming:
		dest := h.lookupInboundNumber(number)
		if dest != nil && dest.TenantID != v.tenant.ID {
			dest = nil
		}
		v.addIncoming(dest)
		out["blocks_lifted"] = models.RecentEmergency(h.DB, v.tenant.ID, time.Now())
		if number == "" {
			break
		}
		if dest == nil {
			return bad(in.Number + " isn't one of this tenant's numbers, or it's off")
		}
		if from == "" {
			from = "anonymous"
		}
		call.Fields = map[string]string{"caller_id_number": from, "caller_id_name": from, "chan_name": "sofia/external/" + from}
		out["walk"] = v.walk(&call, "public", number, dest)
	case number != "":
		call.Fields = map[string]string{"chan_name": "sofia/internal/"}
		if ext := strings.TrimSpace(in.Extension); ext != "" {
			vars, err := v.phoneVars(ext)
			if err != nil {
				return bad(err.Error())
			}
			call.Vars = vars
			call.Fields = map[string]string{"caller_id_number": ext, "caller_id_name": ext, "username": ext,
				"chan_name": "sofia/internal/" + ext + "@" + v.tenant.Domain}
			if own := vars["user_context"]; own != "" {
				context = own
			}
		}
		out["walk"] = v.walk(&call, context, number, nil)
	}
	out["plans"] = v.plans
	return c.JSON(fiber.Map{"data": out})
}

var (
	planPunctuationRE = regexp.MustCompile(`[\s().-]`)
	planNumberRE      = regexp.MustCompile(`^\+?[0-9*#]{1,32}$`)
)

func (h *FSHandler) newPlanView(tenantID uint, provider bool) (*planView, error) {
	v := &planView{h: h, at: time.Now(), items: map[string]planItem{}}
	if err := h.DB.First(&v.tenant, tenantID).Error; err != nil {
		return nil, err
	}
	v.country = models.TenantCountry(h.DB, tenantID)
	var err error
	if v.rules, err = models.AllRoutingRules(h.DB, tenantID); err != nil {
		return nil, err
	}
	if !provider {
		if v.hidden, err = h.trunksHiddenFrom(tenantID); err != nil {
			return nil, err
		}
	}
	for _, m := range []struct {
		model interface{}
		name  string
	}{{&models.RingGroup{}, "name"}, {&models.Conference{}, "name"}, {&models.Queue{}, "name"}, {&models.IVRMenu{}, "name"},
		{&models.TimeCondition{}, "name"}, {&models.CallFlow{}, "name"}, {&models.PageGroup{}, "name"},
		{&models.Extension{}, "effective_caller_id_name"}, {&models.FeatureCode{}, "name"}} {
		var rows []planItem
		number := "extension"
		if _, ok := m.model.(*models.FeatureCode); ok {
			number = "code"
		}
		if err := h.DB.Model(m.model).Select("id, uuid, "+m.name+" AS name, "+number+" AS extension").
			Where("tenant_id = ?", tenantID).Scan(&rows).Error; err != nil {
			log.WithError(err).Warn("Dial plan page: names not loaded")
			continue
		}
		for _, r := range rows {
			v.items[r.UUID] = r
			if _, ok := m.model.(*models.Queue); ok {
				v.items["queue "+r.Name] = r // its step has only the name
			}
		}
	}
	return v, nil
}

// trunksHiddenFrom names the provider's trunks that a tenant's admin isn't
// shown: all but those its own rules may pick.
func (h *FSHandler) trunksHiddenFrom(tenantID uint) ([]string, error) {
	granted, _, err := models.RoutingGrants(h.DB, tenantID)
	if err != nil {
		return nil, err
	}
	var trunks []models.Gateway
	if err := h.DB.Unscoped().Select("id", "gateway_name", "tenant_id").Find(&trunks).Error; err != nil {
		return nil, err
	}
	var hidden []string
	for _, g := range trunks {
		if !granted[g.ID] && (g.TenantID == nil || *g.TenantID != tenantID) && g.GatewayName != "" {
			hidden = append(hidden, g.GatewayName)
		}
	}
	return hidden, nil
}

const hiddenTrunk = "provider-trunk"

// hideTrunks takes the names of the provider's trunks out of dialplan XML.
func hideTrunks(xml string, names []string) string {
	for _, n := range names {
		n = xmlEscape(n)
		xml = strings.ReplaceAll(xml, "sofia/gateway/"+n+"/", "sofia/gateway/"+hiddenTrunk+"/")
		xml = strings.ReplaceAll(xml, "callsign_gateway="+n+`"`, "callsign_gateway="+hiddenTrunk+`"`)
	}
	return xml
}

// patterns are the generated expressions Go's regexp can't run and planwalk
// can't read.
func (v *planView) patterns() map[string]func(string) bool {
	return map[string]func(string) bool{v.country.InternationalExpression(): v.country.IsInternational}
}

// function answers the switch's commands that generated conditions use.
func (v *planView) function(name, args string) (string, bool) {
	f := strings.Fields(args)
	if name != "user_exists" || len(f) != 3 || f[0] != "id" {
		return "", false
	}
	var n int64
	v.h.DB.Model(&models.Extension{}).Where("(extension = ? OR number_alias = ?) AND domain = ? AND enabled = ? AND tenant_id = ?",
		f[1], f[1], f[2], true, v.tenant.ID).Count(&n)
	return strconv.FormatBool(n > 0), true
}

// phoneVars are the variables a call from an extension's phone has: the ones
// the switch is given when the phone signs in.
func (v *planView) phoneVars(extension string) (map[string]string, error) {
	var ext models.Extension
	if v.h.DB.Where("tenant_id = ? AND extension = ?", v.tenant.ID, extension).First(&ext).Error != nil {
		return nil, fmt.Errorf("There's no extension %s", extension)
	}
	if !ext.Enabled {
		return nil, fmt.Errorf("Extension %s is off, so it can't make calls", extension)
	}
	vars := map[string]string{}
	dec := xml.NewDecoder(strings.NewReader(v.h.buildDirectoryXML(&ext, &XMLCurlRequest{User: ext.Extension, Domain: v.tenant.Domain})))
	for {
		tok, err := dec.Token()
		if err != nil {
			return vars, nil
		}
		if e, ok := tok.(xml.StartElement); ok && e.Name.Local == "variable" {
			var name, value string
			for _, a := range e.Attr {
				switch a.Name.Local {
				case "name":
					name = a.Value
				case "value":
					value = a.Value
				}
			}
			vars[name] = value
		}
	}
}

// addPhones adds the dialplan of calls from the tenant's phones.
func (v *planView) addPhones() {
	context := v.tenant.Domain
	req := &XMLCurlRequest{Context: context, Domain: v.tenant.Domain}
	list := planList{Context: context, Steps: []planStep{}}
	for _, p := range v.h.dialplanParts(req) {
		if p.Kind == planProviderBlock {
			v.addProviderBlocks(&list, models.BlockOutbound, "Outside calls to a number on it")
			continue
		}
		if p.Kind == planRule {
			for i := range v.rules {
				list.add(v.ruleStep(&v.rules[i]))
			}
			continue
		}
		v.addXML(&list, p.Kind, p.ID, p.XML)
	}
	v.plans = append(v.plans, list)
}

// addIncoming adds what is done with calls to the tenant's numbers. walked
// is listed even when there are too many to list all.
func (v *planView) addIncoming(walked *models.Destination) {
	list := planList{Context: "public", Steps: []planStep{}}
	v.addProviderBlocks(&list, models.BlockInbound, "Calls from a number on it")
	var numbers []models.Destination
	q := v.h.DB.Where("tenant_id = ? AND enabled = ?", v.tenant.ID, true)
	q.Session(&gorm.Session{}).Model(&models.Destination{}).Count(&list.More)
	q.Order("destination_number, id").Limit(maxPlanNumbers).Find(&numbers)
	listed := walked == nil
	for i := range numbers {
		listed = listed || numbers[i].ID == walked.ID
	}
	if !listed {
		numbers = append(numbers, *walked)
	}
	list.More -= int64(len(numbers))
	for i := range numbers {
		d := &numbers[i]
		v.addXML(&list, planNumber, d.ID, v.h.buildDestinationXML(d, &v.tenant, &XMLCurlRequest{Context: "public", DestinationNumber: d.DestinationNumber}))
	}
	v.plans = append(v.plans, list)
}

// addProviderBlocks adds the provider's block list as one step: it is
// looked up for each call.
func (v *planView) addProviderBlocks(list *planList, direction, match string) {
	var n int64
	v.h.DB.Model(&models.ProviderBlock{}).Where("enabled = ? AND direction IN ?", true, []string{direction, models.BlockBoth}).Count(&n)
	if n > 0 {
		list.add(planStep{Kind: planProviderBlock, Name: "Provider's block list", Provider: true, Match: match, Does: "Refuses the call"})
	}
}

// providerBlockStep is that step for one call, and whether there is one.
// src is the call's block, if it has one.
func (v *planView) providerBlockStep(plan int, src string) (planwalk.Extension, int, bool) {
	for i := range v.plans[plan].Steps {
		if v.plans[plan].Steps[i].Kind != planProviderBlock {
			continue
		}
		if src != "" {
			v.plans[plan].Steps[i].XML = strings.TrimSpace(src)
		} else {
			src = `<extension name="call_block_none"><condition field="destination_number" expression="^$"/></extension>`
		}
		if exts, _ := planwalk.Parse(src); len(exts) == 1 {
			return exts[0], i, true
		}
	}
	return planwalk.Extension{}, 0, false
}

func (l *planList) add(s planStep) {
	s.Key = len(l.Steps)
	l.Steps = append(l.Steps, s)
}

func (v *planView) addXML(list *planList, kind string, id uint, src string) {
	exts, err := planwalk.Parse(src)
	for i := range exts {
		s := v.step(kind, id, &exts[i])
		if len(exts) == 1 {
			s.Name = v.storedName(kind, id, s.Name)
		}
		list.add(s)
	}
	if err != nil {
		s := planStep{Kind: kind, ID: id, XML: strings.TrimSpace(src),
			Problem: "Its XML is broken here, which can stop every call in this dial plan: " + strings.TrimPrefix(err.Error(), "XML syntax error on ")}
		s.Name = v.storedName(kind, id, "Unreadable step")
		list.add(s)
	}
}

func (v *planView) storedName(kind string, id uint, otherwise string) string {
	if kind == planStored || kind == planGlobal {
		var dp models.Dialplan
		if v.h.DB.Select("dialplan_name").First(&dp, id).Error == nil && dp.DialplanName != "" {
			return dp.DialplanName
		}
	}
	return otherwise
}

// step describes one extension of the dialplan.
func (v *planView) step(kind string, id uint, e *planwalk.Extension) planStep {
	s := planStep{Kind: kind, ID: id, Name: e.Name, CarryOn: e.Continue, XML: hideTrunks(e.XML, v.hidden), ext: e,
		Match: v.matchText(e), Does: v.doesText(kind, e)}
	named := func(uuid string, what string) {
		if it, ok := v.items[uuid]; ok {
			s.ID = it.ID
			switch {
			case it.Name != "" && it.Name != it.Extension:
				s.Name = it.Name
			case it.Extension != "":
				s.Name = strings.TrimSpace(what + " " + it.Extension)
			}
		}
	}
	last := func() string { return e.Name[strings.LastIndex(e.Name, "_")+1:] }
	number := func() uint { n, _ := strconv.ParseUint(last(), 10, 64); return uint(n) }
	set := setsOf(e)
	switch kind {
	case planNumberFormat:
		s.Name = "National number"
		if len(e.Conditions) > 0 && strings.HasPrefix(e.Conditions[0].Expression, "^"+regexp.QuoteMeta(v.country.ExitCode)) {
			s.Name, s.Match = "International number", "Numbers dialled with "+v.country.ExitCode+" first"
		}
		s.Does = "Puts it in international format and starts again"
	case planBlock:
		s.ID = number()
		s.Name = v.blockName(s.ID)
	case planPermission:
		if e.Name == "tenant_off_guard" {
			s.Name, s.Match = "Tenant turned off", "Outside numbers. Emergency calls still go out"
		} else if e.Name == "call_limit" {
			s.Name, s.Match = "Calls at once", "Calls from extensions with a limit. Emergency calls and star codes always work"
			s.Does = "Counts the call, and refuses it with a busy signal at the limit"
		} else if e.Name == "call_class_guard_outbound" {
			s.Name, s.Match = "Outside calls turned off", "Outside numbers, from extensions that may not call out"
		} else {
			s.Name, s.Match = "International calls not allowed", "Numbers in other countries, from extensions that may not call them"
		}
	case planCallerID:
		s.Name = map[string]string{"outbound_caller_id_number": "Outbound caller ID number", "outbound_caller_id_name": "Outbound caller ID name",
			"emergency_caller_id_number": "Emergency callback number", "emergency_caller_id_name": "Emergency caller name",
			"caller_id_hidden": "Hidden caller ID"}[e.Name]
		s.Match = map[string]string{"outbound_caller_id_number": "Outside numbers", "outbound_caller_id_name": "Outside numbers",
			"emergency_caller_id_number": "Emergency numbers", "emergency_caller_id_name": "Emergency numbers",
			"caller_id_hidden": "Calls made with caller ID hidden"}[e.Name]
		s.Does = "Shows the extension's own"
		if e.Name == "caller_id_hidden" {
			s.Does = "Shows Anonymous as the name"
		}
	case planLanguage:
		s.Name, s.Match, s.Does = "Prompt language", "Calls that have no language yet", "Uses the tenant's"
	case planFeatureCode:
		if strings.HasPrefix(e.Name, "speed_dial_") {
			s.Kind, s.ID, s.Does = planSpeedDial, number(), "Calls the number saved under the code"
			var g models.SpeedDialGroup
			if v.h.DB.Select("name").First(&g, s.ID).Error == nil {
				s.Name = g.Name
			}
		} else if e.Name == "lamp_keys" {
			s.Name, s.Match, s.Does = "Phone keys with a lamp", "What a key for parking, do not disturb, forwarding or a call flow dials", "Uses the feature"
		} else {
			named(set["feature_code_uuid"], "Feature code")
		}
	case planVoicemail:
		s.Name = "Leave a voicemail"
	case planFax:
		s.Name = "Receive a fax"
	case planTimeCondition:
		if uuid := set["call_flow_uuid"]; uuid != "" {
			s.Kind = planCallFlow
			named(uuid, "Call flow")
			break
		}
		uuid, part, _ := strings.Cut(strings.TrimPrefix(e.Name, "tc_"), "_")
		named(uuid, "Time condition")
		switch {
		case part == "nomatch":
			s.Name += ": otherwise"
		case strings.HasPrefix(part, "h"):
			s.Name += ": holiday"
		case part != "":
			s.Name += ": during its hours"
		}
	case planRingGroup:
		named(set["ring_group_uuid"], "Ring group")
	case planPage:
		named(set["page_group_uuid"], "Paging group")
	case planBridge:
		s.ID = number()
		var b models.Bridge
		if v.h.DB.Select("name").First(&b, s.ID).Error == nil {
			s.Name = b.Name
		}
	case planConference:
		named(set["conference_uuid"], "Conference")
	case planQueue:
		named("queue "+set["queue_name"], "Queue")
	case planIVR:
		named(set["ivr_menu_uuid"], "Menu")
	case planExtension:
		named(set["extension_uuid"], "Extension")
	case planGlobal:
		s.Provider = true
	case planStored:
		s.Provider = v.providersPlan(id)
	case planNumber:
		switch {
		case strings.HasPrefix(e.Name, "call_block_"):
			s.Kind, s.ID, s.Match = planBlock, number(), "Calls to "+set["inbound_number"]+" from blocked callers"
			s.Name = v.blockName(s.ID)
		case strings.HasPrefix(e.Name, "caller_rule_"):
			s.Kind, s.Name = planCallerRule, set[models.CallerRuleVar]
			s.Match = "Calls to " + set["inbound_number"] + " from certain callers"
			if s.Name == "" {
				s.Name = "Caller rule"
			}
		default:
			s.Name = set["inbound_number"]
			s.Match = "Calls to " + s.Name
		}
	}
	return s
}

func (v *planView) blockName(id uint) string {
	var b models.CallBlock
	if v.h.DB.First(&b, id).Error == nil {
		return b.Label()
	}
	return "Call block"
}

func (v *planView) providersPlan(id uint) bool {
	var dp models.Dialplan
	return v.h.DB.Select("tenant_id").First(&dp, id).Error == nil && dp.TenantID == nil
}

// setsOf are the plain variables an extension sets.
func setsOf(e *planwalk.Extension) map[string]string {
	set := map[string]string{}
	for _, c := range e.Conditions {
		for _, a := range c.Actions {
			if name, value, ok := strings.Cut(a.Data, "="); ok && a.App == "set" {
				set[name] = value
			}
		}
	}
	return set
}

var (
	planLiteralRE  = regexp.MustCompile(`^[+*#0-9A-Za-z-]+$`)
	planUnescapeRE = regexp.MustCompile(`\\([^a-zA-Z0-9])`)
	planGroupRE    = regexp.MustCompile(`\(?\\d(?:\+|\{(\d+)(?:,(\d*))?\})?\)?`)
)

// readable is a number pattern in plain form where it has one: 1001,
// *50 + digits. Anything else stays as it is.
func readable(expr string) string {
	s, ok := strings.CutPrefix(expr, "^")
	if s, ok = strings.CutSuffix(s, "$"); !ok || !strings.HasPrefix(expr, "^") {
		return expr
	}
	loc := planGroupRE.FindStringSubmatchIndex(s)
	digits := ""
	if loc != nil && loc[1] == len(s) {
		m := planGroupRE.FindStringSubmatch(s)
		switch {
		case m[1] == "1" && !strings.Contains(m[0], ","), !strings.ContainsAny(m[0], "+{"):
			digits = "a digit"
		case m[1] == "":
			digits = "digits"
		case strings.Contains(m[0], ","):
			digits = m[1] + "–" + m[2] + " digits"
			if m[2] == "" {
				digits = m[1] + " or more digits"
			}
		default:
			digits = m[1] + " digits"
		}
		s = s[:loc[0]]
	}
	plain := planUnescapeRE.ReplaceAllString(s, "$1")
	if s == "" && digits != "" {
		return digits
	}
	// Escaped by hand or not, only characters a number has count as plain.
	if !planLiteralRE.MatchString(plain) || strings.ContainsAny(planUnescapeRE.ReplaceAllString(s, ""), "+*#") {
		return expr
	}
	if digits != "" {
		return plain + " + " + digits
	}
	return plain
}

func (v *planView) matchText(e *planwalk.Extension) string {
	var parts []string
	seen := map[string]bool{}
	add := func(s string) {
		if s != "" && !seen[s] {
			seen[s] = true
			parts = append(parts, s)
		}
	}
	for _, c := range e.Conditions {
		for _, n := range []string{"wday", "time-of-day", "date-time"} {
			if t := c.Time[n]; t != "" {
				if n == "wday" {
					t = dayNames(t)
				}
				add(t)
			}
		}
		switch {
		case c.Unsupported != "":
			add(c.Unsupported)
		case c.Break == "never":
		case c.Field == "destination_number":
			add(readable(c.Expression))
		case c.Field != "":
			add(strings.Trim(c.Field, "${}") + " matches " + c.Expression)
		}
	}
	if len(parts) == 0 {
		return "Every call"
	}
	return strings.Join(parts, ", ")
}

func dayNames(wday string) string {
	names := []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}
	return regexp.MustCompile(`\d`).ReplaceAllStringFunc(wday, func(d string) string {
		if n, _ := strconv.Atoi(d); n >= 1 && n <= 7 {
			return names[n-1]
		}
		return d
	})
}

// doesText is what a step does with the calls it takes.
func (v *planView) doesText(kind string, e *planwalk.Extension) string {
	switch kind {
	case planExtension:
		return "Rings the extension"
	case planRingGroup:
		return "Rings the group"
	case planQueue:
		return "Joins the queue"
	case planConference:
		return "Joins the conference"
	case planIVR:
		return "Plays the menu"
	case planPage:
		return "Pages the group"
	case planVoicemail:
		return "Leaves a message in the mailbox"
	case planFax:
		return "Receives the fax"
	case planFeatureCode:
		return "Runs the feature"
	}
	var sets []string
	for _, c := range e.Conditions {
		for _, a := range c.Actions {
			if a.Anti {
				continue
			}
			switch a.App {
			case "transfer":
				f := strings.Fields(a.Data)
				if len(f) == 0 {
					continue
				}
				if len(f) == 3 && f[1] == "XML" && f[2] != v.tenant.Domain && !strings.Contains(f[2], "$") {
					return "Goes to " + f[0] + " in " + f[2]
				}
				return "Goes to " + v.numberName(f[0])
			case "hangup", "respond":
				return "Refuses the call"
			case "bridge":
				return "Calls " + hideTrunks(a.Data, v.hidden)
			case "socket":
				if setsOf(e)[models.ReturningVar] != "" {
					continue // comes back
				}
				return "Handed to CallSign (" + setsOf(e)[route.VarName] + ")"
			case "set", "export", "unset", "answer", "sleep", "info", "log", "limit":
				if name, _, ok := strings.Cut(a.Data, "="); ok && a.App != "limit" && a.App != "log" {
					sets = append(sets, name)
				}
			default:
				return strings.TrimSpace("Runs " + a.App + " " + a.Data)
			}
		}
	}
	if len(sets) > 0 {
		return "Sets " + strings.Join(sets, ", ")
	}
	return "Nothing"
}

func (v *planView) numberName(number string) string {
	if !strings.Contains(number, "$") {
		if l := models.DialTargetLabel(v.h.DB, v.tenant.ID, number); l != "" {
			return l
		}
	}
	return number
}

// ruleStep describes a routing rule. Its XML is made for each call.
func (v *planView) ruleStep(r *models.RoutingRule) planStep {
	rt := &r.Route
	s := planStep{Kind: planRule, ID: rt.ID, Name: rt.Name, Provider: rt.TenantID == nil, Problem: r.Problem, CarryOn: true}
	if s.Problem != "" {
		s.Problem = "Passed over: " + s.Problem
	}
	switch {
	case r.Emergency != nil:
		s.Kind, s.Match = planEmergency, "Emergency numbers"
	case rt.DialString != "":
		s.Match = readable(rt.DialString)
	default:
		s.Match = "Any number"
		if rt.DigitPrefix != "" {
			s.Match = "Starts with " + rt.DigitPrefix
		}
		if rt.DigitMin == rt.DigitMax && rt.DigitMin > 0 {
			s.Match += fmt.Sprintf(", %d digits", rt.DigitMin)
		} else if rt.DigitMax > 0 {
			s.Match += fmt.Sprintf(", %d–%d digits", rt.DigitMin, rt.DigitMax)
		}
	}
	if rt.MatchOn == models.MatchDialled {
		s.Match += ", as dialled"
	}
	if r.List != nil {
		s.Match += map[bool]string{false: ", on the list ", true: ", not on the list "}[r.List.Not] + r.List.Name
	}
	if len(rt.Tags) > 0 && rt.TenantID != nil && !rt.NeedsCode {
		s.Match += ", from extensions tagged " + strings.Join(rt.Tags, " or ")
	}
	if r.Hours != nil {
		s.Match += map[bool]string{false: ", during ", true: ", outside "}[rt.OutsideHours] + r.Hours.Schedule.Name
	}
	switch {
	case rt.TenantID != nil && rt.Action == models.RouteRefuse:
		s.Does = "Refuses the call"
	case rt.TenantID != nil && rt.Action == models.RouteInside:
		s.Does = "Goes to " + models.DestinationLabel(v.h.DB, v.tenant.ID, rt.DestType, rt.DestTarget)
	case r.Via != nil:
		s.Does = "Goes out by the provider's route " + r.Via.Name
	case len(r.Gateways) > 0:
		s.Does = "Goes out on " + v.trunkNames(r.Gateways)
	default:
		s.Does = "Goes out on a trunk"
	}
	if l := r.List; r.Via == nil && l != nil && len(l.Trunks) > 0 {
		s.Does = "Goes out on the trunks its list names, or on " + v.trunkNames(r.Gateways)
	}
	if text := codeText(r); text != "" {
		s.Does += text
	}
	return s
}

const (
	codeWords = ", with an account code"
	anyWords  = " (any, for the call record)"
)

// codeText says who a rule asks for a code.
func codeText(r *models.RoutingRule) string {
	rt := &r.Route
	tagged := ""
	if len(rt.Tags) > 0 {
		tagged = " tagged " + strings.Join(rt.Tags, " or ")
	}
	switch {
	case r.Via != nil && r.Via.NeedsCode && !r.Via.AnyCode:
		return codeWords
	case !rt.NeedsCode:
		if r.Via != nil && r.Via.NeedsCode {
			return codeWords + anyWords
		}
		return ""
	case rt.AnyCode && rt.TenantID != nil && tagged != "" && (r.Via == nil || !r.Via.NeedsCode):
		return codeWords + anyWords + " unless the extension is" + tagged
	case rt.AnyCode:
		return codeWords + anyWords
	case rt.TenantID != nil && tagged != "":
		return codeWords + tagged + " unless the extension has the tag"
	}
	return codeWords + tagged
}

func (v *planView) trunkNames(trunks []models.Gateway) string {
	var names []string
	for _, g := range trunks {
		for _, n := range v.hidden {
			if n == g.GatewayName {
				return "the provider's trunks"
			}
		}
		names = append(names, g.GatewayName)
	}
	return strings.Join(names, ", then ")
}

// walk follows a call from its first number until something keeps it.
func (v *planView) walk(call *planwalk.Call, context, number string, dest *models.Destination) planWalk {
	w := planWalk{Legs: []planLeg{}}
	done := func(outcome, text string) planWalk {
		w.Outcome, w.Text = outcome, text
		return w
	}
	for len(w.Legs) < maxPlanLegs {
		// Other contexts can hold other tenants' dial plans.
		if context != v.tenant.Domain && (context != "public" || len(w.Legs) > 0) {
			return done("unknown", "The call goes to the context "+context+", which isn't this tenant's own, so the rest isn't shown")
		}
		call.Fields["destination_number"], call.Fields["context"] = number, context
		req := v.request(call, context, number)
		leg := planLeg{Number: number, Plan: v.planOf(context), Results: map[int]planResult{}, Path: []planHit{}}
		exts, keys, refusal := v.stepsFor(&leg, req, dest)
		steps := call.Hunt(exts)
		for i, s := range steps {
			if s.Result == planwalk.Unknown {
				why := "Can't tell without a real call: " + s.Checks[len(s.Checks)-1].Wanted
				leg.Results[keys[i]] = planResult{"unknown", why}
				w.Unsure = append(w.Unsure, v.nameOf(leg.Plan, keys[i], exts[i].Name))
			} else if s.Result == planwalk.No && !s.Partly() {
				r := planResult{Result: "no"}
				if ck := s.Checks; len(ck) > 0 && ck[len(ck)-1].What != "destination_number" && ck[len(ck)-1].What != "" {
					last := ck[len(ck)-1]
					r.Why = strings.Trim(last.What, "${}") + " is " + orNothing(last.Value)
				}
				leg.Results[keys[i]] = r
			}
		}
		end := call.Run(steps)
		for i, s := range steps {
			if s.Result != planwalk.Yes && !s.Partly() {
				continue
			}
			if keys[i] >= 0 && strings.HasPrefix(exts[i].Name, "outbound_") && v.isRule(leg.Plan, keys[i]) {
				v.plans[leg.Plan].Steps[keys[i]].XML = hideTrunks(exts[i].XML, v.hidden)
			}
			if end.Step >= 0 && i > end.Step {
				leg.Results[keys[i]] = planResult{"late", "It matches, but the call is gone by then"}
				continue
			}
			text := "Matches"
			if keys[i] >= 0 {
				text = v.plans[leg.Plan].Steps[keys[i]].Does
			}
			if i == end.Step {
				text = v.endText(end, &exts[i], text, refusal)
			}
			if keys[i] >= 0 {
				r := planResult{Result: "yes"}
				if s.Partly() {
					r.Why = "Only its first conditions match, but the switch still does what those say"
				}
				leg.Results[keys[i]] = r
			}
			leg.Path = append(leg.Path, planHit{keys[i], v.nameOf(leg.Plan, keys[i], exts[i].Name), text})
		}
		w.Legs = append(w.Legs, leg)

		last := ""
		if n := len(leg.Path); n > 0 {
			last = leg.Path[n-1].Text
		}
		switch end.Kind {
		case planwalk.Transferred:
			number, context, dest = end.Number, end.Context, nil
			continue
		case planwalk.Refused:
			if strings.HasPrefix(end.Data, "404") {
				return done("none", last)
			}
			return done("refused", last)
		case planwalk.Bridged:
			return done("out", last)
		case planwalk.HandledBy, planwalk.Runs:
			return done("answered", last)
		}
		return done("none", "Nothing takes "+number+", so the call ends")
	}
	return done("none", "The call keeps being sent on and never ends up anywhere")
}

func orNothing(s string) string {
	if s == "" {
		return "not set"
	}
	return s
}

func (v *planView) isRule(plan, key int) bool {
	k := v.plans[plan].Steps[key].Kind
	return k == planRule || k == planEmergency
}

func (v *planView) nameOf(plan, key int, otherwise string) string {
	if key >= 0 {
		return v.plans[plan].Steps[key].Name
	}
	if strings.HasPrefix(otherwise, "outbound_") {
		return "Routing rules"
	}
	return otherwise
}

func (v *planView) planOf(context string) int {
	for i := range v.plans {
		if v.plans[i].Context == context {
			return i
		}
	}
	return 0
}

// request is what the switch would ask for this call's dialplan with.
func (v *planView) request(call *planwalk.Call, context, number string) *XMLCurlRequest {
	val := func(name string) string { return call.Vars[name] }
	return &XMLCurlRequest{Section: "dialplan", Context: context, Domain: v.tenant.Domain, DestinationNumber: number,
		CallerIDNumber: call.Fields["caller_id_number"], ChannelName: call.Fields["chan_name"], At: v.at,
		LinkedExtension: val("linked_extension"), UserName: val("user_name"),
		TollAllow: val("toll_allow"), Dialled: val(models.DialledVar), DialledAs: val(models.DialledAsVar), Tags: val(models.TagsVar),
		Location: val(models.LocationVar), Inbound: val("call_direction") == "inbound", CIDChosen: val(models.CIDChosenVar) == "true",
		CIDHidden: val("callsign_cid_hidden") == "true", ByPerson: val(models.ByPersonVar), SentIn: val(models.InsideVar), CodePass: val(models.CodePassVar)}
}

// stepsFor is the dialplan this call gets, with the key of each step on the
// page. The routing rules' place holds the one rule picked for the call, and
// the results of the others go on the leg.
func (v *planView) stepsFor(leg *planLeg, req *XMLCurlRequest, dest *models.Destination) (exts []planwalk.Extension, keys []int, refusal string) {
	if dest != nil {
		src := v.h.buildDestinationXML(dest, &v.tenant, req)
		if e, key, ok := v.providerBlockStep(leg.Plan, v.h.withCaller(req, callerMarkRE.FindString(src))); ok {
			exts, keys = append(exts, e), append(keys, key)
		}
		own, _ := planwalk.Parse(src)
		exts = append(exts, own...)
		// The same steps as on the page, for the number as it was dialled.
		for _, s := range v.plans[leg.Plan].Steps {
			if s.ext != nil && len(keys) < len(exts) && s.ext.Name == exts[len(keys)].Name && setsOf(s.ext)["inbound_number"] == dest.DestinationNumber {
				keys = append(keys, s.Key)
			}
		}
		for len(keys) < len(exts) {
			keys = append(keys, -1)
		}
		return exts, keys, ""
	}
	routed := false
	addRoute := func() {
		if routed {
			return
		}
		routed = true
		set := v.h.outboundRules(req)
		usable := v.h.rulesFor(set, req.DestinationNumber)
		call := req.routeCall().WithLists(v.h.DB)
		pick, err := models.PickRule(v.h.DB, set.TenantID, v.country, usable, call)
		refusal = pick.Refusal(err)
		hit := v.ruleResults(leg, set, pick, call)
		one, _ := planwalk.Parse(v.h.outboundRouteXML(req, set, pick, err))
		for i := range one {
			exts, keys = append(exts, one[i]), append(keys, hit)
		}
	}
	for _, s := range v.plans[leg.Plan].Steps {
		if s.Kind == planExtension || s.Kind == planStored {
			addRoute()
		}
		if s.Kind == planProviderBlock {
			if e, key, ok := v.providerBlockStep(leg.Plan, v.h.providerBlockTo(req.DestinationNumber)); ok {
				exts, keys = append(exts, e), append(keys, key)
			}
		}
		if s.ext != nil {
			exts, keys = append(exts, *s.ext), append(keys, s.Key)
		}
	}
	addRoute()
	return exts, keys, refusal
}

// ruleResults puts what became of each routing rule on the leg, and returns
// the key of the one that takes the call, or -1.
func (v *planView) ruleResults(leg *planLeg, set outboundRules, pick models.OutboundPick, call models.RouteCall) int {
	own := len(v.h.withoutOwnNumbers(set, call.Number)) < len(set.Rules)
	all := make([]models.RoutingRule, 0, len(v.rules))
	var at []int // where each is on the page
	first := -1
	for i, s := range v.plans[leg.Plan].Steps {
		if s.Kind == planRule || s.Kind == planEmergency {
			first = i
			break
		}
	}
	emergency := pick.Emergency && len(models.WithoutEmergencyFor(v.h.DB, v.tenant.ID, v.country, v.rules, call.Number)) == len(v.rules)
	for i := range v.rules {
		r := &v.rules[i]
		if own && (r.Route.TenantID != nil || r.Route.MatchOn == models.MatchDialled) {
			leg.Results[first+i] = planResult{"no", "The number is one of the tenant's own"}
			continue
		}
		all, at = append(all, *r), append(at, first+i)
	}
	dialled := call.Dialled
	if dialled == "" {
		dialled = call.Number
	}
	hit := -1
	for i, result := range models.RuleResults(v.country, all, pick.Number, dialled, call, emergency) {
		switch result {
		case models.RuleMatch:
			hit = at[i]
		case models.RuleNoMatch, models.RuleLeftOut:
			leg.Results[at[i]] = planResult{Result: "no"}
		default:
			leg.Results[at[i]] = planResult{"no", strings.ToUpper(result[:1]) + result[1:]}
		}
	}
	return hit
}

// endText is what happens at the step that keeps the call, or sends it on.
func (v *planView) endText(end planwalk.End, e *planwalk.Extension, does, refusal string) string {
	switch end.Kind {
	case planwalk.Transferred:
		if strings.HasPrefix(e.Name, "number_translation_") {
			return "Becomes " + end.Number + " and starts again"
		}
		return "Goes to " + v.numberName(end.Number)
	case planwalk.Refused:
		switch {
		case strings.HasPrefix(e.Name, "outbound_") && refusal != "":
			return refusal
		case strings.HasPrefix(end.Data, "404"):
			return "Nothing has this number, so the caller gets “not found”"
		case e.Name == "tenant_off_guard":
			return "The tenant is turned off, so only emergency calls go out"
		case strings.HasPrefix(e.Name, "call_class_guard_outbound"):
			return "The extension isn't allowed outside calls"
		case strings.HasPrefix(e.Name, "call_class_guard_international"):
			return "The extension isn't allowed international calls"
		case strings.HasPrefix(e.Name, "call_block_"):
			if b := models.CallBlockByRef(v.h.DB, v.tenant.ID, setsOf(e)[models.CallBlockVar]); b != nil && b.Provider {
				return "Stopped by a call block: " + b.Label()
			}
			return "Stopped by this call block"
		}
		return "The call is refused (" + end.Data + ")"
	case planwalk.Bridged:
		if strings.HasPrefix(e.Name, "outbound_") {
			return does + ", as " + setsOf(e)["callsign_route_dest"]
		}
	case planwalk.HandledBy:
		if setsOf(e)[route.VarName] == route.AccountCode {
			does, which, _ := strings.Cut(does, codeWords)
			if strings.HasPrefix(which, anyWords) {
				return "Asks for a code, any one, for the call record. Then: " + strings.ToLower(does[:1]) + does[1:]
			}
			return "Asks for an account code. With a right one: " + strings.ToLower(does[:1]) + does[1:]
		}
		if strings.HasPrefix(e.Name, "outbound_") {
			return "Goes to the fax service, which sends it out by this rule"
		}
		if strings.HasPrefix(e.Name, "local_extension") {
			return "Rings the extension"
		}
	}
	return does
}
