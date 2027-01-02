package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// =====================
// Operator Panel
// =====================

// panelUnknown is an extension's state while FreeSWITCH can't be asked.
const panelUnknown models.PresenceState = "unknown"

type panelExtension struct {
	ID        uint                 `json:"id"`
	Extension string               `json:"extension"`
	Name      string               `json:"name"`
	CallerID  string               `json:"caller_id"`
	Enabled   bool                 `json:"enabled"`
	Presence  models.PresenceState `json:"presence"`
	// Status and StatusNote are what its user set in the portal, signed in
	// or not.
	Status     string     `json:"status"`
	StatusNote string     `json:"status_note,omitempty"`
	Call       *panelCall `json:"call,omitempty"`
}

// panelCall is a call as a person sees it: its legs are one call. UUID is
// the leg it began with, which hanging up and captions go by.
type panelCall struct {
	UUID         string `json:"uuid"`
	CallerName   string `json:"caller_name"`
	CallerNumber string `json:"caller_number"`
	Destination  string `json:"destination"`
	Direction    string `json:"direction"` // inbound, outbound, internal
	State        string `json:"state"`     // ringing, active, onhold
	Seconds      int64  `json:"seconds"`   // since it started
	// Parties are the people on it, the one it began with first. Moving,
	// parking, recording and listening in go by a party's leg.
	Parties []panelParty `json:"parties"`
	// Recording is the leg a recording someone asked for belongs to.
	Recording string `json:"recording,omitempty"`
	// ParkedSlot is the parking slot it waits in, PickupCode what to dial.
	ParkedSlot int    `json:"parked_slot,omitempty"`
	PickupCode string `json:"pickup_code,omitempty"`
	// ListeningTo is whose call this is someone listening in on.
	ListeningTo string `json:"listening_to,omitempty"`
}

type panelParty struct {
	UUID      string `json:"uuid"`
	Name      string `json:"name,omitempty"`
	Number    string `json:"number"`
	Extension string `json:"extension,omitempty"` // "" for someone outside
	Up        bool   `json:"up"`                  // answered
}

// GetOperatorPanelData returns the tenant's extensions, with who is signed
// in and on a call, and its active calls.
func (h *Handler) GetOperatorPanelData(c *fiber.Ctx) error {
	exts, calls, live, err := h.panelNow(middleware.GetTenantID(c))
	if err != nil {
		h.logError("OPERATOR", "GetOperatorPanelData: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to retrieve extensions"})
	}
	return c.JSON(fiber.Map{"extensions": exts, "active_calls": calls, "live": live})
}

// failedCallCauses are why a call couldn't be connected, as against one
// nobody answered, or that was declined or given up on.
var failedCallCauses = []string{
	"UNALLOCATED_NUMBER", "NO_ROUTE_DESTINATION", "NO_ROUTE_TRANSIT_NET", "DESTINATION_OUT_OF_ORDER", "INVALID_NUMBER_FORMAT",
	"NORMAL_CIRCUIT_CONGESTION", "NETWORK_OUT_OF_ORDER", "NORMAL_TEMPORARY_FAILURE", "SWITCH_CONGESTION", "REQUESTED_CHAN_UNAVAIL",
	"FACILITY_REJECTED", "OUTGOING_CALL_BARRED", "BEARERCAPABILITY_NOTAUTH", "SERVICE_UNAVAILABLE", "SERVICE_NOT_IMPLEMENTED",
	"INCOMPATIBLE_DESTINATION", "RECOVERY_ON_TIMER_EXPIRE", "PROTOCOL_ERROR", "GATEWAY_DOWN", "INVALID_GATEWAY",
}

// GetDashboard returns the figures on a tenant's dashboard.
func (h *Handler) GetDashboard(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	exts, calls, live, err := h.panelNow(tenantID)
	var failed int64
	if err == nil {
		err = h.DB.Model(&models.CallRecord{}).
			Where("tenant_id = ? AND start_time >= ? AND answer_time IS NULL AND hangup_cause IN ?", tenantID, time.Now().UTC().Add(-time.Hour), failedCallCauses).
			Count(&failed).Error
	}
	if err != nil {
		h.logError("API", "GetDashboard: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to load the dashboard"})
	}
	online := 0
	for _, e := range exts {
		if e.Presence != models.PresenceOffline && e.Presence != panelUnknown {
			online++
		}
	}
	return c.JSON(fiber.Map{"live": live, "active_calls": calls, "extensions": len(exts), "extensions_online": online, "failed_calls_1h": failed})
}

// panelNow is a tenant's extensions and calls now. The state is
// FreeSWITCH's own, read each time; live is false when it can't be asked.
func (h *Handler) panelNow(tenantID uint) (exts []panelExtension, calls []panelCall, live bool, err error) {
	var extensions []models.Extension
	if err := h.DB.Where("tenant_id = ?", tenantID).Order("extension ASC").Find(&extensions).Error; err != nil {
		return nil, nil, false, err
	}
	users, err := h.registrationUsers(tenantID, extensions)
	if err != nil {
		return nil, nil, false, err
	}
	domain := h.tenantDomain(tenantID)
	regs, live := h.readRegistrations(domain)
	var legs []panelLeg
	if live {
		raw, err := h.ESLManager.API("show channels as json")
		if err == nil {
			legs, live = parsePanelLegs(raw)
		} else {
			live = false
		}
	}
	exts, calls = operatorPanel(extensions, users, regs, legs, domain, time.Now(), live)
	h.recordedAndParked(tenantID, calls)
	return exts, calls, live, nil
}

// recordedAndParked marks the calls being recorded on demand and those
// waiting in a parking slot.
func (h *Handler) recordedAndParked(tenantID uint, calls []panelCall) {
	at := map[string]int{}
	var ids []string
	for i, c := range calls {
		for _, p := range c.Parties {
			at[p.UUID] = i
			ids = append(ids, p.UUID)
		}
	}
	if len(ids) == 0 {
		return
	}
	var recorded []string
	h.DB.Model(&models.CallRecording{}).Where("tenant_id = ? AND in_progress = ? AND leg_uuid IN ?", tenantID, true, ids).Pluck("leg_uuid", &recorded)
	for _, id := range recorded {
		calls[at[id]].Recording = id
	}
	var slots []models.ParkSlot
	h.DB.Where("tenant_id = ? AND is_occupied = ? AND self_parked = ? AND call_uuid IN ?", tenantID, true, false, ids).Find(&slots)
	for _, s := range slots {
		c := &calls[at[s.CallUUID]]
		c.ParkedSlot, c.PickupCode = s.SlotNumber, h.pickupCode(tenantID, &s)
	}
}

// pickupCode is what to dial for a parked call, "" when the tenant has no
// code for it.
func (h *Handler) pickupCode(tenantID uint, s *models.ParkSlot) string {
	codes, _ := models.ListFeatureCodes(h.DB, tenantID)
	for _, c := range codes {
		lot := c.Params["lot"]
		if lot == "" {
			lot = "default"
		}
		if c.Enabled && c.Function == models.FnParkRetrieve && lot == s.LotName && c.Params["slot"] == "from_digits" {
			return fmt.Sprintf("%s%02d", c.Code, s.SlotNumber)
		}
	}
	return ""
}

// registrationUsers maps the SIP users phones and apps sign in as to the
// extensions they ring for, first the one they call out as. An extension's
// own number isn't in it.
func (h *Handler) registrationUsers(tenantID uint, exts []models.Extension) (map[string][]uint, error) {
	out := map[string][]uint{}
	var lines []struct {
		RegistrationUser, UserID string
		ExtensionID              uint
	}
	if err := h.DB.Table("device_lines").
		Select("devices.registration_user, device_lines.user_id, device_lines.extension_id").
		Joins("JOIN devices ON devices.id = device_lines.device_id AND devices.deleted_at IS NULL").
		Where("devices.tenant_id = ? AND devices.enabled = ? AND device_lines.enabled = ? AND device_lines.extension_id IS NOT NULL", tenantID, true, true).
		Where("device_lines.line_type IN ?", []string{"line", "shared", ""}).
		Order("device_lines.device_id, device_lines.line_number").Scan(&lines).Error; err != nil {
		return nil, err
	}
	for _, l := range lines {
		for _, u := range []string{l.RegistrationUser, l.UserID} {
			if u != "" {
				out[u] = append(out[u], l.ExtensionID)
			}
		}
	}
	if !models.ModuleEnabled(h.DB, tenantID, models.ModuleSoftphone) {
		return out, nil
	}
	allowed := map[uint]bool{}
	for _, e := range exts {
		allowed[e.ID] = e.SoftphoneEnabled == nil || *e.SoftphoneEnabled
	}
	var apps []models.ClientRegistration
	if err := h.DB.Select("registration_user", "extension_id").
		Where("tenant_id = ? AND enabled = ? AND extension_id IS NOT NULL AND endpoint_type IN ?", tenantID, true,
			[]models.EndpointType{models.EndpointTypeWebClient, models.EndpointTypeDesktopApp, models.EndpointTypeMobileApp}).
		Find(&apps).Error; err != nil {
		return nil, err
	}
	for _, a := range apps {
		if allowed[*a.ExtensionID] {
			out[a.RegistrationUser] = append(out[a.RegistrationUser], *a.ExtensionID)
		}
	}
	return out, nil
}

// panelLeg is a row of FreeSWITCH's "show channels as json".
type panelLeg struct {
	UUID        string `json:"uuid"`
	CallUUID    string `json:"call_uuid"`
	Name        string `json:"name"`
	Direction   string `json:"direction"` // inbound: from the phone or trunk; outbound: to it
	Created     string `json:"created_epoch"`
	CIDName     string `json:"cid_name"`
	CIDNum      string `json:"cid_num"`
	Dest        string `json:"dest"`
	InitialDest string `json:"initial_dest"`
	CallState   string `json:"callstate"`
	PresenceID  string `json:"presence_id"`
	Context     string `json:"context"`
	App         string `json:"application"`
	AppData     string `json:"application_data"`
}

func parsePanelLegs(raw string) ([]panelLeg, bool) {
	var doc struct {
		Rows []panelLeg `json:"rows"`
	}
	if json.Unmarshal([]byte(raw), &doc) != nil {
		return nil, false
	}
	return doc.Rows, true
}

func (l panelLeg) at() int64 {
	n, _ := strconv.ParseInt(l.Created, 10, 64)
	return n
}

// state is the leg's part in a call, "" when it's starting or ending.
func (l panelLeg) state() string {
	switch l.CallState {
	case "ACTIVE", "UNHELD":
		return "active"
	case "HELD":
		return "onhold"
	case "DIALING", "RINGING", "EARLY", "RING_WAIT":
		return "ringing"
	}
	return ""
}

func (l panelLeg) loopback() bool { return strings.HasPrefix(l.Name, "loopback/") && !l.wake() }

// wake reports whether the leg stands for an extension's closed app.
func (l panelLeg) wake() bool { return strings.HasPrefix(l.Name, models.WakeLeg) }

// withoutWakes leaves one leg for a closed app that's being rung: the one in
// the caller's call, unless the extension's own phone is ringing there too.
// The far side of it is a call by itself, which rings the app once it's open.
func withoutWakes(legs []panelLeg) []panelLeg {
	far, own := map[string]bool{}, map[string]bool{}
	for _, l := range legs {
		if l.wake() && l.Direction == "inbound" {
			far[l.UUID] = true
		} else if !l.wake() {
			own[l.CallUUID+" "+strings.ToLower(l.PresenceID)] = true
		}
	}
	var out []panelLeg
	for _, l := range legs {
		if far[l.UUID] || far[l.CallUUID] || l.wake() && own[l.CallUUID+" "+strings.ToLower(l.PresenceID)] {
			continue
		}
		if l.wake() { // its number is the server's address
			l.Dest, _, _ = strings.Cut(l.PresenceID, "@")
			l.InitialDest = l.Dest
		}
		out = append(out, l)
	}
	return out
}

// trunk reports whether the leg goes over a trunk rather than to a phone.
func (l panelLeg) trunk() bool {
	return strings.HasPrefix(l.Name, "sofia/") && !strings.HasPrefix(l.Name, "sofia/internal/")
}

// operatorPanel puts extensions, registrations and legs together. legs are
// every tenant's: only calls with a leg in domain are used.
func operatorPanel(extensions []models.Extension, users map[string][]uint, regs map[string][]liveRegistration,
	legs []panelLeg, domain string, now time.Time, live bool) ([]panelExtension, []panelCall) {
	byNumber := map[string]uint{}
	for _, e := range extensions {
		byNumber[strings.ToLower(e.Extension)] = e.ID
	}
	online := map[uint]bool{}
	for user := range regs {
		if id, ok := byNumber[strings.ToLower(user)]; ok {
			online[id] = true
		}
		for _, id := range users[user] {
			online[id] = true
		}
	}

	byID := map[uint]models.Extension{}
	for _, e := range extensions {
		byID[e.ID] = e
	}
	// whose is the extension a leg is, 0 for anyone else.
	whose := func(l panelLeg) uint {
		user, dom, _ := strings.Cut(l.PresenceID, "@")
		if l.loopback() || !strings.EqualFold(dom, domain) {
			return 0
		}
		if id, ok := byNumber[strings.ToLower(user)]; ok {
			return id
		}
		if ids := users[user]; len(ids) > 0 {
			return ids[0]
		}
		return 0
	}

	calls := []panelCall{}
	type using struct {
		state models.PresenceState
		call  *panelCall
		rank  int
	}
	inUse := map[uint]using{}
	legs = withoutWakes(legs)
	for _, group := range tenantCalls(legs, domain) {
		call := newPanelCall(group, now)
		if l := group[0]; l.App == "eavesdrop" || l.App == "three_way" {
			for _, o := range legs {
				if o.UUID != l.AppData {
					continue
				}
				if e, ok := byID[whose(o)]; ok {
					call.ListeningTo = e.Extension
				}
			}
		}
		for _, l := range group {
			if l.loopback() || l.state() == "" {
				continue
			}
			p := panelParty{UUID: l.UUID, Name: l.CIDName, Number: l.CIDNum, Up: l.state() != "ringing"}
			if l.Direction == "outbound" { // called: the caller ID is the caller's
				p.Name, p.Number = "", l.Dest
			}
			if e, ok := byID[whose(l)]; ok {
				p.Extension, p.Number, p.Name = e.Extension, e.Extension, e.EffectiveCallerIDName
			}
			call.Parties = append(call.Parties, p)
		}
		// A call the panel or the API placed rings its caller first, so the
		// first leg's caller ID and number aren't who called whom.
		if group[0].Direction == "outbound" && len(call.Parties) > 0 && call.Parties[0].UUID == group[0].UUID {
			call.CallerName, call.CallerNumber = call.Parties[0].Name, call.Parties[0].Number
			if len(call.Parties) > 1 {
				call.Destination = call.Parties[1].Number
			}
		} else if len(call.Parties) > 0 && call.Parties[0].UUID == group[0].UUID && call.Parties[0].Extension != "" {
			// An app's leg carries the name it signs in with, not its person's.
			call.CallerName, call.CallerNumber = call.Parties[0].Name, call.Parties[0].Number
		}
		calls = append(calls, call)
		for _, l := range group {
			id := whose(l)
			if id == 0 || l.state() == "" {
				continue
			}
			// Someone on a call who is also being rung is on a call.
			u := using{models.PresenceBusy, &call, 3}
			switch {
			case l.state() == "onhold":
				u.state, u.rank = models.PresenceOnHold, 2
			case l.state() == "ringing" && l.Direction == "outbound":
				u.state, u.rank = models.PresenceRinging, 1
			}
			if u.rank > inUse[id].rank {
				inUse[id] = u
			}
		}
	}

	out := make([]panelExtension, len(extensions))
	for i, e := range extensions {
		p := panelExtension{ID: e.ID, Extension: e.Extension, Name: e.EffectiveCallerIDName,
			CallerID: e.EffectiveCallerIDNumber, Enabled: e.Enabled, Status: e.StatusNow(), StatusNote: e.StatusNote}
		u := inUse[e.ID]
		switch {
		case !live:
			p.Presence = panelUnknown
		case u.rank > 0:
			p.Presence, p.Call = u.state, u.call
		case !online[e.ID]:
			p.Presence = models.PresenceOffline
		case e.DoNotDisturb:
			p.Presence = models.PresenceDND
		case p.Status != models.StatusAvailable:
			p.Presence = models.StatusPresence(p.Status)
		default:
			p.Presence = models.PresenceAvailable
		}
		out[i] = p
	}
	return out, calls
}

// ours reports whether a leg is the domain's.
func (l panelLeg) ours(domain string) bool {
	_, dom, _ := strings.Cut(l.PresenceID, "@")
	return domain != "" && (l.Context == domain || strings.EqualFold(dom, domain))
}

// tenantCalls groups legs into calls, oldest first, keeping those with a
// leg in domain. Each starts with the leg the call began with.
func tenantCalls(legs []panelLeg, domain string) [][]panelLeg {
	groups := map[string][]panelLeg{}
	mine := map[string]bool{}
	for _, l := range legs {
		id := l.CallUUID
		if id == "" {
			id = l.UUID
		}
		groups[id] = append(groups[id], l)
		mine[id] = mine[id] || l.ours(domain)
	}
	var out [][]panelLeg
	for id, g := range groups {
		if !mine[id] {
			continue
		}
		sort.SliceStable(g, func(i, j int) bool {
			if a, b := g[i].UUID == id, g[j].UUID == id; a != b {
				return a
			}
			return g[i].at() < g[j].at()
		})
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool {
		if a, b := out[i][0].at(), out[j][0].at(); a != b {
			return a < b
		}
		return out[i][0].UUID < out[j][0].UUID
	})
	return out
}

func newPanelCall(group []panelLeg, now time.Time) panelCall {
	first := group[0]
	c := panelCall{UUID: first.UUID, CallerName: first.CIDName, CallerNumber: first.CIDNum, Destination: first.InitialDest,
		Direction: "internal", State: "ringing", Parties: []panelParty{}}
	if c.Destination == "" {
		c.Destination = first.Dest
	}
	if first.at() > 0 {
		c.Seconds = max(now.Unix()-first.at(), 0)
	}
	if first.trunk() && first.Direction == "inbound" {
		c.Direction = "inbound"
	}
	held, up := false, 0
	for _, l := range group {
		if l.trunk() && l.Direction == "outbound" && c.Direction == "internal" {
			c.Direction = "outbound"
		}
		switch l.state() {
		case "active":
			up++
		case "onhold":
			up++
			held = true
		}
	}
	// The caller's leg can be up while the phone still rings (ringback is
	// played on it), so a call with others in it is up when two legs are.
	if up > 1 || (up == 1 && len(group) == 1) {
		c.State = "active"
		if held {
			c.State = "onhold"
		}
	}
	return c
}
